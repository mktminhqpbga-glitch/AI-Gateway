package tenantcli

import (
	"bytes"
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

// A blank model_access inherits the account policy. "selected" keeps a
// per-key allowlist even when the account gives all models to other keys.
type KeyAccess struct {
	ModelAccess string            `json:"model_access"`
	RouteIDs    []string          `json:"route_ids"`
	Defaults    map[string]string `json:"defaults"`
}

func (s *Store) IssueScopedKey(userID, name string, limit, rate int64, expiresAt string) (APIKey, string, error) {
	return s.IssueScopedKeyWithAccess(userID, name, limit, rate, expiresAt, nil)
}

func (s *Store) IssueScopedKeyWithAccess(userID, name string, limit, rate int64, expiresAt string, access *KeyAccess) (APIKey, string, error) {
	if len(name) > 100 {
		return APIKey{}, "", ErrInvalid
	}
	if expiresAt != "" {
		expiry, e := time.Parse(time.RFC3339, expiresAt)
		if e != nil || !expiry.After(time.Now()) {
			return APIKey{}, "", ErrInvalid
		}
	}
	return s.issueKey(APIKey{UserID: userID, Name: name, MonthlyLimit: limit, RequestsPerMinute: rate,
		ExpiresAt: expiresAt, Scoped: true}, access)
}

func (s *Store) SetKeyAccess(keyID string, access KeyAccess) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		k, err := load[APIKey](tx, "keys", []byte(keyID))
		if err != nil || !k.Scoped || !keyActive(k) {
			return ErrForbidden
		}
		user, err := load[User](tx, "users", []byte(k.UserID))
		if err != nil || user.Status != "active" {
			return ErrForbidden
		}
		if err := saveKeyAccess(tx, &k, user, access); err != nil {
			return err
		}
		if err := save(tx, "keys", []byte(k.ID), k); err != nil {
			return err
		}
		return releaseQueuedWhere(tx, "API Key model permission revoked", func(j Job) bool {
			return j.KeyID == k.ID && !keyCanUse(tx, k, user, j.ModelID)
		})
	})
}

func saveKeyAccess(tx *bolt.Tx, k *APIKey, user User, access KeyAccess) error {
	if access.RouteIDs == nil {
		return ErrInvalid
	}
	switch access.ModelAccess {
	case "", "all", "selected":
		k.ModelAccess = access.ModelAccess
	default:
		return ErrInvalid
	}
	models, err := list[Model](tx, "models")
	if err != nil {
		return err
	}
	enabled := make(map[string]Model, len(models))
	for _, m := range models {
		if m.Enabled {
			enabled[m.ID] = m
		}
	}
	granted := make(map[string]bool, len(access.RouteIDs))
	for _, routeID := range access.RouteIDs {
		if _, exists := enabled[routeID]; !exists {
			// Retain an existing grant while its route is disabled.
			previous, err := load[KeyGrant](tx, "key_grants", key(k.ID, routeID))
			if err != nil || !previous.Enabled {
				return ErrForbidden
			}
		}
		granted[routeID] = true
	}
	for kind, routeID := range access.Defaults {
		if kind != "text" && kind != "image" && kind != "video" {
			return ErrInvalid
		}
		if routeID != "" && (enabled[routeID].Kind != kind || !(allModelsForKey(*k, user) || granted[routeID])) {
			return ErrForbidden
		}
	}

	grants := tx.Bucket([]byte("key_grants"))
	cursor := grants.Cursor()
	prefix := key(k.ID, "")
	// Gather keys first so cursor deletion cannot skip entries.
	var previous [][]byte
	for id, _ := cursor.Seek(prefix); id != nil && bytes.HasPrefix(id, prefix); id, _ = cursor.Next() {
		previous = append(previous, bytes.Clone(id))
	}
	for _, id := range previous {
		if err := grants.Delete(id); err != nil {
			return err
		}
	}
	for routeID := range granted {
		if err := save(tx, "key_grants", key(k.ID, routeID), KeyGrant{k.ID, routeID, true}); err != nil {
			return err
		}
	}
	for _, kind := range []string{"text", "image", "video"} {
		if routeID := access.Defaults[kind]; routeID != "" {
			if err := save(tx, "key_defaults", key(k.ID, kind), KeyDefault{k.ID, kind, routeID}); err != nil {
				return err
			}
		} else if err := tx.Bucket([]byte("key_defaults")).Delete(key(k.ID, kind)); err != nil {
			return err
		}
	}
	return nil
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
		if !enabled && !allModelsForKey(k, u) {
			return releaseQueued(tx, "", keyID, modelID, "API Key model permission revoked")
		}
		return nil
	})
}

func allModelsForKey(k APIKey, user User) bool {
	return k.ModelAccess == "all" || k.ModelAccess == "" && user.AllModels
}

func keyCanUse(tx *bolt.Tx, k APIKey, user User, modelID string) bool {
	if allModelsForKey(k, user) {
		return true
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
		models, e := list[Model](tx, "models")
		if e != nil {
			return e
		}
		for _, m := range models {
			if m.Enabled && keyCanUse(tx, current, user, m.ID) {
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
		user, e := load[User](tx, "users", []byte(k.UserID))
		if e != nil || user.Status != "active" {
			return ErrForbidden
		}
		m, e := load[Model](tx, "models", []byte(modelID))
		if e != nil || !m.Enabled || m.Kind != kind || !keyCanUse(tx, k, user, modelID) {
			return ErrForbidden
		}
		return save(tx, "key_defaults", key(keyID, kind), KeyDefault{keyID, kind, modelID})
	})
}

func (s *Store) ClearKeyDefault(keyID, kind string) error {
	if kind != "text" && kind != "image" && kind != "video" {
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
		if e != nil || !keyActive(current) {
			return ErrForbidden
		}
		user, e := load[User](tx, "users", []byte(current.UserID))
		if e != nil || user.Status != "active" || !keyCanUse(tx, current, user, d.RouteID) {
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
