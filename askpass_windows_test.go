package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	testWindowsAskpassPassword = "synthetic saved ' $ 测试 "
	testWindowsAskpassPrompt   = "tester@localhost's password: "
	testWindowsAskpassMode     = "TSSH_TEST_WINDOWS_ASKPASS"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(testWindowsAskpassMode); mode != "" && strings.EqualFold(filepath.Base(os.Args[0]), "ssh.exe") {
		os.Exit(testWindowsFakeSSH(mode))
	}
	if handled, code := sshAskpassHelper(); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestWindowsAskpassPipe(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	// Use a PATH entry outside System32 to exercise the same selection path
	// as a Git for Windows client, without depending on a real SSH server.
	fakeDir := filepath.Join(t.TempDir(), "Git for Windows", "usr", "bin")
	if err := os.MkdirAll(fakeDir, 0700); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(fakeDir, "ssh.exe")
	if err := os.WriteFile(fake, image, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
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
	for _, arg := range append(slices.Clone(os.Args), os.Environ()...) {
		if strings.Contains(arg, testWindowsAskpassPassword) {
			return reject("password was in argv or environment")
		}
	}
	for _, option := range []string{"StrictHostKeyChecking=yes", "VerifyHostKeyDNS=no", "ControlMaster=no", "ProxyCommand=none", "KbdInteractiveAuthentication=no", "NumberOfPasswordPrompts=1"} {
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
