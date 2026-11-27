package unlockagent

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"strings"
	"syscall"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func pipeEndpoint() (string, *windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", nil, err
	}
	sid := user.User.Sid
	return `\\.\pipe\tabby-unlock-v1-` + sid.String(), sid, nil
}

func dialAgent(ctx context.Context) (net.Conn, error) {
	path, sid, err := pipeEndpoint()
	if err != nil {
		return nil, err
	}
	return dialWindows(ctx, path, sid)
}

func dialWindows(ctx context.Context, path string, sid *windows.SID) (net.Conn, error) {
	// Use only client-side data rights; in particular avoid GENERIC_WRITE's
	// FILE_CREATE_PIPE_INSTANCE alias. Keep winio's anonymous SQOS level.
	const access = windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
	conn, err := winio.DialPipeAccess(ctx, path, access)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return nil, errAbsent
		}
		return nil, err
	}
	if err := verifyPipePeer(conn, sid, true); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func listenAgent() (net.Listener, error) {
	path, sid, err := pipeEndpoint()
	if err != nil {
		return nil, err
	}
	return listenWindows(path, sid)
}

func listenWindows(path string, sid *windows.SID) (net.Listener, error) {
	id := sid.String()
	// Protected DACL allowing only the current account. go-winio v0.6.2
	// creates the first instance exclusively and rejects remote clients.
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: "O:" + id + "D:P(A;;GA;;;" + id + ")"})
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_PIPE_BUSY) {
		return nil, errRunning
	}
	return listener, err
}

func verifyClient(conn net.Conn) error {
	_, sid, err := pipeEndpoint()
	if err != nil {
		return err
	}
	return verifyPipePeer(conn, sid, false)
}

func verifyPipePeer(conn net.Conn, sid *windows.SID, server bool) error {
	p, ok := conn.(interface{ Fd() uintptr }) // implemented by go-winio v0.6.2
	if !ok {
		return errPeer
	}
	var pid uint32
	pipe := windows.Handle(p.Fd())
	var err error
	if server {
		err = windows.GetNamedPipeServerProcessId(pipe, &pid)
	} else {
		err = windows.GetNamedPipeClientProcessId(pipe, &pid)
	}
	if err != nil || pid == 0 {
		return errPeer
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return errPeer
	}
	defer func() { _ = windows.CloseHandle(process) }()
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return errPeer
	}
	defer func() { _ = token.Close() }()
	user, err := token.GetTokenUser()
	if err != nil || !sid.Equals(user.User.Sid) {
		return errPeer
	}
	if server {
		// Do not send a passphrase to a pipe squatter running under a
		// different executable even if it has the current user's SID.
		peerImage, err := processImage(process)
		if err != nil {
			return errPeer
		}
		ourImage, err := processImage(windows.CurrentProcess())
		if err != nil || !strings.EqualFold(peerImage, ourImage) {
			return errPeer
		}
	}
	return nil
}

func processImage(process windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_PATH)
	for {
		size := uint32(len(buf))
		err := windows.QueryFullProcessImageName(process, 0, &buf[0], &size)
		if err == nil {
			return windows.UTF16ToString(buf[:size]), nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || len(buf) >= 32768 {
			return "", err
		}
		buf = make([]uint16, min(len(buf)*2, 32768))
	}
}

func isDisconnected(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) ||
		errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)
}

func configureChild(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP,
	}
}

// Windows error reporting/minidump/pagefile policy is outside the cache.
func protectMemory() error { return nil }
