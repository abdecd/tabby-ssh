package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"tssh/internal/tabby"
	"tssh/internal/unlockagent"
)

const unlockTTL = 30 * time.Minute

func main() {
	if handled, code := sshAskpassHelper(); handled {
		os.Exit(code)
	}
	if len(os.Args) == 2 && os.Args[1] == unlockagent.Command {
		if err := unlockagent.Run(unlockTTL); err != nil {
			os.Exit(1)
		}
		return
	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, launchSSH))
}

func run(args []string, stdin *os.File, stdout, stderr io.Writer, launch func([]string) (int, error)) int {
	fs := flag.NewFlagSet("tssh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	list := fs.Bool("list", false, "list saved Tabby SSH profiles")
	show := fs.Bool("show-password", false, "show the selected profile password in the terminal")
	noPassword := fs.Bool("no-password", false, "do not use a saved SSH password")
	path := fs.String("config", "", "use a specific Tabby config.yaml")
	fs.Usage = func() { printUsage(stderr) }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if (*list && (fs.NArg() != 0 || *show || *noPassword)) || (*show && *noPassword) || (!*list && (fs.NArg() != 1 || fs.Arg(0) == "")) {
		fs.Usage()
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "tssh:", err)
		return 1
	}
	file := *path
	if file == "" {
		var err error
		file, err = tabby.DefaultPath()
		if err != nil {
			return fail(err)
		}
	}
	file, err := filepath.Abs(file)
	if err != nil {
		return fail(err)
	}
	// Aliases of the same file should share the same in-memory unlock entry.
	if resolved, err := filepath.EvalSymlinks(file); err == nil {
		file = resolved
	}
	var outputTerminal *os.File
	if *show {
		outputTerminal, err = openOutputTerminal()
		if err != nil {
			return fail(err)
		}
		defer outputTerminal.Close()
	}
	load := tabby.Load
	if !*list && !*noPassword {
		load = tabby.LoadForPassword
	}
	doc, err := load(file)
	if err != nil {
		return fail(err)
	}
	var passphrase []byte
	defer func() { clear(passphrase) }()
	var retained *[]byte
	if !*list && !*noPassword {
		retained = &passphrase
	}
	profiles, err := readProfiles(doc, file, stdin, stderr, retained)
	if err != nil {
		return fail(err)
	}
	named := makeProfileList(profiles)
	if *list {
		for _, p := range named {
			if _, err := fmt.Fprintln(stdout, p.selector); err != nil {
				return fail(err)
			}
		}
		if len(named) == 0 {
			fmt.Fprintln(stderr, "tssh: no saved Tabby SSH profiles")
		}
		return 0
	}
	p, err := findNamedProfile(named, fs.Arg(0))
	if err != nil {
		return fail(err)
	}
	if *show {
		password, err := readSavedPassword(doc, file, p, passphrase, stdin, stderr)
		clear(passphrase)
		if err != nil {
			return fail(err)
		}
		defer clear(password)
		if err := showPassword(outputTerminal, password); err != nil {
			return fail(errors.New("cannot display password on current terminal"))
		}
		return 0
	}
	sshArgs, err := makeSSHArgs(p.profile)
	if err != nil {
		return fail(err)
	}
	if !*noPassword && (p.profile.Options.Auth == "" || p.profile.Options.Auth == "password") {
		password, err := readSavedPassword(doc, file, p, passphrase, stdin, stderr)
		clear(passphrase)
		if err == nil {
			defer clear(password)
			autoArgs := sshArgs
			if p.profile.Options.Auth == "password" {
				autoArgs = append([]string{"-o", "PubkeyAuthentication=no"}, sshArgs...)
			}
			code, autoErr := launchSSHWithPassword(autoArgs, password)
			if autoErr != nil && !errors.Is(autoErr, errSSHAskpassUnsupported) {
				return fail(autoErr)
			}
			if autoErr == nil {
				if code == 255 {
					fmt.Fprintln(stderr, "tssh: automatic login failed; for a new host or manual authentication, retry with --no-password")
				}
				return code
			}
			clear(password)
			fmt.Fprintln(stderr, "tssh: automatic password entry unavailable on this platform; using normal SSH authentication")
		} else if !errors.Is(err, tabby.ErrNoPassword) {
			fmt.Fprintln(stderr, "tssh: saved SSH password unavailable:", err)
		}
	}
	clear(passphrase)
	code, err := launch(sshArgs)
	if err != nil {
		return fail(err)
	}
	return code
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  tssh [--config PATH] --list
  tssh [--config PATH] [--no-password] [--] PROFILE
  tssh [--config PATH] --show-password [--] PROFILE

List or connect to saved Tabby SSH profiles. Connections run in this terminal
using OpenSSH. Encrypted Tabby configs may prompt for the unlock passphrase.`)
}

func readProfiles(doc *tabby.Document, path string, stdin *os.File, stderr io.Writer, passphrase *[]byte) ([]tabby.Profile, error) {
	if !doc.Encrypted() {
		return doc.Profiles(nil)
	}
	return withUnlock(path, stdin, stderr, func(pass []byte) ([]tabby.Profile, error) {
		profiles, err := doc.Profiles(pass)
		if err == nil && passphrase != nil {
			*passphrase = append([]byte(nil), pass...)
		}
		return profiles, err
	})
}

func withUnlock(path string, stdin *os.File, stderr io.Writer, read func([]byte) ([]tabby.Profile, error)) ([]tabby.Profile, error) {
	if cached, err := unlockagent.Lookup(path); err == nil {
		profiles, err := read(cached)
		clear(cached)
		if !errors.Is(err, tabby.ErrBadPassphrase) {
			return profiles, err
		}
		_ = unlockagent.Invalidate(path)
	}

	if stdin == nil || !term.IsTerminal(int(stdin.Fd())) {
		return nil, errors.New("Tabby config is locked and no interactive input terminal is available")
	}
	fd := int(stdin.Fd())
	for {
		fmt.Fprint(stderr, "Tabby unlock passphrase: ")
		passphrase, err := readPassword(fd)
		fmt.Fprintln(stderr)
		if err != nil {
			clear(passphrase)
			if errors.Is(err, io.EOF) {
				return nil, errors.New("Tabby unlock cancelled")
			}
			return nil, fmt.Errorf("cannot read Tabby unlock passphrase: %w", err)
		}
		if len(passphrase) == 0 {
			return nil, errors.New("Tabby unlock cancelled")
		}
		profiles, err := read(passphrase)
		if errors.Is(err, tabby.ErrBadPassphrase) {
			clear(passphrase)
			fmt.Fprintln(stderr, "tssh: incorrect Tabby passphrase (or damaged encrypted data); try again or press Enter to cancel")
			continue
		}
		if err == nil && unlockagent.Store(path, passphrase) != nil {
			fmt.Fprintln(stderr, "tssh: could not start or update the in-memory unlock cache; continuing without it")
		}
		clear(passphrase)
		return profiles, err
	}
}

// displayName preserves normal names, while keeping escape/control codes from
// a synced Tabby configuration out of the terminal's output stream.
func displayName(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r < 32 || 127 <= r && r <= 159 }) >= 0 {
		return fmt.Sprintf("%q", s)
	}
	return s
}
