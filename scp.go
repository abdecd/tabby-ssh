package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"tssh/internal/tabby"
)

// runSCP accepts exactly one local and one remote path; paths are never parsed
// as user-supplied scp remote specifications.
func runSCP(args []string, stdin *os.File, stderr io.Writer, launch func([]string) (int, error), launchWithPassword func([]string, string, []byte) (int, error)) int {
	fs := flag.NewFlagSet("tscp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "", "Tabby SSH profile")
	config := fs.String("config", "", "Tabby config.yaml")
	download := fs.Bool("download", false, "copy from remote to local")
	recursive := fs.Bool("r", false, "copy directories recursively")
	skipSavedPassword := fs.Bool("skip-saved-password", false, "do not use a saved SSH password")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, `Usage: tscp --profile NAME [options] [--] SOURCE DESTINATION

  tscp --profile "Build server" file.txt /tmp/file.txt
  tscp --profile "Build server" --download /tmp/file.txt file.txt

Uploads by default. Uses the saved password when available.

Options:
  --download             Copy from remote to local
  -r                     Copy directories recursively
`+commonOptionsHelp)
	}
	// Permit options around operands, while keeping -- a literal separator.
	var opts, paths []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			paths = append(paths, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			opts = append(opts, a)
			if (a == "--profile" || a == "-profile" || a == "--config" || a == "-config") && i+1 < len(args) {
				i++
				opts = append(opts, args[i])
			}
		} else {
			paths = append(paths, a)
		}
	}
	if err := fs.Parse(opts); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *profile == "" || len(paths) != 2 || paths[0] == "" || paths[1] == "" {
		fs.Usage()
		return 2
	}
	fail := func(err error) int { _, _ = fmt.Fprintln(stderr, "tscp:", err); return 1 }
	file := *config
	var err error
	if file == "" {
		file, err = tabby.DefaultPath()
		if err != nil {
			return fail(err)
		}
	}
	file, err = filepath.Abs(file)
	if err != nil {
		return fail(err)
	}
	if resolved, e := filepath.EvalSymlinks(file); e == nil {
		file = resolved
	}
	ttl, err := parseCacheTTL(os.Getenv(cacheTTLEnv))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "tscp:", err)
		return 2
	}
	useSavedPassword := !*skipSavedPassword && sshAskpassEnabled()
	load := tabby.Load
	var passphrase []byte
	defer func() { clear(passphrase) }()
	var retained *[]byte
	if useSavedPassword {
		load = tabby.LoadForPassword
		retained = &passphrase
	}
	doc, err := load(file)
	if err != nil {
		return fail(err)
	}
	profiles, err := readProfiles(doc, file, stdin, stderr, retained, ttl)
	if err != nil {
		return fail(err)
	}
	p, err := findNamedProfile(makeProfileList(profiles), *profile)
	if err != nil {
		return fail(err)
	}
	sshArgs, err := makeSSHArgs(p.profile)
	if err != nil {
		return fail(err)
	}
	scpArgs, err := makeSCPArgs(sshArgs, paths[0], paths[1], *download, *recursive)
	if err != nil {
		return fail(err)
	}
	if useSavedPassword && (p.profile.Options.Auth == "" || p.profile.Options.Auth == "password") {
		password, err := readSavedPassword(doc, file, p, passphrase, stdin, stderr, ttl)
		clear(passphrase)
		if err == nil {
			prompt, promptErr := sshAskpassExpectedPrompt(sshArgs)
			if promptErr != nil {
				clear(password)
				return fail(promptErr)
			}
			autoArgs := scpArgs
			if p.profile.Options.Auth == "password" {
				autoArgs = append([]string{"-o", "PubkeyAuthentication=no"}, scpArgs...)
			}
			code, autoErr := launchWithPassword(autoArgs, prompt, password)
			clear(password)
			if autoErr == nil {
				if code != 0 {
					_, _ = fmt.Fprintln(stderr, "tscp: transfer failed. Use --skip-saved-password only to authenticate without the saved Tabby password.")
				}
				return code
			}
			if !errors.Is(autoErr, errSSHAskpassUnsupported) {
				return fail(autoErr)
			}
			_, _ = fmt.Fprintln(stderr, "tscp: automatic password entry unavailable; using normal SSH authentication")
		} else if !errors.Is(err, tabby.ErrNoPassword) {
			_, _ = fmt.Fprintln(stderr, "tscp: saved SSH password unavailable:", err)
		}
	}
	clear(passphrase)
	code, err := launch(scpArgs)
	if err != nil {
		return fail(err)
	}
	return code
}

// makeSCPArgs takes the validated connection arguments from makeSSHArgs.
func makeSCPArgs(ssh []string, source, dest string, download, recursive bool) ([]string, error) {
	// Translate the already validated ssh options to scp equivalents.
	args := make([]string, 0, len(ssh)+4)
	for i := 0; i < len(ssh)-2; i += 2 {
		switch ssh[i] {
		case "-p":
			args = append(args, "-P", ssh[i+1])
		case "-l":
			args = append(args, "-o", "User="+ssh[i+1])
		default:
			args = append(args, ssh[i], ssh[i+1])
		}
	}
	if recursive {
		args = append(args, "-r")
	}
	host := ssh[len(ssh)-1]
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	local, remote := source, dest
	if download {
		local, remote = dest, source
	}
	// Restrict remote paths to a shell-safe subset even when an older scp uses
	// the legacy protocol. No remote globbing or shell metacharacters are allowed.
	if remote == "" || strings.IndexFunc(remote, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("/._-", r)
	}) >= 0 {
		return nil, errors.New("remote path contains unsupported or unsafe characters")
	}
	local, err := filepath.Abs(local)
	if err != nil {
		return nil, fmt.Errorf("cannot resolve local path: %w", err)
	}
	if strings.HasPrefix(remote, "-") {
		remote = "./" + remote
	}
	remote = host + ":" + remote
	if download {
		args = append(args, "--", remote, local)
	} else {
		args = append(args, "--", local, remote)
	}
	return args, nil
}

func launchSCP(args []string) (int, error) {
	name := "scp"
	if runtime.GOOS == "windows" {
		name = "scp.exe"
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return 1, fmt.Errorf("OpenSSH executable %s not found in PATH", name)
	}
	cmd := exec.Command(path, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), nil
		}
		return 1, fmt.Errorf("cannot launch OpenSSH scp: %w", err)
	}
	return 0, nil
}
