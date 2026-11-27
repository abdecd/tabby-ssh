package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const (
	testWindowsAskpassPassword = "synthetic saved ' $ 测试 "
	testWindowsAskpassPrompt   = "tester@localhost's password: "
	testWindowsAskpassMode     = "TSSH_TEST_WINDOWS_ASKPASS"
	testWindowsAskpassRole     = "TSSH_TEST_WINDOWS_ASKPASS_ROLE"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(testWindowsAskpassMode); mode != "" {
		if mode == "scp-transfer" {
			switch os.Getenv(testWindowsAskpassRole) {
			case "probe":
				os.Exit(testWindowsAskpassProbe())
			case "relay":
				os.Exit(testWindowsRunAskpassChild(os.Getenv("SSH_ASKPASS"), "probe"))
			case "relay-extra":
				os.Exit(testWindowsRunAskpassChild(os.Args[0], "relay"))
			}
			if strings.EqualFold(filepath.Base(os.Args[0]), "scp.exe") {
				os.Exit(testWindowsFakeSCP())
			}
		}
		if strings.EqualFold(filepath.Base(os.Args[0]), "ssh.exe") {
			os.Exit(testWindowsFakeSSH(mode))
		}
	}
	if handled, code := sshAskpassHelper(); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestWindowsAskpassPipe(t *testing.T) {
	testWindowsAskpassInstallClients(t, "ssh.exe")
	t.Setenv("tssh_askpass_scp", "1") // The direct SSH launch must remove inherited SCP mode.
	args := []string{"-o", "HostName=LOCALHOST", "-l", "tester", "--", "LOCALHOST"}
	t.Setenv(sshAskpassWindowsEnv, "")
	if _, err := launchSSHWithPassword(args, []byte(testWindowsAskpassPassword)); !errors.Is(err, errSSHAskpassUnsupported) {
		t.Fatalf("automatic password entry was not disabled by default: %v", err)
	}
	t.Setenv(sshAskpassWindowsEnv, "1")
	for _, tc := range []struct {
		mode string
		exit int
	}{{"transfer", 38}, {"no-prompt", 255}} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv(testWindowsAskpassMode, tc.mode)
			t.Setenv("ssh_askpass", "must-not-be-used")
			t.Setenv("SSH_ASKPASS_REQUIRE", "never")
			t.Setenv("SSH_ASKPASS_PROMPT", "confirm")
			password := []byte(testWindowsAskpassPassword)
			code, err := launchSSHWithPassword(args, password)
			if code != tc.exit || err != nil {
				t.Fatalf("exit = %d, err = %v; want %d", code, err, tc.exit)
			}
			if !bytes.Equal(password, make([]byte, len(password))) {
				t.Fatal("password was not cleared")
			}
		})
	}
}

func testWindowsAskpassInstallClients(t *testing.T, names ...string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	// Select the clients through PATH and exercise an -S path with spaces.
	dir := filepath.Join(t.TempDir(), "Git for Windows", "usr", "bin")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), image, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestWindowsSCPAskpassPipe(t *testing.T) {
	testWindowsAskpassInstallClients(t, "scp.exe", "ssh.exe", "other-ssh.exe")
	t.Setenv(testWindowsAskpassMode, "scp-transfer")
	t.Setenv(testWindowsAskpassRole, "")
	args := []string{"-o", "HostName=LOCALHOST", "-o", "User=tester", "--", `C:\some file`, "localhost:remote"}
	t.Setenv(sshAskpassWindowsEnv, "")
	password := []byte(testWindowsAskpassPassword)
	if _, err := launchSCPWithPassword(args, testWindowsAskpassPrompt, password); !errors.Is(err, errSSHAskpassUnsupported) {
		t.Fatalf("automatic password entry was not disabled by default: %v", err)
	}
	if !bytes.Equal(password, make([]byte, len(password))) {
		t.Fatal("password was not cleared after disabled launch")
	}
	t.Setenv(sshAskpassWindowsEnv, "1")
	t.Setenv("tssh_askpass_scp", "invalid")
	password = []byte(testWindowsAskpassPassword)
	if code, err := launchSCPWithPassword(args, testWindowsAskpassPrompt, password); code != 38 || err != nil {
		t.Fatalf("exit = %d, err = %v; want 38", code, err)
	}
	if !bytes.Equal(password, make([]byte, len(password))) {
		t.Fatal("password was not cleared")
	}
}

