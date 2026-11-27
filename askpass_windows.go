package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	sshAskpassWindowsEnv    = "TSSH_WINDOWS_ASKPASS"
	sshAskpassPipeEnv       = "TSSH_ASKPASS_PIPE"
	sshAskpassPipePrefix    = `\\.\pipe\tssh-askpass-`
	sshAskpassPipeNonceSize = 16
)

func launchSSHWithPassword(args []string, password []byte) (int, error) {
	defer clear(password)
	if os.Getenv(sshAskpassWindowsEnv) != "1" {
		return 1, errSSHAskpassUnsupported
	}
	path, err := exec.LookPath("ssh.exe")
	if err != nil {
		return 1, errSSHAskpassUnsupported
	}
	// Opt-in uses the same PATH-selected OpenSSH as manual authentication.
	return launchWindowsAskpass(path, args, password)
}

func launchWindowsAskpass(path string, args []string, password []byte) (int, error) {
	defer clear(password)
	if !sshAskpassValidPassword(password) {
		return 1, errors.New("saved SSH password cannot be represented as a single OpenSSH askpass input line")
	}
	prompt, err := sshAskpassExpectedPrompt(args)
	if err != nil {
		return 1, err
	}
	helper, err := os.Executable()
	if err != nil {
		return 1, fmt.Errorf("cannot locate SSH askpass helper: %w", err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return 1, fmt.Errorf("cannot identify the current Windows account: %w", err)
	}
	var nonce [sshAskpassPipeNonceSize]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return 1, fmt.Errorf("cannot generate a private SSH askpass pipe name: %w", err)
	}
	pipe := sshAskpassPipePrefix + hex.EncodeToString(nonce[:])
	sid := user.User.Sid.String()
	// go-winio creates the first instance exclusively and rejects remote
	// clients. The protected DACL allows only this account.
	listener, err := winio.ListenPipe(pipe, &winio.PipeConfig{SecurityDescriptor: "O:" + sid + "D:P(A;;GA;;;" + sid + ")"})
	if err != nil {
		return 1, fmt.Errorf("cannot create private SSH askpass pipe: %w", err)
	}
	defer listener.Close()
	expires := time.Now().Add(sshAskpassLifetime)
	timeout := time.AfterFunc(time.Until(expires), func() { _ = listener.Close() })
	defer timeout.Stop()

	cmd := exec.Command(path, sshAskpassOptions(args)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = sshAskpassEnv(os.Environ(), helper, sshAskpassPipeEnv, pipe)
	// Share the parent's console. Ctrl+C is also delivered to OpenSSH.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("cannot launch OpenSSH: %w", err)
	}
	sshPID := uint32(cmd.Process.Pid)
	sshProcess, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, sshPID)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return 1, fmt.Errorf("cannot verify the OpenSSH process: %w", err)
	}
	defer windows.CloseHandle(sshProcess)
	served := make(chan struct{})
	go func() {
		defer close(served)
		defer listener.Close()
		defer clear(password)
		serveWindowsAskpass(listener, sshPID, sshProcess, user.User.Sid, expires, prompt, password)
	}()
	err = cmd.Wait()
	_ = listener.Close()
	<-served
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 1, fmt.Errorf("cannot wait for OpenSSH: %w", err)
}

func serveWindowsAskpass(listener net.Listener, sshPID uint32, sshProcess windows.Handle, sid *windows.SID, expires time.Time, prompt string, password []byte) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		sent := func() bool {
			defer conn.Close()
			pid, ok := windowsAskpassPipePID(conn, false)
			if !ok || pid == sshPID || !windowsAskpassChild(pid, sshPID, sshProcess, sid) {
				return false
			}
			now := time.Now()
			deadline := now.Add(sshAskpassIOTimeout)
			if expires.Before(deadline) {
				deadline = expires
			}
			if !now.Before(expires) || conn.SetDeadline(deadline) != nil || !windowsAskpassReadPrompt(conn, prompt) || !time.Now().Before(expires) {
				return false
			}
			var size [2]byte
			binary.BigEndian.PutUint16(size[:], uint16(len(password)))
			// Never reissue the password, including after a partial write.
			answer := net.Buffers{size[:], password}
			if _, err := answer.WriteTo(conn); err == nil {
				// Let the helper finish reading before closing the pipe. The
				// deadline bounds the wait even if the helper dies.
				var ack [1]byte
				_, _ = io.ReadFull(conn, ack[:])
			}
			return true
		}()
		if sent {
			return
		}
	}
}

func windowsAskpassPipePID(conn net.Conn, server bool) (uint32, bool) {
	pipe, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return 0, false
	}
	var pid uint32
	getPID := windows.GetNamedPipeClientProcessId
	if server {
		getPID = windows.GetNamedPipeServerProcessId
	}
	err := getPID(windows.Handle(pipe.Fd()), &pid)
	return pid, err == nil && pid != 0
}

