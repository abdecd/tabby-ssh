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
	sshAskpassPipeEnv       = "TSSH_ASKPASS_PIPE"
	sshAskpassPipePrefix    = `\\.\pipe\tssh-askpass-`
	sshAskpassPipeNonceSize = 16
)

func launchSSHWithPassword(args []string, password []byte) (int, error) {
	defer clear(password)
	if !sshAskpassEnabled() {
		return 1, errSSHAskpassUnsupported
	}
	path, err := exec.LookPath("ssh.exe")
	if err != nil {
		return 1, errSSHAskpassUnsupported
	}
	// Opt-in uses the same PATH-selected OpenSSH as manual authentication.
	return launchWindowsAskpass(path, args, password)
}

func launchSCPWithPassword(args []string, prompt string, password []byte) (int, error) {
	defer clear(password)
	if !sshAskpassEnabled() {
		return 1, errSSHAskpassUnsupported
	}
	if !sshAskpassValidPassword(password) {
		return 1, errors.New("saved SSH password cannot be represented as a single OpenSSH askpass input line")
	}
	path, sshPath, commandArgs, err := scpAskpassCommand(args)
	if err != nil {
		return 1, err
	}
	// Keep the selected image open without sharing write/delete access. Compare
	// the child's kernel image to this file's native path rather than a DOS
	// path, which may have drive-letter, extended-path or short-name aliases.
	name, err := windows.UTF16PtrFromString(sshPath)
	if err != nil {
		return 1, fmt.Errorf("cannot verify the OpenSSH ssh image: %w", err)
	}
	image, err := windows.CreateFile(name, windows.FILE_READ_DATA|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return 1, fmt.Errorf("cannot open the OpenSSH ssh image: %w", err)
	}
	defer func() { _ = windows.CloseHandle(image) }()
	var nativePath [32768]uint16
	const volumeNameNT = 0x2 // VOLUME_NAME_NT | FILE_NAME_NORMALIZED
	n, err := windows.GetFinalPathNameByHandle(image, &nativePath[0], uint32(len(nativePath)), volumeNameNT)
	if err != nil {
		return 1, fmt.Errorf("cannot resolve the OpenSSH ssh image: %w", err)
	}
	if n == 0 || n >= uint32(len(nativePath)) {
		return 1, errors.New("cannot resolve the OpenSSH ssh image: invalid image path length")
	}
	return launchWindowsAskpassCommand(path, commandArgs, prompt, windows.UTF16ToString(nativePath[:n]), password)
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
	return launchWindowsAskpassCommand(path, sshAskpassOptions(args), prompt, "", password)
}

