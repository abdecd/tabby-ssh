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

func TestVaultMalformedDecryptedData(t *testing.T) {
	passphrase := []byte("test-only-vault-passphrase")
	// This tests post-decryption validation; testdata/encrypted-v1.yaml checks
	// independent interoperability rather than repeating our crypto choices.
	salt := []byte("12345678")
	iv := []byte("12345678ABCDEFGH")
	key, err := pbkdf2.Key(sha512.New, string(passphrase), salt, 100000, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, plaintext string
		badPassphrase   bool
	}{
		{"invalid JSON", "{CONFIDENTIAL", true},
		{"invalid UTF-8", "\xffCONFIDENTIAL", true},
		{"missing config", `{"secrets":["CONFIDENTIAL"]}`, false},
		{"malformed config", `{"config":"CONFIDENTIAL"}`, false},
		{"malformed profile", `{"config":{"profiles":[{"type":"ssh","options":{"host":["CONFIDENTIAL"]}}]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			padding := aes.BlockSize - len(tc.plaintext)%aes.BlockSize
			padded := []byte(tc.plaintext + strings.Repeat(string(byte(padding)), padding))
			encrypted := make([]byte, len(padded))
			cipher.NewCBCEncrypter(block, iv).CryptBlocks(encrypted, padded)
			text := vaultYAML(hex.EncodeToString(salt), hex.EncodeToString(iv), base64.StdEncoding.EncodeToString(encrypted))
			doc, err := Load(writeConfig(t, text))
			if err != nil {
				t.Fatal(err)
			}
			profiles, err := doc.Profiles(passphrase)
			if err == nil || profiles != nil || errors.Is(err, ErrBadPassphrase) != tc.badPassphrase ||
				strings.Contains(err.Error(), "CONFIDENTIAL") {
				t.Fatalf("invalid or unredacted decrypt error %v", err)
			}
		})
	}
}

func TestUnpad(t *testing.T) {
	for _, tc := range []struct {
		name, block string
		want        string
		ok          bool
	}{
		{"zero", strings.Repeat("x", 15) + "\x00", "", false},
		{"too much", strings.Repeat("x", 15) + "\x11", "", false},
		{"inconsistent", strings.Repeat("x", 14) + "\x01\x02", "", false},
		{"one byte", strings.Repeat("x", 15) + "\x01", strings.Repeat("x", 15), true},
		{"full block", strings.Repeat("x", 16) + strings.Repeat("\x10", 16), strings.Repeat("x", 16), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := unpad([]byte(tc.block))
			if ok != tc.ok || string(got) != tc.want {
				t.Errorf("unpad = (%q, %t); want (%q, %t)", got, ok, tc.want, tc.ok)
			}
		})
	}
}
