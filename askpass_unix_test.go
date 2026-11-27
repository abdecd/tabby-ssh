//go:build linux || darwin

package main

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"tssh/internal/unlockagent"
)

const (
	fakeSSHPassword = "fixture with spaces ' $ ☃ "
	fakeSSHPrompt   = "SomeUser@localhost's password: "
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 {
		switch filepath.Base(os.Args[0]) {
		case "ssh":
			if os.Getenv("TSSH_TEST_FAKE_SSH") != "" {
				os.Exit(testFakeSSH())
			}
		case "scp":
			if os.Getenv("TSSH_TEST_FAKE_SCP") != "" {
				os.Exit(testFakeSCP())
			}
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "fake-askpass-socket-probe" && os.Getenv("TSSH_TEST_FAKE_SCP") != "" {
		os.Exit(testFakeSCPSocketProbe())
	}
	if handled, code := sshAskpassHelper(); handled {
		os.Exit(code)
	}
	if len(os.Args) == 2 && os.Args[1] == unlockagent.Command && os.Getenv("TSSH_TEST_UNLOCK_AGENT") == "1" {
		if err := unlockagent.Run(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSSHAskpassFakeSSH(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(dir, "ssh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SSH_ASKPASS", "must-not-be-used")
	t.Setenv("SSH_ASKPASS_REQUIRE", "never")
	t.Setenv("SSH_ASKPASS_PROMPT", "confirm")
	t.Setenv(sshAskpassSCPEnv, "1") // must not alter ordinary SSH attribution
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"transfer", 38},
		{"without-prompt", 255},
		{"interrupt", 130},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("TSSH_TEST_FAKE_SSH", tc.mode)
			capture := filepath.Join(t.TempDir(), "socket-path")
			t.Setenv("TSSH_TEST_SOCKET_CAPTURE", capture)
			password := []byte(fakeSSHPassword)
			args := []string{"-o", "HostName=LOCALHOST", "-l", "SomeUser", "--", "LOCALHOST"}
			code, err := launchSSHWithPassword(args, password)
			if err != nil || code != tc.code {
				t.Fatalf("launchSSHWithPassword returned (%d, %v); want (%d, nil)", code, err, tc.code)
			}
			if !bytes.Equal(password, make([]byte, len(password))) {
				t.Fatal("password bytes not cleared")
			}
			socket, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Dir(string(socket))); !os.IsNotExist(err) {
				t.Fatalf("private socket directory not removed: %v", err)
			}
		})
	}
}

func TestSCPAskpassFakeSCP(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	image, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scp", "ssh", "unselected-ssh"} {
		if err := os.WriteFile(filepath.Join(dir, name), image, 0700); err != nil {
			t.Fatal(err)
		}
	}
	sshPath, err := filepath.EvalSymlinks(filepath.Join(dir, "ssh"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TSSH_TEST_SCP_SSH", sshPath)
	t.Setenv(sshAskpassSCPEnv, "unexpected-inherited-value")
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"transfer", 38},
		{"wrong-ancestry", 39},
		{"wrong-ssh", 40},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if tc.mode == "wrong-ssh" && runtime.GOOS != "linux" {
				t.Skip("checks running executable identity on Linux")
			}
			t.Setenv("TSSH_TEST_FAKE_SCP", tc.mode)
			capture := filepath.Join(t.TempDir(), "socket-path")
			t.Setenv("TSSH_TEST_SOCKET_CAPTURE", capture)
			password := []byte(fakeSSHPassword)
			args := []string{"-o", "HostName=LOCALHOST", "-o", "User=SomeUser", "--", "/tmp/file", "LOCALHOST:dest"}
			code, err := launchSCPWithPassword(args, fakeSSHPrompt, password)
			if err != nil || code != tc.code {
				t.Fatalf("launchSCPWithPassword returned (%d, %v); want (%d, nil)", code, err, tc.code)
			}
			if !bytes.Equal(password, make([]byte, len(password))) {
				t.Fatal("password bytes not cleared")
			}
			socket, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Dir(string(socket))); !os.IsNotExist(err) {
				t.Fatalf("private socket directory not removed: %v", err)
			}
		})
	}
}