func windowsAskpassChild(pid, parentPID uint32, parent windows.Handle, sid *windows.SID) bool {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	actualParent, err := windowsAskpassParent(process)
	// Also match the image to this executable, not just the user's SID.
	if err != nil || actualParent != parentPID || !windowsAskpassSameImageAndUser(process, sid) {
		return false
	}
	status, err := windows.WaitForSingleObject(parent, 0)
	return err == nil && status == uint32(windows.WAIT_TIMEOUT) && windowsAskpassCreatedAfter(process, parent)
}

func windowsAskpassParent(process windows.Handle) (uint32, error) {
	var pbi windows.PROCESS_BASIC_INFORMATION
	size := uint32(unsafe.Sizeof(pbi))
	err := windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&pbi), size, nil)
	return uint32(pbi.InheritedFromUniqueProcessId), err
}

func windowsAskpassCreatedAfter(child, parent windows.Handle) bool {
	var childStart, parentStart, exit, kernel, user windows.Filetime
	return windows.GetProcessTimes(child, &childStart, &exit, &kernel, &user) == nil &&
		windows.GetProcessTimes(parent, &parentStart, &exit, &kernel, &user) == nil &&
		childStart.Nanoseconds() >= parentStart.Nanoseconds()
}

func windowsAskpassSameImageAndUser(process windows.Handle, sid *windows.SID) bool {
	var token windows.Token
	if windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil || !sid.Equals(user.User.Sid) {
		return false
	}
	// Query the kernel's image path on both sides to compare like with like.
	image := func(p windows.Handle) string {
		buf := make([]uint16, 32768)
		size := uint32(len(buf))
		if windows.QueryFullProcessImageName(p, 0, &buf[0], &size) != nil {
			return ""
		}
		return windows.UTF16ToString(buf[:size])
	}
	a := image(process)
	b := image(windows.CurrentProcess())
	return a != "" && strings.EqualFold(a, b)
}

func windowsAskpassReadPrompt(r io.Reader, prompt string) bool {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil || int(binary.BigEndian.Uint16(size[:])) != len(prompt) {
		return false
	}
	request := make([]byte, len(prompt))
	_, err := io.ReadFull(r, request)
	return err == nil && string(request) == prompt
}

func sshAskpassHelper() (bool, int) {
	pipe, handled := os.LookupEnv(sshAskpassPipeEnv)
	if !handled {
		return false, 0
	}
	if !runWindowsAskpassHelper(pipe) {
		return true, 1
	}
	return true, 0
}

func runWindowsAskpassHelper(pipe string) bool {
	nonce, ok := strings.CutPrefix(pipe, sshAskpassPipePrefix)
	if !ok || len(nonce) != 2*sshAskpassPipeNonceSize || len(os.Args) != 2 || os.Getenv("SSH_ASKPASS_PROMPT") != "" {
		return false
	}
	if _, err := hex.DecodeString(nonce); err != nil {
		return false
	}
	if typ, err := windows.GetFileType(windows.Handle(os.Stdout.Fd())); err != nil || typ != windows.FILE_TYPE_PIPE {
		return false
	}
	prompt := os.Args[1]
	if len(prompt) > 65535 || !strings.HasSuffix(prompt, "'s password: ") || strings.ContainsAny(prompt, "\r\n") {
		return false
	}
	sshPID, err := windowsAskpassParent(windows.CurrentProcess())
	if err != nil || sshPID == 0 {
		return false
	}
	sshProcess, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, sshPID)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(sshProcess)
	launcherPID, err := windowsAskpassParent(sshProcess)
	if err != nil || launcherPID == 0 || !windowsAskpassCreatedAfter(windows.CurrentProcess(), sshProcess) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), sshAskpassIOTimeout)
	defer cancel()
	// Avoid GENERIC_WRITE, which also allows creating pipe instances.
	const access = windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
	conn, err := winio.DialPipeAccess(ctx, pipe, access)
	if err != nil {
		return false
	}
	defer conn.Close()
	pid, ok := windowsAskpassPipePID(conn, true)
	if !ok || pid != launcherPID {
		return false
	}
	launcher, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(launcher)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !windowsAskpassSameImageAndUser(launcher, user.User.Sid) || !windowsAskpassCreatedAfter(sshProcess, launcher) {
		return false
	}
	if conn.SetDeadline(time.Now().Add(sshAskpassIOTimeout)) != nil {
		return false
	}
	var size [2]byte
	binary.BigEndian.PutUint16(size[:], uint16(len(prompt)))
	request := net.Buffers{size[:], []byte(prompt)}
	if _, err := request.WriteTo(conn); err != nil {
		return false
	}
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return false
	}
	n := int(binary.BigEndian.Uint16(size[:]))
	var answer [sshAskpassMaxPassword + 1]byte
	defer clear(answer[:])
	if n == 0 || n > sshAskpassMaxPassword {
		return false
	}
	if _, err := io.ReadFull(conn, answer[:n]); err != nil || !sshAskpassValidPassword(answer[:n]) {
		return false
	}
	_, _ = conn.Write([]byte{0})
	answer[n] = '\n'
	_, err = os.Stdout.Write(answer[:n+1])
	return err == nil
}
