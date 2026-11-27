package main

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"tssh/internal/tabby"
)

func makeSSHArgs(p tabby.Profile) ([]string, error) {
	opt := p.Options
	bad := func(message string) ([]string, error) {
		return nil, fmt.Errorf("profile %q: %s", p.Name, message)
	}
	if opt.HasUnsupportedRouting() {
		return bad("Tabby jump hosts and proxies are not supported; refusing to connect directly")
	}
	host := strings.TrimSpace(opt.Host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if !validHost(host) {
		return bad("invalid or missing SSH host")
	}
	if opt.Port < 1 || opt.Port > 65535 {
		return bad("invalid SSH port (expected 1–65535)")
	}
	user := resolvedSSHUser(opt.User)
	if !validUser(user) {
		return bad("invalid or missing SSH username")
	}

	// Keep OpenSSH's ordinary policy/settings (e.g. known_hosts, ssh-agent),
	// but make the destination, user and port explicit rather than an alias.
	args := []string{"-o", "HostName=" + escapeSSHTokens(host), "-p", strconv.Itoa(opt.Port), "-l", user}
	for _, key := range opt.PrivateKeys {
		path, err := identityPath(key, host, user)
		if err != nil {
			return bad(err.Error())
		}
		if strings.ContainsRune(path, '%') {
			// OpenSSH stats -i paths before expanding tokens. Feed literal
			// percent signs through IdentityFile's token expansion instead.
			quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(escapeSSHTokens(path))
			args = append(args, "-o", `IdentityFile="`+quoted+`"`)
		} else {
			args = append(args, "-i", path)
		}
	}
	return append(args, "--", host), nil
}

func validHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		// A zone is a local interface name; don't let arbitrary zone characters
		// reach OpenSSH token expansion or a user-configured helper command.
		return strings.IndexFunc(addr.Zone(), func(r rune) bool { return !nameChar(r, "_.-") }) < 0
	}
	return host != "" && !strings.HasPrefix(host, "-") &&
		strings.IndexFunc(host, func(r rune) bool { return !nameChar(r, "_.-") }) < 0
}

func resolvedSSHUser(user string) string {
	if strings.HasPrefix(user, "$") {
		if expanded, ok := os.LookupEnv(user[1:]); ok {
			return expanded
		}
	}
	return user
}

func validUser(user string) bool {
	return user != "" && !strings.HasPrefix(user, "-") &&
		strings.IndexFunc(user, func(r rune) bool { return !nameChar(r, "_.-@") }) < 0
}

func nameChar(r rune, punctuation string) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(punctuation, r)
}

func identityPath(key, host, user string) (string, error) {
	path := strings.TrimPrefix(key, "file://") // Tabby stores the path literally, not URL-encoded.
	if key == path && strings.Contains(path, "://") {
		return "", fmt.Errorf("only local SSH key files are supported (not keys in Tabby Vault or other providers)")
	}
	path = strings.Replace(path, "%h", host, 1)
	path = strings.Replace(path, "%r", user, 1)
	if path == "" || strings.Contains(path, "${") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("invalid local SSH key path")
	}
	if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	if !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
		var err error
		path, err = filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("cannot resolve relative SSH key path")
		}
	}
	return path, nil
}

func escapeSSHTokens(s string) string {
	return strings.ReplaceAll(s, "%", "%%")
}
