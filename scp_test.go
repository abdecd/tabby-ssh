package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"tssh/internal/tabby"
)

func TestSCPArguments(t *testing.T) {
	p := tabby.Profile{Name: "x", Options: tabby.Options{Host: "2001:db8::1", User: "alice", Port: 2222}}
	ssh, err := makeSSHArgs(p)
	if err != nil {
		t.Fatal(err)
	}
	local, err := filepath.Abs("-a:b")
	if err != nil {
		t.Fatal(err)
	}
	got, err := makeSCPArgs(ssh, "-a:b", "-remote", false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-o", "HostName=2001:db8::1", "-P", "2222", "-o", "User=alice", "-r", "--", local, "[2001:db8::1]:./-remote"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
	got, err = makeSCPArgs(ssh, "/tmp/foo", "-a:b", true, false)
	if err != nil {
		t.Fatal(err)
	}
	if got[len(got)-2] != "[2001:db8::1]:/tmp/foo" || got[len(got)-1] != local {
		t.Fatal(got)
	}
	for _, path := range []string{"file;touch /tmp/pwn", "$(cmd)", "a:b", "space path", "file\nname"} {
		if _, err = makeSCPArgs(ssh, "local", path, false, false); err == nil {
			t.Errorf("accepted remote path %q", path)
		}
	}
}

func TestSCPRun(t *testing.T) {
	t.Setenv(cacheTTLEnv, "")
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, []byte(exampleConfig), 0600); err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	called := false
	launch := func(args []string) (int, error) {
		called = true
		if got := args[len(args)-1]; got != "build.example.test:dst" {
			t.Fatal(args)
		}
		return 23, nil
	}
	code := runSCP([]string{"src", "--profile", "Build server", "--config", file, "dst", "--skip-saved-password"}, nil, &diagnostics, launch, noSCPPassword(t))
	if code != 23 || !called {
		t.Fatalf("code=%d called=%v diagnostic=%s", code, called, diagnostics.String())
	}
	for _, args := range [][]string{{"--profile", "x"}, {"a", "b"}, {"--profile", "x", "a", "b", "c"}} {
		called = false
		if got := runSCP(args, nil, &diagnostics, launch, noSCPPassword(t)); got != 2 || called {
			t.Fatalf("args %v code %d", args, got)
		}
	}
}

func noSCPPassword(t *testing.T) func([]string, string, []byte) (int, error) {
	t.Helper()
	return func([]string, string, []byte) (int, error) {
		t.Fatal("unexpected automatic password launch")
		return 0, nil
	}
}

func TestSCPRunSavedPassword(t *testing.T) {
	t.Setenv(sshAskpassWindowsEnv, "1")
	t.Setenv(cacheTTLEnv, "0")
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, []byte(`
profiles:
  - type: ssh
    name: Build server
    options: {host: LOCALHOST, port: 2222, user: builder, auth: password, password: 'fixture only'}
`), 0600); err != nil {
		t.Fatal(err)
	}
	baseArgs := []string{"--profile", "Build server", "--config", file, "src", "dst"}
	for _, tc := range []struct {
		name       string
		args       []string
		windowsOff bool
		autoCode   int
		autoErr    error
		wantManual bool
		wantCode   int
		wantMsg    string
	}{
		{name: "automatic"},
		{name: "failed transfer is not retried", autoCode: 1, wantCode: 1, wantMsg: "--skip-saved-password"},
		{name: "unsupported client", autoErr: errSSHAskpassUnsupported, wantManual: true, wantCode: 23, wantMsg: "automatic password entry unavailable"},
		{name: "opt out", args: []string{"--skip-saved-password"}, wantManual: true, wantCode: 23},
		{name: "Windows without experimental switch", windowsOff: true, wantManual: true, wantCode: 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.windowsOff {
				if runtime.GOOS != "windows" {
					t.Skip("Windows-only opt-in")
				}
				t.Setenv(sshAskpassWindowsEnv, "")
			}
			var diagnostics bytes.Buffer
			var retained []byte
			manual := false
			launch := func(args []string) (int, error) {
				manual = true
				if strings.Contains(strings.Join(args, " "), "PubkeyAuthentication=no") {
					t.Fatalf("manual authentication altered: %v", args)
				}
				return 23, nil
			}
			auto := func(args []string, prompt string, password []byte) (int, error) {
				retained = password
				if string(password) != "fixture only" || prompt != "builder@localhost's password: " {
					t.Fatal("wrong password or prompt")
				}
				if !reflect.DeepEqual(args[:2], []string{"-o", "PubkeyAuthentication=no"}) || strings.Contains(strings.Join(args, " "), "fixture only") {
					t.Fatal("wrong automatic authentication arguments")
				}
				return tc.autoCode, tc.autoErr
			}
			args := append(append([]string(nil), baseArgs...), tc.args...)
			code := runSCP(args, nil, &diagnostics, launch, auto)
			if code != tc.wantCode || manual != tc.wantManual || (retained != nil) != (!tc.windowsOff && len(tc.args) == 0) || !strings.Contains(diagnostics.String(), tc.wantMsg) {
				t.Fatalf("exit=%d manual=%v diagnostics=%s", code, manual, diagnostics.String())
			}
			if !bytes.Equal(retained, make([]byte, len(retained))) {
				t.Fatal("password bytes not cleared")
			}
		})
	}
}
