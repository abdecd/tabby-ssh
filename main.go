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

const cacheTTLEnv = "TSSH_CACHE_TTL"

func main() {
	if handled, code := sshAskpassHelper(); handled {
		os.Exit(code)
	}
	if len(os.Args) == 2 && os.Args[1] == unlockagent.Command {
		if err := unlockagent.Run(); err != nil {
			os.Exit(1)
		}
		return
	}
	if strings.EqualFold(strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), "tscp") {
		os.Exit(runSCP(os.Args[1:], os.Stdin, os.Stderr, launchSCP, launchSCPWithPassword))
	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, launchSSH))
}

func run(args []string, stdin *os.File, stdout, stderr io.Writer, launch func([]string) (int, error)) int {
	fs := flag.NewFlagSet("tssh", flag.ContinueOnError)
	fs.SetOutput(stderr)
	list := fs.Bool("list", false, "list saved Tabby SSH profiles")
	show := fs.Bool("show-password", false, "show the selected profile password in the terminal")
	fs.BoolVar(show, "pw", false, "alias for --show-password")
	validate := fs.Bool("v", false, "validate and cache the Tabby Vault unlock passphrase without connecting")
	forget := fs.Bool("k", false, "clear the cached Tabby Vault passphrase without connecting")
	skipSavedPassword := fs.Bool("skip-saved-password", false, "do not use a saved SSH password")
	path := fs.String("config", "", "use a specific Tabby config.yaml")
	fs.Usage = func() { printUsage(stderr) }
	options, profilesArgs := splitArgs(args)
	if err := fs.Parse(options); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	standalone := *list || *validate || *forget
	if (*list && *validate) || (*forget && (*list || *validate)) || (*show && *skipSavedPassword) ||
		(standalone && (len(profilesArgs) != 0 || *show || *skipSavedPassword)) ||
		(!standalone && (len(profilesArgs) != 1 || profilesArgs[0] == "")) {
		fs.Usage()
		return 2
	}
	fail := func(err error) int {
		_, _ = fmt.Fprintln(stderr, "tssh:", err)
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
	if *forget {
		if err := unlockagent.Invalidate(file); err != nil {
			return fail(fmt.Errorf("cannot clear the in-memory unlock cache: %w", err))
		}
		return 0
	}
	ttl, err := parseCacheTTL(os.Getenv(cacheTTLEnv))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "tssh:", err)
		return 2
	}
	if *validate {
		if err := validateUnlock(file, stdin, stderr, ttl); err != nil {
			return fail(err)
		}
		return 0
	}
	var outputTerminal *os.File
	if *show {
		ttl = 0
		outputTerminal, err = openOutputTerminal()
		if err != nil {
			return fail(err)
		}
		defer func() { _ = outputTerminal.Close() }()
	}
	useSavedPassword := !*list && !*skipSavedPassword && (*show || sshAskpassEnabled())
	load := tabby.Load
	if useSavedPassword {
		load = tabby.LoadForPassword
	}
	doc, err := load(file)
	if err != nil {
		return fail(err)
	}
	var passphrase []byte
	defer func() { clear(passphrase) }()
	var retained *[]byte
	if useSavedPassword {
		retained = &passphrase
	}
	profiles, err := readProfiles(doc, file, stdin, stderr, retained, ttl)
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
			_, _ = fmt.Fprintln(stderr, "tssh: no saved Tabby SSH profiles")
		}
		return 0
	}
	p, err := findNamedProfile(named, profilesArgs[0])
	if err != nil {
		return fail(err)
	}
	if *show {
		password, err := readSavedPassword(doc, file, p, passphrase, stdin, stderr, ttl)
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
	if useSavedPassword && (p.profile.Options.Auth == "" || p.profile.Options.Auth == "password") {
		password, err := readSavedPassword(doc, file, p, passphrase, stdin, stderr, ttl)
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
					_, _ = fmt.Fprintln(stderr, "tssh: automatic login failed. Use --skip-saved-password only to authenticate without the saved Tabby password.")
				}
				return code
			}
			clear(password)
			_, _ = fmt.Fprintln(stderr, "tssh: automatic password entry unavailable; using normal SSH authentication")
		} else if !errors.Is(err, tabby.ErrNoPassword) {
			_, _ = fmt.Fprintln(stderr, "tssh: saved SSH password unavailable:", err)
		}
	}
	clear(passphrase)
	code, err := launch(sshArgs)
	if err != nil {
		return fail(err)
	}
	return code
}