func testFakeSCP() int {
	fail := func(reason string) int {
		fmt.Fprintln(os.Stderr, "fake scp:", reason)
		return 85
	}
	sshPath := os.Getenv("TSSH_TEST_SCP_SSH")
	if os.Args[1] != "-S" || os.Args[2] != sshPath || !filepath.IsAbs(sshPath) || os.Getenv(sshAskpassSCPEnv) != "1" {
		return fail("missing pinned SSH or SCP mode")
	}
	socket, helper := os.Getenv(sshAskpassSocketEnv), os.Getenv("SSH_ASKPASS")
	if !filepath.IsAbs(socket) || !filepath.IsAbs(helper) || os.Getenv("SSH_ASKPASS_REQUIRE") != "force" {
		return fail("askpass environment")
	}
	if err := os.WriteFile(os.Getenv("TSSH_TEST_SOCKET_CAPTURE"), []byte(socket), 0600); err != nil {
		return fail("cannot capture socket path")
	}
	mode := os.Getenv("TSSH_TEST_FAKE_SCP")
	if mode == "wrong-ancestry" {
		// One hop too short, first with the real helper to exercise its
		// mirror check, then with a raw socket request to exercise the server.
		if out, err := exec.Command(helper, fakeSSHPrompt).Output(); len(out) != 0 || err == nil {
			return fail("helper accepted the wrong ancestry")
		}
		if out, err := exec.Command(helper, "fake-askpass-socket-probe").CombinedOutput(); err != nil {
			return fail(fmt.Sprintf("server did not reject the wrong ancestry: %v: %s", err, out))
		}
		return 39
	}
	cmd := exec.Command(sshPath, os.Args[3:]...)
	if mode == "wrong-ssh" {
		// Use an executable with the same argv[0], contents and topology,
		// but a different file identity from the one selected by -S.
		cmd.Path = filepath.Join(filepath.Dir(sshPath), "unselected-ssh")
	}
	cmd.Env = append(os.Environ(), "TSSH_TEST_FAKE_SSH="+mode)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode()
		}
		return fail(err.Error())
	}
	return 0
}

func testFakeSCPSocketProbe() int {
	socket := os.Getenv(sshAskpassSocketEnv)
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return 1
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(sshAskpassIOTimeout))
	_, _ = io.WriteString(conn, fakeSSHPrompt)
	_ = conn.CloseWrite()
	if out, err := io.ReadAll(conn); len(out) != 0 || os.IsTimeout(err) {
		return 1
	}
	return 0
}

func TestSSHAskpassRejectsUnrepresentablePasswordAndMissingTarget(t *testing.T) {
	for _, s := range []string{"", "nul\x00byte", "new\nline", "new\rline", strings.Repeat("X", sshAskpassMaxPassword+1)} {
		password := []byte(s)
		if code, err := launchSSHWithPassword(nil, password); code != 1 || err == nil {
			t.Fatal("invalid password accepted")
		}
		if !bytes.Equal(password, make([]byte, len(password))) {
			t.Fatal("invalid password not cleared")
		}
	}
	if code, err := launchSSHWithPassword([]string{"--", "localhost"}, []byte(fakeSSHPassword)); code != 1 || err == nil {
		t.Fatal("missing explicit host and user options accepted")
	}
}