func testWindowsFakeSCP() int {
	if len(os.Args) < 3 || os.Args[1] != "-S" || !filepath.IsAbs(os.Args[2]) ||
		!strings.EqualFold(os.Args[2], filepath.Join(filepath.Dir(os.Args[0]), "ssh.exe")) || os.Getenv(sshAskpassSCPEnv) != "1" {
		fmt.Fprintln(os.Stderr, "fake Windows scp: invalid pinned SSH command or mode")
		return 85
	}
	ssh, helper := os.Args[2], os.Getenv("SSH_ASKPASS")
	// Reproduce the protocol directly so the server—not just the helper's
	// mirrored verification—rejects direct, unpinned, and deeper peers.
	for _, tc := range []struct{ path, role string }{
		{helper, "probe"},
		{filepath.Join(filepath.Dir(ssh), "other-ssh.exe"), "relay"},
		{ssh, "relay-extra"},
	} {
		if testWindowsRunAskpassChild(tc.path, tc.role) != 0 {
			fmt.Fprintln(os.Stderr, "fake Windows scp: unexpected result probing", tc.role, tc.path)
			return 85
		}
	}
	cmd := exec.Command(ssh, os.Args[3:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "fake Windows scp: could not start ssh:", err)
		return 85
	}
	return 0
}

func testWindowsRunAskpassChild(path, role string) int {
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), testWindowsAskpassRole+"="+role)
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintln(os.Stderr, "fake Windows askpass child:", err, string(out))
		return 86
	}
	return 0
}

func testWindowsAskpassProbe() int {
	ctx, cancel := context.WithTimeout(context.Background(), sshAskpassIOTimeout)
	defer cancel()
	const access = windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
	conn, err := winio.DialPipeAccess(ctx, os.Getenv(sshAskpassPipeEnv), access)
	if err != nil {
		return 87
	}
	defer func() { _ = conn.Close() }()
	if conn.SetDeadline(time.Now().Add(sshAskpassIOTimeout)) != nil {
		return 87
	}
	msg := binary.BigEndian.AppendUint16(nil, uint16(len(testWindowsAskpassPrompt)))
	_, _ = conn.Write(append(msg, testWindowsAskpassPrompt...))
	var answer [1]byte
	if n, err := conn.Read(answer[:]); n != 0 || err == nil {
		return 88
	}
	return 0
}

func testWindowsFakeSSH(mode string) int {
	reject := func(reason string) int {
		fmt.Fprintln(os.Stderr, "fake Windows ssh:", reason)
		return 84
	}
	helper := os.Getenv("SSH_ASKPASS")
	if !filepath.IsAbs(helper) || os.Getenv("SSH_ASKPASS_REQUIRE") != "force" || os.Getenv("SSH_ASKPASS_PROMPT") != "" ||
		!strings.HasPrefix(os.Getenv(sshAskpassPipeEnv), sshAskpassPipePrefix) {
		return reject("askpass environment")
	}
	if got := os.Getenv(sshAskpassSCPEnv); (mode == "scp-transfer" && got != "1") || (mode != "scp-transfer" && got != "") {
		return reject("unexpected SCP askpass mode")
	}
	for _, arg := range append(slices.Clone(os.Args), os.Environ()...) {
		if strings.Contains(arg, testWindowsAskpassPassword) {
			return reject("password was in argv or environment")
		}
	}
	for _, option := range []string{"StrictHostKeyChecking=ask", "VerifyHostKeyDNS=no", "ControlMaster=no", "ProxyCommand=none", "KbdInteractiveAuthentication=no", "NumberOfPasswordPrompts=1"} {
		if !slices.Contains(os.Args, option) {
			return reject("missing " + option)
		}
	}
	if mode == "no-prompt" {
		return 255
	}
	for _, tc := range []struct{ prompt, hint string }{
		{"tester@other's password: ", ""},
		{testWindowsAskpassPrompt, "confirm"},
		{"Enter passphrase for key:", ""},
	} {
		cmd := exec.Command(helper, tc.prompt)
		if tc.hint != "" {
			cmd.Env = append(os.Environ(), "SSH_ASKPASS_PROMPT="+tc.hint)
		}
		if out, err := cmd.Output(); len(out) != 0 || err == nil {
			return reject("unexpected answer to a mismatched prompt")
		}
	}
	if out, err := exec.Command(helper, testWindowsAskpassPrompt).Output(); string(out) != testWindowsAskpassPassword+"\n" || err != nil {
		return reject("the authenticated helper did not get the expected password")
	}
	if out, err := exec.Command(helper, testWindowsAskpassPrompt).Output(); len(out) != 0 || err == nil {
		return reject("password was delivered more than once")
	}
	return 38
}
