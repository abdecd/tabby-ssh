// Package tabby reads saved Tabby SSH profiles without modifying the config,
// executing its commands, or opening any of its referenced key files.
package tabby

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v3"
)

// Document is a read-only snapshot of a Tabby config.yaml. An encrypted
// document keeps only ciphertext; LoadForPassword also retains inline
// credentials from a plain document. Its methods can be called concurrently.
type Document struct {
	plain    []Profile
	inline   []string
	vault    *storedVault
	locked   bool
	vaultErr error
}

// DefaultPath returns Tabby's default config.yaml path. It does not check if
// the file exists. It honors TABBY_CONFIG_DIRECTORY and, on Linux,
// XDG_CONFIG_HOME.
func DefaultPath() (string, error) {
	if dir := os.Getenv("TABBY_CONFIG_DIRECTORY"); dir != "" {
		return filepath.Join(dir, "config.yaml"), nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate Tabby config: %w", err)
	}
	return filepath.Join(dir, "tabby", "config.yaml"), nil
}

// Load reads and validates a config or, for encrypted configs, the outer
// vault metadata. It neither decrypts the vault nor modifies the file.
func Load(path string) (*Document, error) { return load(path, false, false) }

// LoadForPassword also prepares credentials for an explicit lookup. Use Load
// instead for listing and when saved passwords are not wanted.
func LoadForPassword(path string) (*Document, error) { return load(path, true, true) }

// LoadForUnlock includes a separate credentials vault, but does not retain
// inline SSH passwords from the profile list.
func LoadForUnlock(path string) (*Document, error) { return load(path, false, true) }

func load(path string, credentials, includeVault bool) (*Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read Tabby config: %w", err)
	}
	defer clear(data)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if err == io.EOF {
			return &Document{}, nil
		}
		return nil, errInvalidYAML
	}
	if err := dec.Decode(&yaml.Node{}); err != io.EOF {
		return nil, errInvalidYAML
	}
	var envelope struct {
		Encrypted yaml.Node `yaml:"encrypted"`
		Vault     yaml.Node `yaml:"vault"`
	}
	if !isMapping(&root) || root.Decode(&envelope) != nil {
		return nil, errInvalidYAML
	}
	var encrypted bool
	if err := readBool(&envelope.Encrypted, &encrypted); err != nil {
		return nil, errors.New("invalid Tabby encrypted flag")
	}
	if encrypted {
		vault, err := parseVault(&envelope.Vault)
		if err != nil {
			return nil, err
		}
		return &Document{vault: vault, locked: true}, nil
	}
	doc := &Document{}
	if credentials {
		doc.plain, err = parseProfilesWithPasswords(&root, &doc.inline)
	} else {
		doc.plain, err = parseProfiles(&root)
	}
	if err != nil {
		return nil, err
	}
	if includeVault && !isNull(&envelope.Vault) {
		doc.vault, doc.vaultErr = parseVault(&envelope.Vault)
	}
	return doc, nil
}

// Encrypted reports whether the config, rather than only saved credentials,
// is encrypted. A vault can be present even when this returns false.
func (d *Document) Encrypted() bool { return d.locked }

// UnlockRequired reports whether this document has a Vault to unlock and
// rejects malformed Vault metadata before prompting for a passphrase.
func (d *Document) UnlockRequired() (bool, error) { return d.vault != nil, d.vaultErr }

// ValidatePassphrase checks a Vault passphrase without returning any secrets.
func (d *Document) ValidatePassphrase(passphrase []byte) error {
	if d.vaultErr != nil {
		return d.vaultErr
	}
	if d.vault == nil {
		return nil
	}
	if d.locked {
		_, err := d.Profiles(passphrase)
		return err
	}
	return d.vault.open(passphrase, func(data []byte) error {
		// open already validates JSON; a Tabby credentials Vault is an object.
		if bytes.TrimSpace(data)[0] != '{' {
			return errors.New("invalid Tabby vault data")
		}
		return nil
	})
}

// Profiles returns saved SSH profiles with their effective options. It ignores
// passphrase for plain configs and neither modifies nor retains the passphrase
// or caches decrypted data. Callers may modify the returned profiles.
func (d *Document) Profiles(passphrase []byte) ([]Profile, error) {
	if d.locked {
		return d.vault.profiles(passphrase)
	}
	profiles := slices.Clone(d.plain)
	for i := range profiles {
		profiles[i].Options.PrivateKeys = slices.Clone(profiles[i].Options.PrivateKeys)
	}
	return profiles, nil
}
