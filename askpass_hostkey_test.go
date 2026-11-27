package main

import (
	"bytes"
	"strings"
	"testing"
)

const testHostKeyFingerprint = "SHA256:W1KStwwk8xzA8y4esEQMi35zaU4n5TEtBfPuDF31YrQ"
const testHostKeyPrompt = "The authenticity of host 'first.example (192.0.2.1)' can't be established.\n" +
	"ED25519 key fingerprint is: " + testHostKeyFingerprint + "\n" +
	"This key is not known by any other names.\n" + sshFingerprintQuestion

func TestSSHAskpassHostKeyPrompt(t *testing.T) {
	for _, tc := range []struct {
		prompt, hint string
		want         bool
	}{
		{testHostKeyPrompt, "", true},
		{testHostKeyPrompt, "confirm", true},
		{testHostKeyPrompt, "none", false},
		{"tester@first.example's password: ", "confirm", false},
		{"Allow use of this key? ", "confirm", false},
		{sshFingerprintQuestion, "confirm", false},
		{strings.Replace(testHostKeyPrompt, "is: ", "is ", 1), "confirm", true},
		{strings.Replace(testHostKeyPrompt, sshFingerprintQuestion, sshYesNoQuestion, 1), "", true},
		{strings.Replace(testHostKeyPrompt, "can't be established.", "has changed!", 1), "", false},
	} {
		if got := sshAskpassHostKeyPrompt(tc.prompt, tc.hint); got != tc.want {
			t.Errorf("prompt=%q hint=%q: got %v", tc.prompt, tc.hint, got)
		}
	}
}

func TestSSHAskpassHostKeyAnswer(t *testing.T) {
	for _, tc := range []struct {
		input, want string
		wantErr     bool
	}{
		{"yes\n", "yes", false},
		{"no\n", "no", false},
		{"\n", "no", false},
		{"", "", true},
		{"yes", "", true},
		{"y\nSHA256:wrong\nno\n", "no", false},
		{testHostKeyFingerprint + "\n", testHostKeyFingerprint, false},
	} {
		var out bytes.Buffer
		prompt := strings.Replace(testHostKeyPrompt, "This key", "\x1b[31mThis key", 1)
		got, err := sshAskpassReadHostKeyAnswer(strings.NewReader(tc.input), &out, prompt)
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("input=%q: got (%q, %v), want %q", tc.input, got, err, tc.want)
		}
		if strings.ContainsRune(out.String(), '\x1b') || !strings.Contains(out.String(), testHostKeyFingerprint) {
			t.Errorf("incorrect terminal output: %q", out.String())
		}
	}
}