// sshImage is empty for a direct SSH session. For SCP it identifies the
// required SSH process between the launched SCP process and the helper.
func launchWindowsAskpassCommand(path string, args []string, prompt, sshImage string, password []byte) (int, error) {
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
	defer func() { _ = listener.Close() }()
	expires := time.Now().Add(sshAskpassLifetime)
	timeout := time.AfterFunc(time.Until(expires), func() { _ = listener.Close() })
	defer timeout.Stop()

	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = sshAskpassEnv(os.Environ(), helper, sshAskpassPipeEnv, pipe)
	if sshImage != "" {
		cmd.Env = append(cmd.Env, sshAskpassSCPEnv+"=1")
	}
	// Share the parent's console. Ctrl+C is also delivered to OpenSSH.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("cannot launch OpenSSH: %w", err)
	}
	// Start holds the original process handle until Wait, so this PID cannot
	// be reused while we open our own handle for the verifier.
	rootPID := uint32(cmd.Process.Pid)
	root, err := windowsAskpassOpenProcess(rootPID)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return 1, fmt.Errorf("cannot verify the OpenSSH process: %w", err)
	}
	defer func() { _ = windows.CloseHandle(root) }()
	served := make(chan struct{})
	go func() {
		defer close(served)
		defer func() { _ = listener.Close() }()
		defer clear(password)
		serveWindowsAskpass(listener, rootPID, root, user.User.Sid, expires, prompt, sshImage, password)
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

func serveWindowsAskpass(listener net.Listener, rootPID uint32, root windows.Handle, sid *windows.SID, expires time.Time, prompt, sshImage string, password []byte) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		sent := func() bool {
			defer func() { _ = conn.Close() }()
			pid, ok := windowsAskpassPipePID(conn, false)
			if !ok {
				return false
			}
			peer := windowsAskpassOpenPeer(pid, rootPID, root, sid, sshImage)
			if peer == nil {
				return false
			}
			defer peer.close()
			now := time.Now()
			deadline := now.Add(sshAskpassIOTimeout)
			if expires.Before(deadline) {
				deadline = expires
			}
			if !now.Before(expires) || conn.SetDeadline(deadline) != nil || !windowsAskpassReadPrompt(conn, prompt) || !peer.live(root) || !time.Now().Before(expires) {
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

func windowsAskpassOpenProcess(pid uint32) (windows.Handle, error) {
	return windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
}

type windowsAskpassPeer struct {
	helper windows.Handle
	ssh    windows.Handle // only set for SCP, where ssh is the intermediary
}

func (peer *windowsAskpassPeer) close() {
	_ = windows.CloseHandle(peer.helper)
	if peer.ssh != 0 {
		_ = windows.CloseHandle(peer.ssh)
	}
}

func (peer *windowsAskpassPeer) live(root windows.Handle) bool {
	return windowsAskpassProcessLive(peer.helper) && (peer.ssh == 0 || windowsAskpassProcessLive(peer.ssh)) && windowsAskpassProcessLive(root)
}

// Keep verified process handles open until the attempt ends so their PIDs
// cannot be reused between checking ancestry and writing the password.
func windowsAskpassOpenPeer(pid, rootPID uint32, root windows.Handle, sid *windows.SID, sshImage string) (verified *windowsAskpassPeer) {
	if pid == rootPID {
		return nil
	}
	helper, err := windowsAskpassOpenProcess(pid)
	if err != nil {
		return nil
	}
	peer := &windowsAskpassPeer{helper: helper}
	defer func() {
		if verified == nil {
			peer.close()
		}
	}()
	parent, err := windowsAskpassParent(helper)
	if err != nil || parent == 0 || parent == pid || !windowsAskpassSameImageAndUser(helper, sid) {
		return nil
	}
	if sshImage == "" {
		if parent != rootPID || !windowsAskpassCreatedAfter(helper, root) || !peer.live(root) {
			return nil
		}
		return peer
	}
	// Require exactly helper -> pinned ssh -> launched scp, not simply
	// a descendant of scp (or a direct child that happens to be our image).
	if parent == rootPID {
		return nil
	}
	peer.ssh, err = windowsAskpassOpenProcess(parent)
	if err != nil {
		return nil
	}
	grandparent, err := windowsAskpassParent(peer.ssh)
	if err != nil || grandparent != rootPID || !windowsAskpassSameUser(root, sid) || !windowsAskpassSameUser(peer.ssh, sid) ||
		windowsAskpassImage(peer.ssh, windows.PROCESS_NAME_NATIVE) != sshImage ||
		!windowsAskpassCreatedAfter(helper, peer.ssh) || !windowsAskpassCreatedAfter(peer.ssh, root) || !peer.live(root) {
		return nil
	}
	return peer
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

func windowsAskpassLiveLink(child, parent windows.Handle) bool {
	return windowsAskpassCreatedAfter(child, parent) && windowsAskpassProcessLive(child) && windowsAskpassProcessLive(parent)
}

func windowsAskpassProcessLive(process windows.Handle) bool {
	status, err := windows.WaitForSingleObject(process, 0)
	return err == nil && status == uint32(windows.WAIT_TIMEOUT)
}

func windowsAskpassSameUser(process windows.Handle, sid *windows.SID) bool {
	var token windows.Token
	if windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer func() { _ = token.Close() }()
	user, err := token.GetTokenUser()
	return err == nil && sid.Equals(user.User.Sid)
}

func windowsAskpassImage(process windows.Handle, flags uint32) string {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(process, flags, &buf[0], &size) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}

func windowsAskpassSameImageAndUser(process windows.Handle, sid *windows.SID) bool {
	if !windowsAskpassSameUser(process, sid) {
		return false
	}
	// Query the kernel's image path on both sides to compare like with like.
	image := windowsAskpassImage(process, 0)
	return image != "" && strings.EqualFold(image, windowsAskpassImage(windows.CurrentProcess(), 0))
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
	if !ok || len(nonce) != 2*sshAskpassPipeNonceSize || len(os.Args) != 2 {
		return false
	}
	if _, err := hex.DecodeString(nonce); err != nil {
		return false
	}
	if typ, err := windows.GetFileType(windows.Handle(os.Stdout.Fd())); err != nil || typ != windows.FILE_TYPE_PIPE {
		return false
	}
	prompt := os.Args[1]
	hint := os.Getenv("SSH_ASKPASS_PROMPT")
	confirmHost := sshAskpassHostKeyPrompt(prompt, hint)
	if !confirmHost && (len(prompt) > 65535 || hint != "" || !strings.HasSuffix(prompt, "'s password: ") || strings.ContainsAny(prompt, "\r\n")) {
		return false
	}
	helper := windows.CurrentProcess()
	helperPID := windows.GetCurrentProcessId()
	sshPID, err := windowsAskpassParent(helper)
	if err != nil || sshPID == 0 || sshPID == helperPID {
		return false
	}
	sshProcess, err := windowsAskpassOpenProcess(sshPID)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(sshProcess) }()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !windowsAskpassLiveLink(helper, sshProcess) {
		return false
	}
	launcherChild, launcherChildPID := sshProcess, sshPID
	if os.Getenv(sshAskpassSCPEnv) == "1" {
		// Mirror the server's exact depth. The server has the pinned SSH
		// image; here authenticate the chain to the same-image pipe server.
		scpPID, err := windowsAskpassParent(sshProcess)
		if err != nil || scpPID == 0 || scpPID == sshPID || scpPID == helperPID {
			return false
		}
		scp, err := windowsAskpassOpenProcess(scpPID)
		if err != nil {
			return false
		}
		defer func() { _ = windows.CloseHandle(scp) }()
		if !windowsAskpassSameUser(sshProcess, user.User.Sid) || !windowsAskpassSameUser(scp, user.User.Sid) ||
			!windowsAskpassLiveLink(sshProcess, scp) {
			return false
		}
		launcherChild, launcherChildPID = scp, scpPID
	}
	launcherPID, err := windowsAskpassParent(launcherChild)
	if err != nil || launcherPID == 0 || launcherPID == launcherChildPID || launcherPID == sshPID || launcherPID == helperPID {
		return false
	}
	launcher, err := windowsAskpassOpenProcess(launcherPID)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(launcher) }()
	if !windowsAskpassSameImageAndUser(launcher, user.User.Sid) || !windowsAskpassLiveLink(launcherChild, launcher) {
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
	defer func() { _ = conn.Close() }()
	pid, ok := windowsAskpassPipePID(conn, true)
	if !ok || pid != launcherPID || !windowsAskpassProcessLive(sshProcess) || !windowsAskpassLiveLink(launcherChild, launcher) {
		return false
	}
	if confirmHost {
		_ = conn.Close() // Do not hold open or submit a password RPC while the user reads.
		return sshAskpassConfirmHostKey(prompt)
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
