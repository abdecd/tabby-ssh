package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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
	if code := run([]string{"--config", path, "--no-password", "Build server"}, nil, &out, &diagnostics, func(args []string) (int, error) {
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
