package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLookupKeyringMetadataOnly(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux Secret Service lookup")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "synthetic-session")
	tool := `#!/bin/sh
[ "$#" -eq 5 ] && [ "$1" = lookup ] && [ "$2" = service ] && [ "$3" = ssh@dev.example.test:2200 ] && [ "$4" = account ] && [ "$5" = tester ] || exit 99
printf 'synthetic-password-with-newline\n'
`
	if err := os.WriteFile(filepath.Join(bin, "secret-tool"), []byte(tool), 0700); err != nil {
		t.Fatal(err)
	}
	pass, err := lookupKeyring("dev.example.test", "tester", 2200)
	if err != nil || string(pass) != "synthetic-password-with-newline\n" {
		t.Fatalf("lookup failed: %v", err)
	}
	clear(pass)
}

func TestShowPasswordEscapesControlBytes(t *testing.T) {
	var output bytes.Buffer
	if err := showPassword(&output, []byte("fixture\x1b]2;unsafe\x07")); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(output.String(), "\x1b\x07") || !strings.Contains(output.String(), `\x1b`) {
		t.Fatal("display emitted terminal control bytes or did not represent them")
	}
}
