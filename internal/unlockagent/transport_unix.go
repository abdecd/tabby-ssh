//go:build linux || darwin

package unlockagent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	unixDirectory = "tabby-unlock-v1"
	unixSocket    = "agent.sock"
	unixLock      = "agent.lock"
)

var errUnsafe = errors.New("unlock agent: unsafe local endpoint")

func endpoint() (string, error) {
	uid := strconv.Itoa(os.Geteuid())
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		if !filepath.IsAbs(runtimeDir) {
			return "", errUnsafe
		}
		runtimeDir = filepath.Clean(runtimeDir)
		err := validatePath(runtimeDir, true)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err == nil && len(filepath.Join(runtimeDir, unixDirectory, unixSocket)) < len(unix.RawSockaddrUnix{}.Path) {
			return filepath.Join(runtimeDir, unixDirectory), nil
		}
	}
	// Ignore TMPDIR: use a short, predictable path below the system sticky
	// directory. Darwin /tmp is itself a symlink, so use its canonical path.
	return filepath.Join(systemTempDir, unixDirectory+"-"+uid), nil
}

// validatePath rejects symlinks and untrusted writable ancestors. In a sticky
// directory an owned child cannot be renamed by another unprivileged user.
// Callers pass absolute and clean paths. The effective UID is the trust boundary.
func validatePath(path string, private bool) error {
	if parent := filepath.Dir(path); parent != path {
		if err := validatePath(parent, false); err != nil {
			return err
		}
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	owner, ok := ownerUID(st)
	uid := uint32(os.Geteuid())
	if !ok || !st.IsDir() || (owner != uid && owner != 0) {
		return errUnsafe
	}
	if private {
		if owner != uid || st.Mode() != os.ModeDir|0700 {
			return errUnsafe
		}
	} else if st.Mode().Perm()&0022 != 0 && st.Mode()&os.ModeSticky == 0 {
		return errUnsafe
	}
	return nil
}

func ownerUID(st os.FileInfo) (uint32, bool) {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return sys.Uid, true
}

func socketInfo(path string) (os.FileInfo, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	owner, ok := ownerUID(st)
	// The private 0700 parent is already in force at bind time; socket chmod
	// can briefly lag bind, and on macOS socket mode isn't the access check.
	if !ok || owner != uint32(os.Geteuid()) || st.Mode()&os.ModeType != os.ModeSocket {
		return nil, errUnsafe
	}
	return st, nil
}

func missingSocket(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

func dialAgent(ctx context.Context) (net.Conn, error) {
	dir, err := endpoint()
	if err != nil {
		return nil, err
	}
	return dialUnix(ctx, dir)
}

func dialUnix(ctx context.Context, dir string) (net.Conn, error) {
	if err := validatePath(dir, true); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errAbsent
		}
		return nil, err
	}
	path := filepath.Join(dir, unixSocket)
	if _, err := socketInfo(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errAbsent
		}
		return nil, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		if missingSocket(err) {
			return nil, errAbsent
		}
		return nil, err
	}
	if err := checkUnixPeer(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func listenAgent() (net.Listener, error) {
	dir, err := endpoint()
	if err != nil {
		return nil, err
	}
	return listenUnix(dir)
}

func listenUnix(dir string) (net.Listener, error) {
	if err := validatePath(filepath.Dir(dir), false); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err := validatePath(dir, true); err != nil {
		return nil, err
	}
	lock, err := openLock(dir)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = unix.Close(lock)
		}
	}()

	path := filepath.Join(dir, unixSocket)
	old, err := socketInfo(path)
	switch {
	case err == nil:
		// Only the lock owner may reclaim a stale socket. If the endpoint
		// is live but foreign (e.g. a different implementation), leave it.
		ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
		probe, probeErr := (&net.Dialer{}).DialContext(ctx, "unix", path)
		cancel()
		if probeErr == nil {
			_ = probe.Close()
			return nil, errRunning
		}
		if !missingSocket(probeErr) {
			return nil, probeErr
		}
		if err := removeSocket(path, old); err != nil {
			return nil, err
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}

	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	owned, err := socketInfo(path)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = listener.Close()
		_ = removeSocket(path, owned)
		return nil, err
	}
	ok = true
	return &lockedUnixListener{UnixListener: listener, lock: lock, path: path, owned: owned}, nil
}

func openLock(dir string) (int, error) {
	parent, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	defer func() { _ = unix.Close(parent) }()
	fd, err := unix.Openat(parent, unixLock, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return -1, err
	}
	if st.Mode != unix.S_IFREG|0600 || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		_ = unix.Close(fd)
		return -1, errUnsafe
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return -1, errRunning
		}
		return -1, err
	}
	return fd, nil
}

func removeSocket(path string, owned os.FileInfo) error {
	current, err := socketInfo(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(current, owned) {
		return errUnsafe
	}
	return os.Remove(path)
}

// The empty lock file is intentionally persistent; unlinking it would allow
// racers to acquire independent locks on different inodes for the same path.
// The listening socket is closed and removed before releasing the lock.
type lockedUnixListener struct {
	*net.UnixListener
	lock     int
	path     string
	owned    os.FileInfo
	close    sync.Once
	closeErr error
}

func (l *lockedUnixListener) Close() error {
	l.close.Do(func() {
		l.closeErr = errors.Join(l.UnixListener.Close(), removeSocket(l.path, l.owned), unix.Close(l.lock))
	})
	return l.closeErr
}

func checkUnixPeer(conn net.Conn) error {
	sc, ok := conn.(syscall.Conn)
	if !ok {
		return errPeer
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return err
	}
	var uid uint32
	var credErr error
	if err := raw.Control(func(fd uintptr) { uid, credErr = peerUID(int(fd)) }); err != nil {
		return err
	}
	if credErr != nil {
		return fmt.Errorf("unlock agent: get peer UID: %w", credErr)
	}
	if uid != uint32(os.Geteuid()) {
		return errPeer
	}
	return nil
}

func verifyClient(conn net.Conn) error { return checkUnixPeer(conn) }

func isDisconnected(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

func configureChild(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
