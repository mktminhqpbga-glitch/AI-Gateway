package tenantcli

import (
	"bytes"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestAccountKeySecretsPersistAndAreScoped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.CreateUser("first", 10)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateUser("second", 10)
	if err != nil {
		t.Fatal(err)
	}
	key, secret, err := s.IssueKey(user.ID, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	legacy, legacySecret, err := s.IssueKey(user.ID, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte(keySecretsBucket))
		if sealed := bucket.Get([]byte(key.ID)); len(sealed) == 0 || bytes.Contains(sealed, []byte(secret)) {
			t.Fatal("expected encrypted key")
		}
		return bucket.Delete([]byte(legacy.ID))
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.AccountKeySecrets(user.ID)
	if err != nil || len(got) != 1 || got[key.ID] != secret {
		t.Fatal("expected only the recoverable key for this account")
	}
	got, err = s.AccountKeySecrets(other.ID)
	if err != nil || len(got) != 0 {
		t.Fatal("another account must not see this key")
	}
	if _, err := s.Authenticate(legacySecret); err != nil {
		t.Fatal("legacy key must still authenticate")
	}
	if err := s.RevokeKey(key.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.AccountKeySecrets(user.ID)
	if err != nil || len(got) != 0 {
		t.Fatal("revoked key must not be displayed")
	}
}