// splitArgs allows options on either side of the only positional argument.
// An explicit -- still makes all subsequent arguments literal profile names.
func splitArgs(args []string) (options, profiles []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return options, append(profiles, args[i+1:]...)
		}
		if len(arg) < 2 || arg[0] != '-' {
			profiles = append(profiles, arg)
			continue
		}
		options = append(options, arg)
		if (arg == "--config" || arg == "-config") && i+1 < len(args) {
			i++
			options = append(options, args[i])
		}
	}
	return options, profiles
}

const commonOptionsHelp = `  --config PATH          Use a different Tabby config
  --skip-saved-password  Ignore the saved password; OpenSSH may prompt

TSSH_CACHE_TTL: Vault cache duration (default 30m; e.g. 45s, 1h30m; 0 disables)`

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, `Usage: tssh [options] [--] PROFILE

  tssh "Build server"    Connect using the saved password when available
  tssh --list            List profiles
  tssh -v                Unlock the Vault or refresh its cache
  tssh -k                Clear the Vault cache

Options:
  --pw, --show-password  Show the saved password instead of connecting
`+commonOptionsHelp+`
File transfers: tscp -h`)
}

func parseCacheTTL(value string) (time.Duration, error) {
	if value == "" {
		return unlockagent.DefaultTTL, nil
	}
	ttl, err := time.ParseDuration(value)
	if err != nil || ttl < 0 {
		return 0, fmt.Errorf("%s must be a non-negative duration (e.g. 5m or 0)", cacheTTLEnv)
	}
	return ttl, nil
}

func readProfiles(doc *tabby.Document, path string, stdin *os.File, stderr io.Writer, passphrase *[]byte, ttl time.Duration) ([]tabby.Profile, error) {
	if !doc.Encrypted() {
		return doc.Profiles(nil)
	}
	return withUnlock(path, stdin, stderr, ttl, false, func(pass []byte) ([]tabby.Profile, error) {
		profiles, err := doc.Profiles(pass)
		if err == nil && passphrase != nil {
			*passphrase = append([]byte(nil), pass...)
		}
		return profiles, err
	})
}

func validateUnlock(path string, stdin *os.File, stderr io.Writer, ttl time.Duration) error {
	doc, err := tabby.LoadForUnlock(path)
	if err != nil {
		return err
	}
	required, err := doc.UnlockRequired()
	if err != nil {
		return err
	}
	if !required {
		_, _ = fmt.Fprintln(stderr, "tssh: no encrypted Tabby Vault; no unlock needed")
		return nil
	}
	_, err = withUnlock(path, stdin, stderr, ttl, true, func(pass []byte) ([]tabby.Profile, error) {
		return nil, doc.ValidatePassphrase(pass)
	})
	return err
}

func withUnlock(path string, stdin *os.File, stderr io.Writer, ttl time.Duration, refresh bool, read func([]byte) ([]tabby.Profile, error)) ([]tabby.Profile, error) {
	if ttl > 0 {
		if cached, err := unlockagent.Lookup(path); err == nil {
			profiles, err := read(cached)
			if err == nil && refresh {
				if storeErr := unlockagent.Store(path, cached, ttl); storeErr != nil {
					err = fmt.Errorf("could not refresh the in-memory unlock cache: %w", storeErr)
				}
			}
			clear(cached)
			if !errors.Is(err, tabby.ErrBadPassphrase) {
				return profiles, err
			}
			_ = unlockagent.Invalidate(path)
		}
	}

	if stdin == nil || !term.IsTerminal(int(stdin.Fd())) {
		return nil, errors.New("cannot unlock Tabby config: no interactive input terminal is available")
	}
	fd := int(stdin.Fd())
	for {
		_, _ = fmt.Fprint(stderr, "Tabby unlock passphrase: ")
		passphrase, err := readPassword(fd)
		_, _ = fmt.Fprintln(stderr)
		if err != nil {
			clear(passphrase)
			if errors.Is(err, io.EOF) {
				return nil, errors.New("unlocking Tabby config was cancelled")
			}
			return nil, fmt.Errorf("cannot read Tabby unlock passphrase: %w", err)
		}
		if len(passphrase) == 0 {
			return nil, errors.New("unlocking Tabby config was cancelled")
		}
		profiles, err := read(passphrase)
		if errors.Is(err, tabby.ErrBadPassphrase) {
			clear(passphrase)
			_, _ = fmt.Fprintln(stderr, "tssh: incorrect Tabby passphrase (or damaged encrypted data); try again or press Enter to cancel")
			continue
		}
		if err == nil && ttl > 0 {
			if storeErr := unlockagent.Store(path, passphrase, ttl); storeErr != nil {
				if refresh {
					err = fmt.Errorf("could not update the in-memory unlock cache: %w", storeErr)
				} else {
					_, _ = fmt.Fprintln(stderr, "tssh: could not update the in-memory unlock cache; continuing without it:", storeErr)
				}
			}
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
