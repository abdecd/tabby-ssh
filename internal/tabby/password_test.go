package tabby

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

const passwordFixtureProfiles = `{"profiles":[{"type":"local"},{"type":"ssh","name":"dev","options":{"host":"dev.example.test","port":2222,"user":"alice"}},{"type":"ssh","name":"inline","options":{"host":"example.test","password":"synthetic-inline"}}]}`
const passwordFixtureSecrets = `[
 {"type":"ssh:password","key":{"user":"alice","host":"","port":2222},"value":"synthetic-default"},
 {"type":"ssh:key-passphrase","key":{"user":"alice","host":"dev.example.test","port":2222},"value":"wrong-type"},
 {"type":"ssh:password","key":{"user":"bob","host":"dev.example.test","port":2222},"value":"wrong-user"},
 {"type":"ssh:password","key":{"user":"alice","host":"dev.example.test","port":22},"value":"wrong-port"},
 {"type":"ssh:password","key":{"user":"alice","host":"dev.example.test","port":2222},"value":"synthetic-exact"}
]`

func TestPasswordsFromVault(t *testing.T) {
	passphrase := []byte("test-fixture-unlock-only")
	vault := makePasswordFixture(t, passphrase, `{"config":`+passwordFixtureProfiles+`,"secrets":`+passwordFixtureSecrets+`}`)
	for _, tc := range []struct{ name, config string }{
		{"full", vault},
		{"credentials only", `profiles: [{type: ssh, name: dev, options: {host: dev.example.test, port: 2222, user: alice}}, {type: ssh, name: inline, options: {host: example.test, password: synthetic-inline}}]` + "\n" + strings.TrimPrefix(vault, "encrypted: true\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := LoadForPassword(writeConfig(t, tc.config))
			if err != nil {
				t.Fatal(err)
			}
			if !doc.Encrypted() && (!doc.PasswordNeedsUnlock(0) || doc.PasswordNeedsUnlock(1)) {
				t.Fatal("unexpected password unlock policy")
			}
			if _, err := doc.Password(0, "alice", []byte("wrong")); !errors.Is(err, ErrBadPassphrase) {
				t.Fatalf("wrong passphrase: %v", err)
			}
			if got, err := doc.Password(0, "alice", passphrase); err != nil || string(got) != "synthetic-exact" {
				t.Fatalf("vault lookup failed: %v", err)
			}
			if got, err := doc.Password(1, "root", passphrase); err != nil || string(got) != "synthetic-inline" {
				t.Fatalf("inline lookup failed: %v", err)
			}
			if _, err := doc.Password(0, "unknown", passphrase); !errors.Is(err, ErrNoPassword) {
				t.Fatalf("unexpected result for unknown user: %v", err)
			}
		})
	}
	if got, err := vaultPassword([]byte(passwordFixtureSecrets), "other.example.test", "alice", 2222); err != nil || string(got) != "synthetic-default" {
		t.Fatalf("vault default lookup failed: %v", err)
	}
}

func TestValidatePassphrase(t *testing.T) {
	passphrase := []byte("test-fixture-unlock-only")
	full := makePasswordFixture(t, passphrase, `{"config":`+passwordFixtureProfiles+`,"secrets":`+passwordFixtureSecrets+`}`)
	separate := strings.TrimPrefix(makePasswordFixture(t, passphrase, `{"secrets":`+passwordFixtureSecrets+`}`), "encrypted: true\n")
	for _, contents := range []string{full, "profiles: []\n" + separate} {
		doc, err := LoadForUnlock(writeConfig(t, contents))
		if err != nil {
			t.Fatal(err)
		}
		if needed, err := doc.UnlockRequired(); !needed || err != nil {
			t.Fatalf("UnlockRequired: %t, %v", needed, err)
		}
		if err := doc.ValidatePassphrase([]byte("wrong")); !errors.Is(err, ErrBadPassphrase) {
			t.Fatalf("wrong passphrase: %v", err)
		}
		if err := doc.ValidatePassphrase(passphrase); err != nil {
			t.Fatal(err)
		}
		if len(doc.inline) > 0 {
			t.Fatal("validation-only load retained inline SSH passwords")
		}
	}
	doc, err := LoadForUnlock(writeConfig(t, "profiles: []\nvault: {version: 2}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := doc.UnlockRequired(); err == nil {
		t.Fatal("malformed credentials vault was silently skipped")
	}
}

func TestInlinePasswordsAreSeparateFromProfiles(t *testing.T) {
	file := writeConfig(t, `
profileDefaults:
  ssh:
    options: {password: test-only}
profiles:
  - type: ssh
    name: inherited
  - type: ssh
    name: disabled
    options: {password: null}
`)
	doc, err := LoadForPassword(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := doc.Password(0, "root", nil); err != nil || string(got) != "test-only" {
		t.Fatalf("inline lookup failed: %v", err)
	}
	if _, err := doc.Password(1, "root", nil); !errors.Is(err, ErrKeyring) {
		t.Fatalf("expected keyring fallback: %v", err)
	}
	plain, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.inline) != 0 || plain.vault != nil {
		t.Fatal("ordinary Load retained credentials")
	}
}

func makePasswordFixture(t *testing.T, passphrase []byte, data string) string {
	t.Helper()
	salt, iv := []byte("12345678"), []byte("12345678ABCDEFGH")
	key, err := pbkdf2.Key(sha512.New, string(passphrase), salt, 100000, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	padding := aes.BlockSize - len(data)%aes.BlockSize
	padded := []byte(data + strings.Repeat(string(byte(padding)), padding))
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)
	return vaultYAML(hex.EncodeToString(salt), hex.EncodeToString(iv), base64.StdEncoding.EncodeToString(ciphertext))
}
