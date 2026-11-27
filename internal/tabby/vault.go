package tabby

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// ErrBadPassphrase means the vault's outer metadata was valid but the supplied
// passphrase did not produce a usable plaintext. Tabby v1 uses unauthenticated
// CBC, so ciphertext corruption can produce the same error.
var ErrBadPassphrase = errors.New("incorrect Tabby vault passphrase or damaged ciphertext")

const (
	vaultVersion    = 1
	vaultIterations = 100000
	vaultSaltSize   = 8
	vaultKeySize    = 32
)

type storedVault struct {
	salt, iv, ciphertext []byte
}

func parseVault(node *yaml.Node) (*storedVault, error) {
	var metadata struct {
		Version  yaml.Node `yaml:"version"`
		KeySalt  yaml.Node `yaml:"keySalt"`
		IV       yaml.Node `yaml:"iv"`
		Contents yaml.Node `yaml:"contents"`
	}
	if !isMapping(node) || node.Decode(&metadata) != nil {
		return nil, errors.New("missing or invalid Tabby vault metadata")
	}

	version := deref(&metadata.Version)
	var number int
	if version.ShortTag() != "!!int" || version.Decode(&number) != nil {
		return nil, errors.New("missing or invalid Tabby vault version")
	}
	if number != vaultVersion {
		return nil, errors.New("unsupported Tabby vault version (expected version 1)")
	}
	decode := func(node *yaml.Node, decodeString func(string) ([]byte, error)) ([]byte, bool) {
		n := deref(node)
		if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
			return nil, false
		}
		b, err := decodeString(n.Value)
		return b, err == nil
	}
	salt, ok := decode(&metadata.KeySalt, hex.DecodeString)
	if !ok || len(salt) != vaultSaltSize {
		return nil, errors.New("invalid Tabby vault key salt")
	}
	iv, ok := decode(&metadata.IV, hex.DecodeString)
	if !ok || len(iv) != aes.BlockSize {
		return nil, errors.New("invalid Tabby vault IV")
	}
	ciphertext, ok := decode(&metadata.Contents, base64.StdEncoding.Strict().DecodeString)
	if !ok || len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("invalid Tabby vault ciphertext")
	}
	return &storedVault{salt: salt, iv: iv, ciphertext: ciphertext}, nil
}

func (v *storedVault) open(passphrase []byte, read func([]byte) error) error {
	key, err := pbkdf2.Key(sha512.New, string(passphrase), v.salt, vaultIterations, vaultKeySize)
	if err != nil {
		return errors.New("cannot derive Tabby vault key")
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return errors.New("cannot initialize Tabby vault cipher")
	}
	plaintext := make([]byte, len(v.ciphertext))
	defer clear(plaintext)
	cipher.NewCBCDecrypter(block, v.iv).CryptBlocks(plaintext, v.ciphertext)
	jsonData, ok := unpad(plaintext)
	if !ok || !utf8.Valid(jsonData) {
		return ErrBadPassphrase
	}

	if !json.Valid(jsonData) {
		return ErrBadPassphrase
	}
	return read(jsonData)
}

func (v *storedVault) profiles(passphrase []byte) (profiles []Profile, err error) {
	err = v.open(passphrase, func(data []byte) error {
		var contents struct {
			Config json.RawMessage `json:"config"`
		}
		defer func() { clear(contents.Config) }()
		if json.Unmarshal(data, &contents) != nil {
			return errInvalidVaultConfig
		}
		var cfg yaml.Node
		if len(contents.Config) == 0 || yaml.Unmarshal(contents.Config, &cfg) != nil || !isMapping(&cfg) {
			return errInvalidVaultConfig
		}
		profiles, err = parseProfiles(&cfg)
		return err
	})
	return profiles, err
}

var errInvalidVaultConfig = errors.New("invalid or missing config in Tabby vault")

func unpad(plaintext []byte) ([]byte, bool) {
	// Vault metadata validation guarantees a non-empty, block-aligned buffer.
	padding := int(plaintext[len(plaintext)-1])
	if padding < 1 || padding > aes.BlockSize {
		return nil, false
	}
	end := len(plaintext) - padding
	for _, b := range plaintext[end:] {
		if b != byte(padding) {
			return nil, false
		}
	}
	return plaintext[:end], true
}
