//go:build linux || darwin

package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const sshAskpassSocketEnv = "TSSH_ASKPASS_SOCKET"

// launchSSHWithPassword accepts args from makeSSHArgs (trusted local SSH
// configuration/executable) and consumes password, clearing its bytes on all
// Unix return paths. While running, it clears them as soon as they are served
// or the one-shot endpoint expires. No user prompt or ordinary SSH exit status
// is returned as an error. OpenSSH can ask to verify a new host key on the
// controlling terminal and rejects changed keys. OpenSSH 8.4+ is required.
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
	return launchUnixWithAskpass(exec.Command(path, sshAskpassOptions(args)...), "OpenSSH", "", prompt, password)
}

// launchSCPWithPassword uses a pinned absolute ssh executable and one extra
// process ancestry hop. As with SSH, it consumes password on every return.
func launchSCPWithPassword(args []string, prompt string, password []byte) (int, error) {
	defer clear(password)
	if !sshAskpassValidPassword(password) {
		return 1, errors.New("saved SSH password cannot be represented as a single OpenSSH askpass input line")
	}
	path, sshPath, commandArgs, err := scpAskpassCommand(args)
	if err != nil {
		return 1, err
	}
	return launchUnixWithAskpass(exec.Command(path, commandArgs...), "OpenSSH scp", sshPath, prompt, password)
}

func launchUnixWithAskpass(cmd *exec.Cmd, name, scpSSHPath, prompt string, password []byte) (int, error) {
	helper, err := os.Executable()
	if err != nil {
		return 1, fmt.Errorf("cannot locate SSH askpass helper: %w", err)
	}
	root := sshAskpassRoot{scp: scpSSHPath != ""}
	if root.scp {
		root.checkExecutables, err = sshAskpassSCPExecutableCheck(scpSSHPath)
		if err != nil {
			return 1, err
		}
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

	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = sshAskpassEnv(os.Environ(), helper, sshAskpassSocketEnv, socket)
	if root.scp {
		cmd.Env = append(cmd.Env, sshAskpassSCPEnv+"=1")
	}
	// Keep the command in the foreground terminal's original process group (no
	// detached session, PTY, or stdin pipe). The wrapper stays alive to serve
	// askpass, and also forwards signals addressed to the wrapper directly.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("cannot launch %s: %w", name, err)
	}
	root.process = cmd.Process
	served := make(chan struct{})
	go func() {
		defer close(served)
		defer cleanup()
		defer clear(password)
		serveSSHAskpass(listener, root, prompt, password)
	}()
	wait := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		cleanup()
		wait <- err
	}()
	for {
		select {
		case sig := <-signals:
			_ = cmd.Process.Signal(sig)
		case err := <-wait:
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
			return 1, fmt.Errorf("cannot wait for %s: %w", name, err)
		}
	}
}

type sshAskpassRoot struct {
	process          *os.Process
	scp              bool
	checkExecutables func(sshPID, helperPID int) bool
}

func (root sshAskpassRoot) accepts(helperPID int) bool {
	if helperPID == root.process.Pid {
		return false
	}
	sshPID, err := sshAskpassParent(helperPID)
	if err != nil || sshPID <= 1 || sshPID == helperPID {
		return false
	}
	if !root.scp {
		return sshPID == root.process.Pid
	}
	if sshPID == root.process.Pid {
		return false
	}
	scpPID, err := sshAskpassParent(sshPID)
	if err != nil || scpPID != root.process.Pid {
		return false
	}
	// Keep the scp PID tied to the actual process we started, not just
	// a matching numeric PID if scp is reaped while a request is pending.
	parent, err := sshAskpassParent(scpPID)
	return err == nil && parent == os.Getpid() &&
		(root.checkExecutables == nil || root.checkExecutables(sshPID, helperPID)) &&
		root.process.Signal(syscall.Signal(0)) == nil
}

func serveSSHAskpass(listener *net.UnixListener, root sshAskpassRoot, prompt string, password []byte) {
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		sent := func() bool {
			defer func() { _ = conn.Close() }()
			pid, ok := sshAskpassConnectionPeer(conn)
			if !ok || !root.accepts(pid) {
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
			// Check the SCP chain again at the point of disclosure: a process
			// may have exited or exec'd while the peer was sending the prompt.
			if root.scp && !root.accepts(pid) {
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
	if len(os.Args) != 2 || !filepath.IsAbs(socket) {
		return true, 1
	}
	prompt := os.Args[1]
	hint := os.Getenv("SSH_ASKPASS_PROMPT")
	confirmHost := sshAskpassHostKeyPrompt(prompt, hint)
	if !confirmHost && (hint != "" || !strings.HasSuffix(prompt, "'s password: ") || strings.ContainsAny(prompt, "\r\n")) {
		return true, 1
	}
	sshPID := os.Getppid()
	if sshPID <= 1 {
		return true, 1
	}
	rootPID, err := sshAskpassParent(sshPID)
	if err != nil || rootPID <= 1 || rootPID == sshPID {
		return true, 1
	}
	launcherPID := rootPID
	if os.Getenv(sshAskpassSCPEnv) == "1" {
		launcherPID, err = sshAskpassParent(rootPID)
		if err != nil || launcherPID <= 1 || launcherPID == rootPID || launcherPID == sshPID {
			return true, 1
		}
	}
	conn, err := net.DialTimeout("unix", socket, sshAskpassIOTimeout)
	if err != nil {
		return true, 1
	}
	defer func() { _ = conn.Close() }()
	endpoint := conn.(*net.UnixConn)
	if pid, ok := sshAskpassConnectionPeer(endpoint); !ok || pid != launcherPID {
		return true, 1
	}
	if confirmHost {
		// Keep terminal input independent of the password RPC and its
		// I/O deadline. The server never receives a confirmation answer.
		_ = conn.Close()
		if sshAskpassConfirmHostKey(prompt) {
			return true, 0
		}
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
