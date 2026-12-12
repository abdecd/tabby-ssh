package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"tssh/internal/tabby"
)

const exampleConfig = `
profiles:
  - type: ssh
    name: Build server
    options: {host: build.example.test, port: 2222, user: builder}
  - type: serial
    name: serial-test
  - type: ssh
    name: dev
    group: offsite
    options: {host: dev.example.test}
  - type: ssh
    name: dev
    group: local
    options: {host: dev.local.test}
groups:
  - id: local
    name: Local
  - id: offsite
    name: Offsite
`

func TestListAndConnect(t *testing.T) {
	t.Setenv(cacheTTLEnv, "")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(exampleConfig), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	launch := func([]string) (int, error) {
		t.Fatal("list or invalid selection called ssh")
		return 0, nil
	}
	if code := run([]string{"--config", path, "--list"}, nil, &out, &diagnostics, launch); code != 0 {
		t.Fatalf("list exit %d: %s", code, diagnostics.String())
	}
	if got, want := out.String(), "Build server\nLocal/dev\nOffsite/dev\n"; got != want {
		t.Fatalf("list = %q, want %q", got, want)
	}
	if code := run([]string{"--config", path, "dev"}, nil, &out, &diagnostics, launch); code != 1 || !strings.Contains(diagnostics.String(), "ambiguous") {
		t.Fatalf("ambiguous selector exit %d: %s", code, diagnostics.String())
	}
	called := false
	if code := run([]string{"Build server", "--skip-saved-password", "--config", path}, nil, &out, &diagnostics, func(args []string) (int, error) {
		called = true
		want := []string{"-o", "HostName=build.example.test", "-p", "2222", "-l", "builder", "--", "build.example.test"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("ssh args = %#v, want %#v", args, want)
		}
		return 17, nil
	}); !called || code != 17 {
		t.Fatalf("connect called = %v, exit code = %d", called, code)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != exampleConfig {
		t.Fatalf("config changed or unavailable: %v", err)
	}
}

func TestProfileSelectorCollisions(t *testing.T) {
	profiles := []tabby.Profile{
		{ID: "a", Name: "dev", GroupName: "Team"},
		{ID: "b", Name: "dev"},
		{ID: "c", Name: "Team/dev"},
		{ID: "d", Name: "dev [1]"},
		{ID: "e", Name: "dev"},
	}
	seen := map[string]bool{}
	named := makeProfileList(profiles)
	for _, p := range named {
		if seen[p.selector] {
			t.Fatalf("duplicate selector %q", p.selector)
		}
		seen[p.selector] = true
		picked, err := findProfile(named, p.selector)
		if err != nil || picked.ID != p.profile.ID {
			t.Fatalf("selector %q: picked %+v, err = %v", p.selector, picked, err)
		}
	}
}

func TestControlCharactersInProfileSelectors(t *testing.T) {
	name := "remote\x1b[31m"
	list := makeProfileList([]tabby.Profile{{Name: name}})
	if strings.Contains(list[0].selector, "\x1b") {
		t.Fatal("terminal escape leaked into the selector")
	}
	if p, err := findProfile(list, list[0].selector); err != nil || p.Name != name {
		t.Fatalf("listed selector is not usable: %+v, %v", p, err)
	}
}

func TestSSHOptions(t *testing.T) {
	t.Setenv("TSSH_TEST_USER", "tester@EXAMPLE")
	keyFile := filepath.Join(t.TempDir(), "a key-%r.pem")
	p := tabby.Profile{Name: "ipv6", Options: tabby.Options{
		Host: "[2001:db8::10]", User: "$TSSH_TEST_USER", Port: 22, PrivateKeys: []string{"file://" + keyFile, "~/.ssh/extra"},
	}}
	args, err := makeSSHArgs(p)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-o", "HostName=2001:db8::10", "-p", "22", "-l", "tester@EXAMPLE", "-i", filepath.Join(filepath.Dir(keyFile), "a key-tester@EXAMPLE.pem"), "-i", "~/.ssh/extra", "--", "2001:db8::10"}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("ssh args = %#v, want %#v", args, want)
	}
}

