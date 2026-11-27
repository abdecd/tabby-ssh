package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"

	"tssh/internal/tabby"
)

func readSavedPassword(doc *tabby.Document, path string, p *namedProfile, passphrase []byte, stdin *os.File, stderr io.Writer, ttl time.Duration) ([]byte, error) {
	user := resolvedSSHUser(p.profile.Options.User)
	if !validUser(user) || p.profile.Options.Host == "" || p.profile.Options.Port < 1 || p.profile.Options.Port > 65535 {
		return nil, errors.New("SSH profile has no valid host, port or username")
	}
	if doc.PasswordNeedsUnlock(p.index) {
		var password []byte
		_, err := withUnlock(path, stdin, stderr, ttl, false, func(pass []byte) ([]tabby.Profile, error) {
			var err error
			password, err = doc.Password(p.index, user, pass)
			// A valid vault without a password still counts as a successful unlock.
			if errors.Is(err, tabby.ErrNoPassword) {
				err = nil
			}
			return nil, err
		})
		if err == nil && len(password) == 0 {
			err = tabby.ErrNoPassword
		}
		return password, err
	}
	password, err := doc.Password(p.index, user, passphrase)
	if !errors.Is(err, tabby.ErrKeyring) {
		return password, err
	}
	return lookupKeyring(p.profile.Options.Host, user, p.profile.Options.Port)
}

func lookupKeyring(host, user string, port int) ([]byte, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("looking up Tabby passwords in the system keyring is currently supported only on Linux")
	}
	tool, err := exec.LookPath("secret-tool")
	if err != nil {
		return nil, errors.New("install secret-tool to read Tabby's Linux system keyring")
	}
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return nil, errors.New("no D-Bus session available for the Tabby system keyring")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	// Tabby keytar's Linux libsecret entry has these two attributes. Keep
	// credentials away from command arguments; only lookup metadata is passed.
	service := "ssh@" + host + ":" + strconv.Itoa(port)
	cmd := exec.CommandContext(ctx, tool, "lookup", "service", service, "account", user)
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		clear(out)
		if ctx.Err() != nil || diagnostics.Len() != 0 {
			return nil, errors.New("cannot read Tabby passwords: system keyring unavailable or locked")
		}
		return nil, tabby.ErrNoPassword
	}
	// With redirected stdout, secret-tool returns the exact password bytes.
	if len(out) == 0 {
		clear(out)
		return nil, tabby.ErrNoPassword
	}
	return out, nil
}

func openOutputTerminal() (*os.File, error) {
	device := "/dev/tty"
	if runtime.GOOS == "windows" {
		device = "CONOUT$"
	}
	f, err := os.OpenFile(device, os.O_WRONLY, 0)
	if err != nil {
		return nil, errors.New("showing a password requires a controlling terminal")
	}
	if !term.IsTerminal(int(f.Fd())) {
		_ = f.Close()
		return nil, errors.New("showing a password requires a controlling terminal")
	}
	return f, nil
}

func showPassword(w io.Writer, password []byte) error {
	// Do not let a stored password execute terminal escape/control sequences.
	// Quote unusual passwords rather than sending their control bytes.
	if !utf8.Valid(password) || bytes.IndexFunc(password, unicode.IsControl) >= 0 {
		_, err := fmt.Fprintf(w, "%q\n", password)
		return err
	}
	if _, err := w.Write(password); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}