func testFakeSSH() (code int) {
	fail := func(reason string) int {
		fmt.Fprintln(os.Stderr, "fake ssh:", reason)
		return 84
	}
	socket := os.Getenv(sshAskpassSocketEnv)
	helper := os.Getenv("SSH_ASKPASS")
	if !filepath.IsAbs(socket) || !filepath.IsAbs(helper) || os.Getenv("SSH_ASKPASS_REQUIRE") != "force" || os.Getenv("SSH_ASKPASS_PROMPT") != "" {
		return fail("askpass environment")
	}
	for _, item := range append(slices.Clone(os.Args), os.Environ()...) {
		if strings.Contains(item, fakeSSHPassword) {
			return fail("password was in argv or env")
		}
	}
	for _, option := range []string{"StrictHostKeyChecking=ask", "VerifyHostKeyDNS=no", "ControlMaster=no", "ControlPath=none", "ProxyCommand=none", "ProxyJump=none", "KbdInteractiveAuthentication=no", "PreferredAuthentications=publickey,password", "NumberOfPasswordPrompts=1"} {
		if !slices.Contains(os.Args, option) {
			return fail("missing " + option)
		}
	}
	for _, entry := range []struct {
		path string
		perm os.FileMode
	}{
		{filepath.Dir(socket), 0700}, {socket, 0600},
	} {
		st, err := os.Stat(entry.path)
		if err != nil || st.Mode().Perm() != entry.perm {
			return fail("askpass endpoint not private")
		}
	}
	if err := os.WriteFile(os.Getenv("TSSH_TEST_SOCKET_CAPTURE"), []byte(socket), 0600); err != nil {
		return fail("cannot capture socket path")
	}
	switch os.Getenv("TSSH_TEST_FAKE_SSH") {
	case "interrupt":
		// Simulate a process signal addressed only to the wrapper.
		if err := syscall.Kill(os.Getppid(), syscall.SIGINT); err != nil {
			return fail("could not send wrapper interrupt")
		}
		for {
			time.Sleep(time.Second) // test times out if the wrapper does not forward
		}
	case "without-prompt":
		return 255
	case "wrong-ssh":
		if out, err := exec.Command(helper, fakeSSHPrompt).Output(); len(out) != 0 || err == nil {
			return fail("accepted helper of an unselected SSH executable")
		}
		return 40
	}
	if runtime.GOOS == "linux" && os.Getenv(sshAskpassSCPEnv) == "1" {
		// Even a correct prompt from an exact grandchild of scp must not
		// be answered if the peer is not running the launcher image.
		unselectedHelper := filepath.Join(filepath.Dir(os.Args[0]), "unselected-ssh")
		if out, err := exec.Command(unselectedHelper, fakeSSHPrompt).Output(); len(out) != 0 || err == nil {
			return fail("accepted unselected askpass helper executable")
		}
	}
	for _, probe := range []struct{ prompt, hint string }{
		{"Are you sure you want to continue connecting (yes/no/[fingerprint])? ", "confirm"},
		{"Enter passphrase for key '/tmp/key': ", ""},
		{"One-time password: ", ""},
		{"Enter SomeUser@localhost's old password: ", ""},
		{"OtherUser@localhost's password: ", ""},
		{"SomeUser@different.example's password: ", ""},
		{"Do not trust SomeUser@localhost's password: ", ""},
		{fakeSSHPrompt, "confirm"},
		{fakeSSHPrompt, "none"},
	} {
		cmd := exec.Command(helper, probe.prompt)
		cmd.Env = append(os.Environ(), "SSH_ASKPASS_PROMPT="+probe.hint)
		if out, err := cmd.Output(); len(out) != 0 || err == nil {
			return fail("accepted unrelated prompt or hint")
		}
	}
	// Socket path visibility alone must not grant access. Even the SSH
	// process itself is not the direct askpass child expected by the server.
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return fail("failed direct socket probe")
	}
	_, _ = io.WriteString(conn, fakeSSHPrompt)
	_ = conn.CloseWrite()
	out, _ := io.ReadAll(conn)
	_ = conn.Close()
	if len(out) != 0 {
		return fail("accepted request not from askpass child")
	}
	if out, err := exec.Command(helper, fakeSSHPrompt).Output(); string(out) != fakeSSHPassword+"\n" || err != nil {
		return fail("exact password prompt did not receive the fixture")
	}
	if out, err := exec.Command(helper, fakeSSHPrompt).Output(); len(out) != 0 || err == nil {
		return fail("password could be requested again")
	}
	return 38
}
