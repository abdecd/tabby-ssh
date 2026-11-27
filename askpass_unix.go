//go:build linux || darwin

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	sshAskpassSocketEnv = "TSSH_ASKPASS_SOCKET"
	// OpenSSH askpass reads a single line into a 1024-byte buffer. Leave
	// space for both the line terminator and the C string terminator.
	sshAskpassMaxPassword = 1022
	sshAskpassIOTimeout   = 3 * time.Second
	sshAskpassLifetime    = 2 * time.Minute
)

// launchSSHWithPassword accepts args from makeSSHArgs (trusted local SSH
// configuration/executable) and consumes password, clearing its bytes on all
// Unix return paths. While running, it clears them as soon as they are served
// or the one-shot endpoint expires. No user prompt or ordinary SSH exit status
// is returned as an error. In particular, OpenSSH rejects unknown or changed
// host keys without prompting; use the ordinary launcher to verify a first key
// manually. OpenSSH with SSH_ASKPASS_REQUIRE support (8.4+) is required.
func launchSSHWithPassword(args []string, password []byte) (int, error) {
	defer clear(password)
	if !sshAskpassValidPassword(password) {
		return 1, errors.New("saved SSH password cannot be represented as a single OpenSSH askpass input line")
	}
	prompt, err := sshAskpassExpectedPrompt(args)
	if err != nil {
		return 1, err
	}
	path, err := exec.LookPath("ssh")
	if err != nil {
		return 1, errors.New("OpenSSH executable ssh not found in PATH")
	}
	helper, err := os.Executable()
	if err != nil {
		return 1, fmt.Errorf("cannot locate SSH askpass helper: %w", err)
	}
	// A short private directory below the system sticky directory avoids
	// inheriting a caller-chosen TMPDIR or exceeding sun_path on macOS.
	dir, err := os.MkdirTemp(sshAskpassTempDir, ".tssh-askpass-")
	if err != nil {
		return 1, fmt.Errorf("cannot create SSH askpass directory: %w", err)
	}
	socket := filepath.Join(dir, "askpass.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		_ = os.Remove(dir)
		return 1, fmt.Errorf("cannot listen on SSH askpass socket: %w", err)
	}
	cleanup := sync.OnceFunc(func() {
		_ = listener.Close()
		_ = os.Remove(dir)
	})
	defer cleanup()
	if err := os.Chmod(socket, 0600); err != nil {
		return 1, fmt.Errorf("cannot protect SSH askpass socket: %w", err)
	}
	if err := listener.SetDeadline(time.Now().Add(sshAskpassLifetime)); err != nil {
		return 1, fmt.Errorf("cannot set SSH askpass deadline: %w", err)
	}

	cmd := exec.Command(path, sshAskpassOptions(args)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = sshAskpassEnv(os.Environ(), helper, socket)
	// Keep ssh in the foreground terminal's original process group (no
	// detached session, PTY, or stdin pipe). The wrapper stays alive to serve
	// askpass, and also forwards signals addressed to the wrapper directly.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("cannot launch OpenSSH: %w", err)
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		defer cleanup()
		defer clear(password)
		serveSSHAskpass(listener, cmd.Process.Pid, prompt, password)
	}()
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	for {
		select {
		case sig := <-signals:
			_ = cmd.Process.Signal(sig)
		case err := <-wait:
			cleanup()
			<-served
			if err == nil {
				return 0, nil
			}
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
					return 128 + int(status.Signal()), nil
				}
				return exit.ExitCode(), nil
			}
			return 1, fmt.Errorf("cannot wait for OpenSSH: %w", err)
		}
	}
}

func sshAskpassValidPassword(password []byte) bool {
	return len(password) > 0 && len(password) <= sshAskpassMaxPassword && bytes.IndexAny(password, "\x00\r\n") < 0
}

func sshAskpassOptions(args []string) []string {
	// OpenSSH uses the first obtained value for these options. Host key
	// verification is enforced on this same connection before SSH userauth;
	// don't reuse a master connection or allow DNS to implicitly trust a key.
	// Running a nested SSH/ProxyCommand also makes askpass attribution unsafe.
	return append([]string{
		"-o", "StrictHostKeyChecking=yes",
		"-o", "VerifyHostKeyDNS=no",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ProxyCommand=none",
		"-o", "ProxyJump=none",
		"-o", "CanonicalizeHostname=no",
		// Older askpass-capable clients only provide -f on their command
		// line, which makeSSHArgs does not use.
		"-o", "IgnoreUnknown=ForkAfterAuthentication",
		"-o", "ForkAfterAuthentication=no",
		"-o", "BatchMode=no",
		"-o", "PasswordAuthentication=yes",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "PreferredAuthentications=publickey,password",
		"-o", "NumberOfPasswordPrompts=1",
	}, args...)
}