func TestIdentityLiteralPercent(t *testing.T) {
	key := filepath.Join(t.TempDir(), "literal% key")
	p := tabby.Profile{Name: "test", Options: tabby.Options{Host: "host", User: "test", Port: 22, PrivateKeys: []string{key}}}
	args, err := makeSSHArgs(p)
	if err != nil {
		t.Fatal(err)
	}
	want := `IdentityFile="` + strings.ReplaceAll(strings.ReplaceAll(key, `\`, `\\`), "%", "%%") + `"`
	if args[6] != "-o" || args[7] != want {
		t.Errorf("SSH identity option = %#v, want %q", args[6:8], want)
	}
}

func TestRejectUnsafeOrUnsupportedProfiles(t *testing.T) {
	base := tabby.Options{Host: "dev.example.test", User: "root", Port: 22}
	for _, tc := range []struct {
		name string
		edit func(*tabby.Options)
	}{
		{"jump", func(o *tabby.Options) { o.JumpHost = "some-profile-id" }},
		{"proxy", func(o *tabby.Options) { o.ProxyCommand = "a command" }},
		{"vault key", func(o *tabby.Options) { o.PrivateKeys = []string{"vault://not-a-file"} }},
		{"host option", func(o *tabby.Options) { o.Host = "-F" }},
		{"host URI", func(o *tabby.Options) { o.Host = "ssh://someone@host" }},
		{"bad zone", func(o *tabby.Options) { o.Host = "fe80::1%test;bad" }},
		{"bad user", func(o *tabby.Options) { o.User = "user;bad" }},
		{"bad port", func(o *tabby.Options) { o.Port = 65536 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := base
			tc.edit(&o)
			if _, err := makeSSHArgs(tabby.Profile{Name: "test", Options: o}); err == nil {
				t.Fatal("expected rejected profile")
			}
		})
	}
}

func TestSplitArgs(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		args, options, positions []string
	}{
		{"flag after profile", []string{"Build server", "--pw"}, []string{"--pw"}, []string{"Build server"}},
		{"alias before profile", []string{"--show-password", "Build server"}, []string{"--show-password"}, []string{"Build server"}},
		{"config after profile", []string{"Build server", "--config", "file name", "--pw"}, []string{"--config", "file name", "--pw"}, []string{"Build server"}},
		{"config value is not an option", []string{"-config", "--pw", "Build server"}, []string{"-config", "--pw"}, []string{"Build server"}},
		{"inline assignment", []string{"Build server", "--config=file name", "--pw=true"}, []string{"--config=file name", "--pw=true"}, []string{"Build server"}},
		{"literal profile name", []string{"--pw", "--", "-v"}, []string{"--pw"}, []string{"-v"}},
		{"separator after profile", []string{"dev", "--", "--pw"}, nil, []string{"dev", "--pw"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options, positions := splitArgs(tc.args)
			if !reflect.DeepEqual(options, tc.options) || !reflect.DeepEqual(positions, tc.positions) {
				t.Fatalf("got %q, %q; want %q, %q", options, positions, tc.options, tc.positions)
			}
		})
	}
}

func TestValidateUnlockCLI(t *testing.T) {
	t.Setenv(cacheTTLEnv, "")
	launch := func([]string) (int, error) {
		t.Fatal("-v called ssh")
		return 0, nil
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(exampleConfig), 0600); err != nil {
		t.Fatal(err)
	}
	encryptedPath := filepath.Join(t.TempDir(), "config.yaml")
	contents, err := os.ReadFile(filepath.Join("internal", "tabby", "testdata", "encrypted-v1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(encryptedPath, contents, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"-v", "--config", path}, 0, "no encrypted Tabby Vault"},
		{[]string{"-v", "--config", encryptedPath}, 1, "no interactive input terminal"},
		{[]string{"-v", "--list"}, 2, "Usage:"},
		{[]string{"-k", "-v"}, 2, "Usage:"},
		{[]string{"-k", "--list"}, 2, "Usage:"},
		{[]string{"-k", "--pw"}, 2, "Usage:"},
		{[]string{"dev", "-k"}, 2, "Usage:"},
		{[]string{"dev", "-v"}, 2, "Usage:"},
		{[]string{"-v", "--pw"}, 2, "Usage:"},
		{[]string{"-v", "--skip-saved-password"}, 2, "Usage:"},
		{[]string{"dev", "--pw", "--skip-saved-password"}, 2, "Usage:"},
		{[]string{"dev", "--config"}, 2, "needs an argument"},
	} {
		var out, errOut bytes.Buffer
		code := run(tc.args, nil, &out, &errOut, launch)
		if code != tc.code || out.Len() != 0 || !strings.Contains(errOut.String(), tc.msg) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", tc.args, code, out.String(), errOut.String())
		}
	}
}

func TestParseCacheTTL(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 30 * time.Minute, "5m": 5 * time.Minute, "90s": 90 * time.Second, "0": 0} {
		if got, err := parseCacheTTL(value); got != want || err != nil {
			t.Errorf("parseCacheTTL(%q) = %v, %v; want %v", value, got, err, want)
		}
	}
	for _, value := range []string{"-5m", "5", "typo", "999999999999999999h"} {
		if _, err := parseCacheTTL(value); err == nil {
			t.Errorf("parseCacheTTL(%q) accepted an invalid duration", value)
		}
	}
}
