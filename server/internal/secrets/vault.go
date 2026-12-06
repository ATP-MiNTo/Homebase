package secrets

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
)

// ErrVaultKeyMissing is returned when the vault file exists but its key is gone from the keychain.
var ErrVaultKeyMissing = errors.New("the vault key is missing from the OS keychain")

// openKeychainVault opens the vault in dir, sealed with the key from the keychain. It creates
// the key and the vault on first use.
func openKeychainVault(dir string, kc Keychain, rnd io.Reader, log *slog.Logger) (*File, error) {
	path := filepath.Join(dir, VaultFileName)
	key, err := kc.Get(VaultKeyName)
	switch {
	case errors.Is(err, ErrNotFound):
		if Exists(path) {
			return nil, fmt.Errorf("%w: %s cannot be opened and was left untouched; restore the %q item of service %q, "+
				"or move the file away to start with empty secrets and sign in again",
				ErrVaultKeyMissing, path, VaultKeyName, Service)
		}
		key = make([]byte, keyLen)
		if _, err := io.ReadFull(rnd, key); err != nil {
			return nil, fmt.Errorf("create vault key: %w", err)
		}
		if err := kc.Set(VaultKeyName, key); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	}
	v, err := OpenVault(path, key, rnd)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return v, nil
}