func sshAskpassExpectedPrompt(args []string) (string, error) {
	bad := errors.New("saved SSH password requires an explicit OpenSSH hostname and username")
	sep := slices.Index(args, "--")
	if sep < 0 || sep+1 >= len(args) {
		return "", bad
	}
	host := args[sep+1]
	userFlag := slices.Index(args[:sep], "-l")
	hostOption := slices.Index(args[:sep], "HostName="+escapeSSHTokens(host))
	if !validHost(host) || userFlag < 0 || userFlag+1 >= sep || !validUser(args[userFlag+1]) ||
		hostOption < 1 || args[hostOption-1] != "-o" {
		return "", bad
	}
	// OpenSSH lowercases ASCII hostname labels but preserves the spelling of
	// numeric addresses (including case-sensitive IPv6 zone identifiers).
	if _, err := netip.ParseAddr(host); err != nil {
		host = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return r
		}, host)
	}
	return args[userFlag+1] + "@" + host + "'s password: ", nil
}

func sshAskpassEnv(parent []string, helper, socket string) []string {
	env := make([]string, 0, len(parent)+3)
	for _, entry := range parent {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case sshAskpassSocketEnv, "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "SSH_ASKPASS_PROMPT":
			continue
		}
		env = append(env, entry)
	}
	return append(env, sshAskpassSocketEnv+"="+socket, "SSH_ASKPASS="+helper, "SSH_ASKPASS_REQUIRE=force")
}

func serveSSHAskpass(listener *net.UnixListener, sshPID int, prompt string, password []byte) {
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		sent := func() bool {
			defer conn.Close()
			pid, ok := sshAskpassConnectionPeer(conn)
			if !ok || pid == sshPID {
				return false
			}
			if parent, err := sshAskpassParent(pid); err != nil || parent != sshPID {
				return false
			}
			if err := conn.SetDeadline(time.Now().Add(sshAskpassIOTimeout)); err != nil {
				return false
			}
			// Require precisely the locally generated password prompt, including
			// its trailing space. Check request EOF so prefixes are rejected.
			request := make([]byte, len(prompt)+1)
			n, err := io.ReadFull(conn, request)
			if !errors.Is(err, io.ErrUnexpectedEOF) || string(request[:n]) != prompt {
				return false
			}
			// Never reissue the password even if a write only partially
			// succeeds. The helper requires the newline after all password bytes.
			answer := net.Buffers{password, []byte{'\n'}}
			_, _ = answer.WriteTo(conn)
			return true
		}()
		if sent {
			return
		}
	}
}

func sshAskpassConnectionPeer(conn *net.UnixConn) (int, bool) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, false
	}
	var pid int
	var uid uint32
	var peerErr error
	err = raw.Control(func(fd uintptr) {
		pid, uid, peerErr = sshAskpassPeer(int(fd))
	})
	return pid, err == nil && peerErr == nil && pid > 1 && uid == uint32(os.Geteuid())
}

// sshAskpassHelper is dispatched by main before any regular CLI work. OpenSSH
// invokes the same executable with the prompt as its only argument and reads
// the answer from a private child's stdout pipe.
func sshAskpassHelper() (handled bool, code int) {
	socket, handled := os.LookupEnv(sshAskpassSocketEnv)
	if !handled {
		return false, 0
	}
	// OpenSSH explicitly labels non-password confirmation/notification
	// prompts. The server still matches the exact password prompt itself.
	if len(os.Args) != 2 || os.Getenv("SSH_ASKPASS_PROMPT") != "" || !filepath.IsAbs(socket) {
		return true, 1
	}
	prompt := os.Args[1]
	if !strings.HasSuffix(prompt, "'s password: ") || strings.ContainsAny(prompt, "\r\n") {
		return true, 1
	}
	sshPID := os.Getppid()
	if sshPID <= 1 {
		return true, 1
	}
	launcherPID, err := sshAskpassParent(sshPID)
	if err != nil {
		return true, 1
	}
	conn, err := net.DialTimeout("unix", socket, sshAskpassIOTimeout)
	if err != nil {
		return true, 1
	}
	defer conn.Close()
	endpoint := conn.(*net.UnixConn)
	if pid, ok := sshAskpassConnectionPeer(endpoint); !ok || pid != launcherPID {
		return true, 1
	}
	if err := conn.SetDeadline(time.Now().Add(sshAskpassIOTimeout)); err != nil {
		return true, 1
	}
	if _, err := io.WriteString(conn, prompt); err != nil || endpoint.CloseWrite() != nil {
		return true, 1
	}
	var answer [sshAskpassMaxPassword + 2]byte
	defer clear(answer[:])
	n, err := io.ReadFull(conn, answer[:])
	if !errors.Is(err, io.ErrUnexpectedEOF) || n < 2 || answer[n-1] != '\n' || !sshAskpassValidPassword(answer[:n-1]) {
		return true, 1
	}
	if _, err := os.Stdout.Write(answer[:n]); err != nil {
		return true, 1
	}
	return true, 0
}
