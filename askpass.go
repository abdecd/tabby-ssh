package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

var errSSHAskpassUnsupported = errors.New("automatic SSH password entry is unavailable with this client or configuration")

const (
	// OpenSSH reads a single line into a 1024-byte buffer. Leave space
	// for the line terminator and C string terminator.
	sshAskpassMaxPassword = 1022
	sshAskpassIOTimeout   = 3 * time.Second
	sshAskpassLifetime    = 2 * time.Minute
	sshAskpassWindowsEnv  = "TSSH_WINDOWS_ASKPASS"
	sshAskpassSCPEnv      = "TSSH_ASKPASS_SCP"
)

func sshAskpassEnabled() bool {
	return runtime.GOOS != "windows" || os.Getenv(sshAskpassWindowsEnv) == "1"
}

func sshAskpassValidPassword(password []byte) bool {
	return len(password) > 0 && len(password) <= sshAskpassMaxPassword && !bytes.ContainsAny(password, "\x00\r\n")
}

func sshAskpassOptions(args []string) []string {
	// OpenSSH uses the first obtained value for these options. Host key
	// verification is enforced on this same connection before SSH userauth;
	// don't reuse a master connection or allow DNS to implicitly trust a key.
	// Running a nested SSH/ProxyCommand also makes askpass attribution unsafe.
	return append([]string{
		"-o", "StrictHostKeyChecking=ask",
		"-o", "NoHostAuthenticationForLocalhost=no",
		"-o", "VerifyHostKeyDNS=no",
		"-o", "ControlMaster=no",
		"-o", "ControlPath=none",
		"-o", "ProxyCommand=none",
		"-o", "ProxyJump=none",
		"-o", "CanonicalizeHostname=no",
		// Older askpass-capable clients only provide -f on their command
		// line, which makeSSHArgs does not use.
		"-o", "IgnoreUnknown=ForkAfterAuthentication",
		"-o", "ForkAfterAuthentication=no",
		"-o", "BatchMode=no",
		"-o", "PasswordAuthentication=yes",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "PreferredAuthentications=publickey,password",
		"-o", "NumberOfPasswordPrompts=1",
	}, args...)
}

func sshAskpassExpectedPrompt(args []string) (string, error) {
	bad := errors.New("saved SSH password requires an explicit OpenSSH hostname and username")
	sep := slices.Index(args, "--")
	if sep < 0 || sep+1 >= len(args) {
		return "", bad
	}
	host := args[sep+1]
	userFlag := slices.Index(args[:sep], "-l")
	hostOption := slices.Index(args[:sep], "HostName="+escapeSSHTokens(host))
	if !validHost(host) || userFlag < 0 || userFlag+1 >= sep || !validUser(args[userFlag+1]) ||
		hostOption < 1 || args[hostOption-1] != "-o" {
		return "", bad
	}
	// OpenSSH lowercases ASCII hostname labels but preserves the spelling of
	// numeric addresses (including case-sensitive IPv6 zone identifiers).
	if _, err := netip.ParseAddr(host); err != nil {
		host = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return r
		}, host)
	}
	return args[userFlag+1] + "@" + host + "'s password: ", nil
}

func sshAskpassEnv(parent []string, helper, endpointVar, endpoint string) []string {
	env := make([]string, 0, len(parent)+3)
	for _, entry := range parent {
		name, _, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		switch name {
		case "TSSH_ASKPASS_SOCKET", "TSSH_ASKPASS_PIPE", sshAskpassSCPEnv, "SSH_ASKPASS", "SSH_ASKPASS_REQUIRE", "SSH_ASKPASS_PROMPT":
			continue
		}
		env = append(env, entry)
	}
	return append(env, endpointVar+"="+endpoint, "SSH_ASKPASS="+helper, "SSH_ASKPASS_REQUIRE=force")
}

// Select both executables ourselves. Besides avoiding a second PATH lookup,
// -S makes the executable of the intermediate SSH process predictable for
// the server-side askpass check.
func scpAskpassCommand(args []string) (path, sshPath string, commandArgs []string, err error) {
	find := func(name string) (string, error) {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		p, err := exec.LookPath(name)
		if err != nil {
			return "", err
		}
		p, err = filepath.Abs(p)
		if err != nil {
			return "", err
		}
		return filepath.EvalSymlinks(p)
	}
	path, err = find("scp")
	if err != nil {
		return "", "", nil, fmt.Errorf("cannot locate OpenSSH scp: %w", err)
	}
	sshPath, err = find("ssh")
	if err != nil {
		return "", "", nil, fmt.Errorf("cannot locate OpenSSH ssh for scp: %w", err)
	}
	return path, sshPath, append([]string{"-S", sshPath}, sshAskpassOptions(args)...), nil
}
