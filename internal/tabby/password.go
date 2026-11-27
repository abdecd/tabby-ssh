package tabby

import (
	"encoding/json"
	"errors"
	"strconv"

	"go.yaml.in/yaml/v3"
)

var (
	ErrNoPassword = errors.New("no saved SSH password for this profile")
	ErrKeyring    = errors.New("saved Tabby SSH passwords are stored in the system keyring")
)

// PasswordNeedsUnlock only applies to a non-encrypted profile list with a
// separately encrypted credentials vault and no inline password for the profile.
func (d *Document) PasswordNeedsUnlock(index int) bool {
	return !d.locked && d.vault != nil && d.inlinePassword(index) == ""
}

func (d *Document) inlinePassword(index int) string {
	if index < 0 || index >= len(d.inline) {
		return ""
	}
	return d.inline[index]
}

// Password reads one credential only. The index refers to the SSH profile
// order from Profiles; user is the resolved SSH username.
func (d *Document) Password(index int, user string, passphrase []byte) ([]byte, error) {
	if !d.locked {
		if password := d.inlinePassword(index); password != "" {
			return []byte(password), nil
		}
		if d.vaultErr != nil {
			return nil, d.vaultErr
		}
		if d.vault == nil {
			return nil, ErrKeyring
		}
		if index < 0 || index >= len(d.plain) {
			return nil, ErrNoPassword
		}
	}

	var value []byte
	err := d.vault.open(passphrase, func(data []byte) error {
		var envelope struct {
			Config  json.RawMessage `json:"config"`
			Secrets json.RawMessage `json:"secrets"`
		}
		defer func() { clear(envelope.Config); clear(envelope.Secrets) }()
		if json.Unmarshal(data, &envelope) != nil {
			return errors.New("invalid Tabby vault data")
		}
		var p Profile
		if d.locked {
			var cfg yaml.Node
			if len(envelope.Config) == 0 || yaml.Unmarshal(envelope.Config, &cfg) != nil || !isMapping(&cfg) {
				return errInvalidVaultConfig
			}
			var inline []string
			profiles, err := parseProfilesWithPasswords(&cfg, &inline)
			if err != nil {
				return err
			}
			if index < 0 || index >= len(profiles) {
				return ErrNoPassword
			}
			if inline[index] != "" {
				value = []byte(inline[index])
				return nil
			}
			p = profiles[index]
		} else {
			p = d.plain[index]
		}
		var err error
		value, err = vaultPassword(envelope.Secrets, p.Options.Host, user, p.Options.Port)
		return err
	})
	return value, err
}

func vaultPassword(data []byte, host, user string, port int) ([]byte, error) {
	if len(data) == 0 {
		return nil, ErrNoPassword
	}
	var secrets []json.RawMessage
	if json.Unmarshal(data, &secrets) != nil {
		return nil, errors.New("invalid Tabby vault secret list")
	}
	defer func() {
		for _, secret := range secrets {
			clear(secret)
		}
	}()
	var fallback json.RawMessage
	for _, secret := range secrets {
		var meta struct {
			Type string `json:"type"`
			Key  struct {
				Host *string         `json:"host"`
				User string          `json:"user"`
				Port json.RawMessage `json:"port"`
			} `json:"key"`
		}
		if json.Unmarshal(secret, &meta) != nil || meta.Type != "ssh:password" || meta.Key.Host == nil || meta.Key.User != user {
			continue
		}
		var savedPort int
		if json.Unmarshal(meta.Key.Port, &savedPort) != nil {
			var text string
			if json.Unmarshal(meta.Key.Port, &text) != nil {
				continue
			}
			var err error
			savedPort, err = strconv.Atoi(text)
			if err != nil {
				continue
			}
		}
		if savedPort != port {
			continue
		}
		if *meta.Key.Host == host {
			return decodePassword(secret)
		}
		if *meta.Key.Host == "" && fallback == nil {
			fallback = secret // Tabby's explicit default password for this account and port.
		}
	}
	if fallback != nil {
		return decodePassword(fallback)
	}
	return nil, ErrNoPassword
}

func decodePassword(secret json.RawMessage) ([]byte, error) {
	var entry struct {
		Value string `json:"value"`
	}
	if json.Unmarshal(secret, &entry) == nil && entry.Value != "" {
		return []byte(entry.Value), nil
	}
	return nil, ErrNoPassword
}
