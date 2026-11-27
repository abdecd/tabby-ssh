//go:build linux || darwin

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"tssh/internal/unlockagent"
)

func TestCacheCLI(t *testing.T) {
	tmp := "/tmp"
	if runtime.GOOS == "darwin" {
		tmp = "/private/tmp"
	}
	dir, err := os.MkdirTemp(tmp, "tssh-cache-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TSSH_TEST_UNLOCK_AGENT", "1")
	t.Setenv(cacheTTLEnv, "")
	config := filepath.Join(dir, "config.yaml")
	alias := filepath.Join(dir, "link.yaml")
	other := filepath.Join(dir, "other.yaml")
	contents, err := os.ReadFile("internal/tabby/testdata/encrypted-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(config, alias); err != nil {
		t.Fatal(err)
	}
	cli := func(want int, args ...string) (string, string) {
		t.Helper()
		var out, diagnostics bytes.Buffer
		code := run(args, nil, &out, &diagnostics, func([]string) (int, error) {
			t.Fatal("cache operation attempted to launch SSH")
			return 1, nil
		})
		if code != want {
			t.Fatalf("%q: exit %d, want %d: %s", args, code, want, diagnostics.String())
		}
		return out.String(), diagnostics.String()
	}
	cli(0, "-k", "--config", other) // no file and no agent yet
	if _, err := os.Stat(filepath.Join(dir, "tabby-unlock-v1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("-k started an agent or changed the runtime directory: %v", err)
	}
	pass := []byte("synthetic-passphrase-测试")
	if err := unlockagent.Store(config, pass, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := unlockagent.Store(other, []byte("unrelated"), time.Minute); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = unlockagent.Invalidate(config)
		_ = unlockagent.Invalidate(other)
	})
	t.Setenv(cacheTTLEnv, "0")
	if out, diagnostic := cli(1, "--config", alias, "--list"); out != "" || !strings.Contains(diagnostic, "no interactive input terminal") {
		t.Fatal("cache-disabled list did not bypass the existing cache")
	}
	cli(1, "-v", "--config", alias)
	t.Setenv(cacheTTLEnv, "100ms")
	if out, _ := cli(0, "--config", alias, "--list"); !strings.Contains(out, "Encrypted fixture") {
		t.Fatal("changing TTL retroactively changed the existing cache")
	}
	// The same Vault cache unlocks a saved password for file transfers.
	var scpDiagnostics bytes.Buffer
	called := false
	code := runSCP([]string{"--config", alias, "--profile", "Encrypted fixture", "src", "dst"}, nil, &scpDiagnostics, func([]string) (int, error) {
		t.Fatal("encrypted fixture did not use saved SSH password")
		return 1, nil
	}, func(_ []string, prompt string, password []byte) (int, error) {
		called = true
		if prompt != "group-user@encrypted.example.test's password: " || string(password) != "IGNORE-CONFIG-PASSWORD" {
			t.Fatal("unexpected encrypted fixture credential")
		}
		return 0, nil
	})
	if !called || code != 0 {
		t.Fatalf("tscp exit %d: %s", code, &scpDiagnostics)
	}
	cli(0, "-v", "--config", alias)
	// The old minute-long entry must expire with the newly requested TTL.
	time.Sleep(150 * time.Millisecond)
	cli(1, "--config", config, "--list")
	if err := unlockagent.Store(config, pass, time.Minute); err != nil {
		t.Fatal(err)
	}
	t.Setenv(cacheTTLEnv, "invalid")
	cli(2, "--list", "--config", config)
	cli(0, "-k", "--config", alias)
	if _, err := unlockagent.Lookup(config); !errors.Is(err, unlockagent.ErrMiss) {
		t.Fatalf("-k did not clear the canonical cache entry: %v", err)
	}
	if value, err := unlockagent.Lookup(other); err != nil || string(value) != "unrelated" {
		t.Fatalf("-k affected a different cache entry: %v", err)
	}
}
