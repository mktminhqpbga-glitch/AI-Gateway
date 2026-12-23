package tenantcli

import (
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

// KeyGrant restricts a single client's key without changing other keys owned by the user.
type KeyGrant struct {
	KeyID   string `json:"key_id"`
	RouteID string `json:"route_id"`
	Enabled bool   `json:"enabled"`
}

type KeyDefault struct {
	KeyID   string `json:"key_id"`
	Kind    string `json:"kind"`
	RouteID string `json:"route_id"`
}

func (s *Store) IssueScopedKey(userID, name string, limit, rate int64, expiresAt string) (APIKey, string, error) {
	if len(name) > 100 {
		return APIKey{}, "", ErrInvalid
	}
	if expiresAt != "" {
		expiry, e := time.Parse(time.RFC3339, expiresAt)
		if e != nil || !expiry.After(time.Now()) {
			return APIKey{}, "", ErrInvalid
		}
	}
	issued, secret, err := s.IssueKey(userID, limit, rate)
	if err != nil {
		return APIKey{}, "", err
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		item, e := load[APIKey](tx, "keys", []byte(issued.ID))
		if e != nil {
			return e
		}
		item.Scoped = true
		item.Name = name
		item.ExpiresAt = expiresAt
		issued = item
		return save(tx, "keys", []byte(item.ID), item)
	})
	if err != nil {
		_ = s.RevokeKey(issued.ID)
		return APIKey{}, "", err
	}
	return issued, secret, nil
}

func (s *Store) KeyGrants(keyID string) ([]KeyGrant, error) {
	grants := []KeyGrant{}
	err := s.db.View(func(tx *bolt.Tx) error {
		if _, e := load[APIKey](tx, "keys", []byte(keyID)); e != nil {
			return e
		}
		return tx.Bucket([]byte("key_grants")).ForEach(func(_, v []byte) error {
			var g KeyGrant
			if e := json.Unmarshal(v, &g); e != nil {
				return e
			}
			if g.KeyID == keyID {
				grants = append(grants, g)
			}
			return nil
		})
	})
	return grants, err
}

func (s *Store) GrantKey(keyID, modelID string, enabled bool) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		k, e := load[APIKey](tx, "keys", []byte(keyID))
		if e != nil {
			return e
		}
		if !k.Scoped || k.Status != "active" {
			return ErrForbidden
		}
		u, e := load[User](tx, "users", []byte(k.UserID))
		if e != nil || u.Status != "active" {
			return ErrForbidden
		}
		m, e := load[Model](tx, "models", []byte(modelID))
		if e != nil || !m.Enabled {
			return ErrForbidden
		}
		if e := save(tx, "key_grants", key(keyID, modelID), KeyGrant{keyID, modelID, enabled}); e != nil {
			return e
		}
		if !enabled {
			return releaseQueued(tx, "", keyID, modelID, "API Key model permission revoked")
		}
		return nil
	})
}

func keyCanUse(tx *bolt.Tx, k APIKey, modelID string) bool {
	if routeBucket(k) == workspaceCatalog {
		b := tx.Bucket([]byte(workspaceCatalog))
		return b != nil && b.Get([]byte(modelID)) != nil
	}
	if k.Scoped {
		g, e := load[KeyGrant](tx, "key_grants", key(k.ID, modelID))
		return e == nil && g.Enabled
	}
	g, e := load[Grant](tx, "grants", key(k.UserID, modelID))
	return e == nil && g.Enabled
}

func (s *Store) AllowedForKey(k APIKey) ([]Model, error) {
	result := []Model{}
	err := s.db.View(func(tx *bolt.Tx) error {
		current, e := load[APIKey](tx, "keys", []byte(k.ID))
		if e != nil || current.Status != "active" || !keyActive(current) {
			return ErrUnauthorized
		}
		user, e := load[User](tx, "users", []byte(current.UserID))
		if e != nil || user.Status != "active" {
			return ErrUnauthorized
		}
		models, e := list[Model](tx, routeBucket(current))
		if e != nil {
			return e
		}
		for _, m := range models {
			if m.Enabled && keyCanUse(tx, current, m.ID) {
				result = append(result, m)
			}
		}
		return nil
	})
	return result, err
}

func keyActive(k APIKey) bool {
	if k.Status != "active" {
		return false
	}
	if k.ExpiresAt == "" {
		return true
	}
	until, e := time.Parse(time.RFC3339, k.ExpiresAt)
	return e == nil && time.Now().Before(until)
}

func (s *Store) SetKeyDefault(keyID, kind, modelID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		k, e := load[APIKey](tx, "keys", []byte(keyID))
		if e != nil || !k.Scoped || !keyActive(k) {
			return ErrForbidden
		}
		m, e := load[Model](tx, "models", []byte(modelID))
		if e != nil || !m.Enabled || m.Kind != kind || !keyCanUse(tx, k, modelID) {
			return ErrForbidden
		}
		return save(tx, "key_defaults", key(keyID, kind), KeyDefault{keyID, kind, modelID})
	})
}

func (s *Store) ClearKeyDefault(keyID, kind string) error {
	if kind != "text" && kind != "image" && kind != "video" && kind != "voice" {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		k, err := load[APIKey](tx, "keys", []byte(keyID))
		if err != nil {
			return err
		}
		if !k.Scoped {
			return ErrForbidden
		}
		return tx.Bucket([]byte("key_defaults")).Delete(key(keyID, kind))
	})
}

func (s *Store) KeyDefaults(keyID string) ([]KeyDefault, error) {
	result := []KeyDefault{}
	err := s.db.View(func(tx *bolt.Tx) error {
		if _, e := load[APIKey](tx, "keys", []byte(keyID)); e != nil {
			return e
		}
		return tx.Bucket([]byte("key_defaults")).ForEach(func(_, v []byte) error {
			var entry KeyDefault
			if e := json.Unmarshal(v, &entry); e != nil {
				return e
			}
			if entry.KeyID == keyID {
				result = append(result, entry)
			}
			return nil
		})
	})
	return result, err
}

func (s *Store) DefaultModelForKey(k APIKey, kind string) (Model, error) {
	if !k.Scoped {
		return s.DefaultModel(k.UserID, kind)
	}
	var model Model
	err := s.db.View(func(tx *bolt.Tx) error {
		d, e := load[KeyDefault](tx, "key_defaults", key(k.ID, kind))
		if e != nil {
			return ErrForbidden
		}
		current, e := load[APIKey](tx, "keys", []byte(k.ID))
		if e != nil || !keyActive(current) || !keyCanUse(tx, current, d.RouteID) {
			return ErrForbidden
		}
		model, e = load[Model](tx, "models", []byte(d.RouteID))
		if e != nil || !model.Enabled || model.Kind != kind {
			return ErrForbidden
		}
		return nil
	})
	return model, err
}
