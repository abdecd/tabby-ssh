package tabby

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestPlainProfiles(t *testing.T) {
	path := "testdata/plain.yaml"
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if d.Encrypted() {
		t.Fatal("a separate credentials vault must not lock a plain config")
	}
	profiles, err := d.Profiles(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []Profile{
		{
			ID: "ssh:custom:example", Name: "Example", Group: "group-id", GroupName: "Production",
			Options: Options{
				Host: "group.example.test", User: "group-user", Port: 2200, Auth: "publicKey",
				PrivateKeys: []string{"file://~/.ssh/id_example", "vault://example-reference"},
				X11:         true, HasForwardedPorts: true,
			},
		},
		{
			Name: "From group", Group: "group-id", GroupName: "Production",
			Options: Options{
				Host: "group.example.test", User: "group-user", Port: 2222,
				PrivateKeys: []string{"group-key"}, AgentForward: true,
				SocksProxyHost: "group-proxy.example.test", SocksProxyPort: 1081,
				HTTPProxyHost: "inherited-proxy.example.test", HTTPProxyPort: 3128,
			},
		},
		{
			Name: "No such group", Group: "missing-group-id", GroupName: "missing-group-id",
			Options: Options{
				User: "global-user", Port: 2222, PrivateKeys: []string{}, AgentForward: true,
				HTTPProxyHost: "inherited-proxy.example.test", HTTPProxyPort: 3128,
				ProxyCommand: "fake-proxy-command", JumpHost: "jump-profile-id",
			},
		},
		{
			Name: "More global defaults",
			Options: Options{
				Host: "direct.example.test", User: "global-user", Port: 22, PrivateKeys: []string{"global-key", "global-extra"},
				HTTPProxyHost: "inherited-proxy.example.test", HTTPProxyPort: 3128, AgentForward: true,
			},
		},
	}
	if !reflect.DeepEqual(profiles, want) {
		t.Fatalf("profiles = %#v; want %#v", profiles, want)
	}
	for i, p := range profiles {
		if p.Options.HasUnsupportedRouting() != (i != 0) {
			t.Errorf("unexpected routing support for %s", p.Name)
		}
	}
	profiles[0].Options.PrivateKeys[0] = "changed"
	profiles[0].Options.Port = -1
	profiles, err = d.Profiles([]byte("unused"))
	if err != nil || !reflect.DeepEqual(profiles, want) {
		t.Fatalf("document unexpectedly changed: %#v, %v", profiles, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("config file unexpectedly changed: %v", err)
	}
}

func TestEncryptedProfiles(t *testing.T) {
	d, err := Load("testdata/encrypted-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !d.Encrypted() {
		t.Fatal("not marked encrypted")
	}
	if got, err := d.Profiles([]byte("wrong-synthetic-passphrase")); !errors.Is(err, ErrBadPassphrase) || got != nil {
		t.Fatalf("Profiles with wrong passphrase = %v, %v", got, err)
	}
	pass := []byte("synthetic-passphrase-测试")
	got, err := d.Profiles(pass)
	if err != nil {
		t.Fatal(err)
	}
	want := []Profile{{
		ID: "ssh:custom:fixture", Name: "Encrypted fixture", Group: "internal", GroupName: "Internal",
		Options: Options{Host: "encrypted.example.test", User: "group-user", Port: 3022, PrivateKeys: []string{}, AgentForward: true},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Profiles = %#v, want %#v", got, want)
	}
	if string(pass) != "synthetic-passphrase-测试" {
		t.Fatal("Profiles modified its caller's passphrase")
	}
}

func TestDefaultSSHOptions(t *testing.T) {
	path := writeConfig(t, "profiles: [{type: ssh, options: {host: example.test}}]\n")
	d, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Profiles(nil)
	want := []Profile{{Options: Options{Host: "example.test", Port: 22, User: "root"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Profiles = %#v, %v; want %#v", got, err, want)
	}
}

func TestDefaultPath(t *testing.T) {
	override := filepath.Join(t.TempDir(), "override")
	t.Setenv("TABBY_CONFIG_DIRECTORY", override)
	if got, err := DefaultPath(); err != nil || got != filepath.Join(override, "config.yaml") {
		t.Fatalf("DefaultPath() = %q, %v with override", got, err)
	}
	t.Setenv("TABBY_CONFIG_DIRECTORY", "")
	base := t.TempDir()
	want := ""
	switch runtime.GOOS {
	case "windows":
		t.Setenv("APPDATA", base)
		want = filepath.Join(base, "tabby", "config.yaml")
	case "darwin":
		t.Setenv("HOME", base)
		want = filepath.Join(base, "Library", "Application Support", "tabby", "config.yaml")
	case "linux":
		t.Setenv("HOME", base)
		t.Setenv("XDG_CONFIG_HOME", "")
		want = filepath.Join(base, ".config", "tabby", "config.yaml")
	default:
		t.Skip("OS-specific path is not tested")
	}
	if got, err := DefaultPath(); err != nil || got != want {
		t.Fatalf("DefaultPath() = %q, %v; want %q", got, err, want)
	}
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_CONFIG_HOME", base)
		if got, err := DefaultPath(); err != nil || got != filepath.Join(base, "tabby", "config.yaml") {
			t.Fatalf("DefaultPath() = %q, %v with XDG_CONFIG_HOME", got, err)
		}
	}
}

func TestMalformedConfigsRedactErrors(t *testing.T) {
	cases := map[string]string{
		"yaml syntax":     "password: [CONFIDENTIAL\n",
		"extra document":  "profiles: []\n---\nCONFIDENTIAL",
		"encrypted flag":  "encrypted: CONFIDENTIAL\n",
		"options":         "profiles: [{type: ssh, options: CONFIDENTIAL}]\n",
		"private keys":    "profiles: [{type: ssh, options: {privateKeys: [{CONFIDENTIAL: data}]}}]\n",
		"invalid proxy":   "profiles: [{type: ssh, options: {proxyCommand: [CONFIDENTIAL]}}]\n",
		"malformed port":  "profileDefaults: {ssh: {options: {port: CONFIDENTIAL}}}\n",
		"missing vault":   "encrypted: true\n",
		"invalid version": "encrypted: true\nvault: {version: CONFIDENTIAL}\n",
		"future version":  "encrypted: true\nvault: {version: 2, contents: CONFIDENTIAL}\n",
		"invalid salt":    vaultYAML("CONFIDENTIAL", "0123456789abcdef0123456789abcdef", "AAAAAAAAAAAAAAAAAAAAAA=="),
		"invalid IV":      vaultYAML("0123456789abcdef", "CONFIDENTIAL", "AAAAAAAAAAAAAAAAAAAAAA=="),
		"invalid base64":  vaultYAML("0123456789abcdef", "0123456789abcdef0123456789abcdef", "CONFIDENTIAL|"),
		"bad block size":  vaultYAML("0123456789abcdef", "0123456789abcdef0123456789abcdef", "Zg=="),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Load(writeConfig(t, text))
			if err == nil || errors.Is(err, ErrBadPassphrase) || strings.Contains(err.Error(), "CONFIDENTIAL") {
				t.Fatalf("invalid or unredacted load error: %v", err)
			}
		})
	}
}

func TestUnsupportedRouting(t *testing.T) {
	for _, opt := range []Options{
		{JumpHost: "id"}, {ProxyCommand: "command"}, {SocksProxyHost: "host"}, {SocksProxyPort: 1080},
		{HTTPProxyHost: "host"}, {HTTPProxyPort: 8080},
	} {
		if !opt.HasUnsupportedRouting() {
			t.Errorf("route not recognized: %#v", opt)
		}
	}
}

func vaultYAML(salt, iv, ciphertext string) string {
	return fmt.Sprintf("encrypted: true\nvault:\n  version: 1\n  keySalt: %q\n  iv: %q\n  contents: %q\n", salt, iv, ciphertext)
}

func writeConfig(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
