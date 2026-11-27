package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"unicode"

	"golang.org/x/term"
)

const (
	sshFingerprintQuestion = "Are you sure you want to continue connecting (yes/no/[fingerprint])? "
	sshYesNoQuestion       = "Are you sure you want to continue connecting (yes/no)? "
)

// Not every OpenSSH confirmation is a new host key (for example, agent use
// or host key updates). Handle only the first-contact prompt, and never treat
// it as a request for a saved password, regardless of the ASKPASS hint.
func sshAskpassHostKeyPrompt(prompt, hint string) bool {
	if hint != "" && hint != "confirm" {
		return false
	}
	first, _, _ := strings.Cut(prompt, "\n")
	return strings.HasPrefix(first, "The authenticity of host '") &&
		strings.HasSuffix(first, "can't be established.") &&
		sshAskpassFingerprint(prompt) != "" &&
		(strings.HasSuffix(prompt, sshFingerprintQuestion) || strings.HasSuffix(prompt, sshYesNoQuestion))
}

// Ask on the actual terminal: stdin and stdout can belong to the SSH/SCP
// protocol or be redirected. If there is no terminal, fail closed.
func sshAskpassConfirmHostKey(prompt string) bool {
	if runtime.GOOS == "windows" {
		in, err := os.Open("CONIN$")
		if err != nil {
			return false
		}
		defer func() { _ = in.Close() }()
		out, err := openOutputTerminal()
		if err != nil {
			return false
		}
		defer func() { _ = out.Close() }()
		if !term.IsTerminal(int(in.Fd())) {
			return false
		}
		return sshAskpassWriteHostKeyAnswer(in, out, prompt)
	}
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	return term.IsTerminal(int(f.Fd())) && sshAskpassWriteHostKeyAnswer(f, f, prompt)
}

func sshAskpassWriteHostKeyAnswer(in io.Reader, out io.Writer, prompt string) bool {
	answer, err := sshAskpassReadHostKeyAnswer(in, out, prompt)
	if err != nil {
		// A blank successful response is affirmative to some OpenSSH
		// confirmation APIs; on errors write nothing and exit nonzero.
		return false
	}
	_, err = fmt.Fprintln(os.Stdout, answer)
	return err == nil
}

func sshAskpassReadHostKeyAnswer(in io.Reader, out io.Writer, prompt string) (string, error) {
	// Host descriptions and known_hosts comments can contain unexpected
	// characters. Preserve the prompt's layout, not terminal escapes.
	display := strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return '\uFFFD'
		}
		return r
	}, prompt)
	if _, err := io.WriteString(out, display); err != nil {
		return "", err
	}
	reader := bufio.NewReaderSize(in, 1024)
	for {
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return "", err
		}
		answer := strings.TrimSpace(string(line))
		switch {
		case strings.EqualFold(answer, "yes"):
			return "yes", nil
		case answer == "" || strings.EqualFold(answer, "no"):
			return "no", nil
		case strings.HasSuffix(prompt, sshFingerprintQuestion) && answer == sshAskpassFingerprint(prompt):
			return answer, nil // OpenSSH independently compares the fingerprint.
		}
		retry := "Please type 'yes' or 'no': "
		if strings.HasSuffix(prompt, sshFingerprintQuestion) {
			retry = "Please type 'yes', 'no' or the displayed fingerprint: "
		}
		if _, err := io.WriteString(out, retry); err != nil {
			return "", err
		}
	}
}

func sshAskpassFingerprint(prompt string) string {
	for _, line := range strings.Split(prompt, "\n") {
		_, tail, ok := strings.Cut(line, " key fingerprint is")
		if !ok {
			continue
		}
		value := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(tail, ":")), ".")
		if strings.HasPrefix(value, "SHA256:") || strings.HasPrefix(value, "MD5:") {
			return value
		}
	}
	return ""
}
