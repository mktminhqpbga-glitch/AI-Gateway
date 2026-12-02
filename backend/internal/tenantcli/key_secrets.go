package tenantcli

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"

	bolt "go.etcd.io/bbolt"
)

const keySecretsBucket = "key_secrets"

func openKeyVault(db *bolt.DB, path string) (cipher.AEAD, error) {
	keyPath := path + ".key"
	material, err := os.ReadFile(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := db.View(func(tx *bolt.Tx) error {
			if k, _ := tx.Bucket([]byte(keySecretsBucket)).Cursor().First(); k != nil {
				return errors.New("tenant key vault file is missing")
			}
			return nil
		}); err != nil {
			return nil, err
		}
		material = make([]byte, 32)
		if _, err := rand.Read(material); err != nil {
			return nil, err
		}
		// Open holds the database lock, so stores sharing this database cannot
		// generate competing keys.
		if err := writeVaultKey(keyPath, material); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if len(material) != 32 {
		return nil, errors.New("invalid tenant key vault file")
	}
	block, err := aes.NewCipher(material)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func writeVaultKey(path string, material []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".tenant-vault-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(material)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (s *Store) saveIssuedKey(tx *bolt.Tx, key APIKey, secret string) error {
	id := []byte(key.ID)
	if err := save(tx, "keys", id, key); err != nil {
		return err
	}
	sealed := s.keyVault.Seal(nil, nil, []byte(secret), id)
	return tx.Bucket([]byte(keySecretsBucket)).Put(id, sealed)
}

// AccountKeySecrets returns recoverable active keys for one account only.
func (s *Store) AccountKeySecrets(userID string) (map[string]string, error) {
	out := map[string]string{}
	err := s.db.View(func(tx *bolt.Tx) error {
		if _, err := load[User](tx, "users", []byte(userID)); err != nil {
			return err
		}
		keys, err := list[APIKey](tx, "keys")
		if err != nil {
			return err
		}
		vault := tx.Bucket([]byte(keySecretsBucket))
		for _, key := range keys {
			if key.UserID != userID || !keyActive(key) {
				continue
			}
			id := []byte(key.ID)
			sealed := vault.Get(id)
			if sealed == nil {
				continue // Keys issued before the vault was added contain only a hash.
			}
			secret, err := s.keyVault.Open(nil, nil, sealed, id)
			if err != nil {
				return err
			}
			out[key.ID] = string(secret)
		}
		return nil
	})
	return out, err
}
