package tenantcli

import (
	"errors"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

type BillingEvent struct {
	ID         string `json:"id"`
	JobID      string `json:"job_id"`
	UserID     string `json:"user_id"`
	KeyID      string `json:"key_id"`
	Event      string `json:"event"`
	Credits    int64  `json:"credits"`
	RecordedAt string `json:"recorded_at"`
}

func (s *Store) SetUserQuota(userID string, monthly int64, includeActiveKeys bool) error {
	if monthly < 0 {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		user, err := load[User](tx, "users", []byte(userID))
		if err != nil {
			return err
		}
		if includeActiveKeys && user.Status == "deleted" {
			return ErrConflict
		}
		user.MonthlyLimit = monthly
		if includeActiveKeys && monthly == 0 {
			user.AllModels = true
		}
		if err := save(tx, "users", []byte(userID), user); err != nil {
			return err
		}
		if !includeActiveKeys {
			return nil
		}
		keys, err := list[APIKey](tx, "keys")
		if err != nil {
			return err
		}
		for _, apiKey := range keys {
			if apiKey.UserID != userID || apiKey.Status != "active" || apiKey.MonthlyLimit == monthly {
				continue
			}
			apiKey.MonthlyLimit = monthly
			if err := save(tx, "keys", []byte(apiKey.ID), apiKey); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) SetUserModelAccess(userID string, allModels bool) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		user, err := load[User](tx, "users", []byte(userID))
		if err != nil {
			return err
		}
		if user.Status != "active" {
			return ErrForbidden
		}
		user.AllModels = allModels
		if err := save(tx, "users", []byte(userID), user); err != nil || allModels {
			return err
		}
		return releaseQueuedWhere(tx, "Account model permission revoked", func(j Job) bool {
			if j.UserID != userID {
				return false
			}
			k, err := load[APIKey](tx, "keys", []byte(j.KeyID))
			return err == nil && !keyCanUse(tx, k, user, j.ModelID)
		})
	})
}

func (s *Store) SetKeyQuota(keyID string, monthly int64) error {
	if monthly < 0 {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		k, err := load[APIKey](tx, "keys", []byte(keyID))
		if err != nil {
			return err
		}
		if k.Status != "active" {
			return ErrConflict
		}
		k.MonthlyLimit = monthly
		return save(tx, "keys", []byte(keyID), k)
	})
}

// DeleteUser disables access without erasing immutable billing/job evidence.
// No running upstream request is cancelled or retried automatically.
func (s *Store) DeleteUser(userID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		user, err := load[User](tx, "users", []byte(userID))
		if err != nil {
			return err
		}
		if user.Status == "deleted" {
			return nil
		}
		user.Status = "deleted"
		if err = save(tx, "users", []byte(userID), user); err != nil {
			return err
		}
		if err = tx.Bucket([]byte("keys")).ForEach(func(k, v []byte) error {
			var entry APIKey
			if err := json.Unmarshal(v, &entry); err != nil {
				return err
			}
			if entry.UserID != userID || entry.Status == "revoked" {
				return nil
			}
			entry.Status = "revoked"
			return save(tx, "keys", k, entry)
		}); err != nil {
			return err
		}
		return releaseQueued(tx, userID, "", "", "User deleted before upstream submission")
	})
}
func (s *Store) Usage(userID, keyID string) int64 {
	var total int64
	_ = s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("jobs")).ForEach(func(k, v []byte) error {
			var job Job
			if e := json.Unmarshal(v, &job); e != nil {
				return e
			}
			if job.UserID != userID || (keyID != "" && job.KeyID != keyID) || !strings.HasPrefix(job.CreatedAt, time.Now().UTC().Format("2006-01")) {
				return nil
			}
			switch job.Status {
			case "queued", "running", "resuming", "unknown":
				total += job.Reserved
			case "completed", "settled_no_result":
				total += job.Charged
			}
			return nil
		})
	})
	return total
}
func (s *Store) Billing() ([]BillingEvent, error) {
	var out []BillingEvent
	e := s.db.View(func(tx *bolt.Tx) error { var err error; out, err = list[BillingEvent](tx, "billing"); return err })
	return out, e
}
func event(tx *bolt.Tx, job Job, typ string, credits int64) error {
	v := BillingEvent{ID: id(), JobID: job.ID, UserID: job.UserID, KeyID: job.KeyID, Event: typ, Credits: credits, RecordedAt: timestamp()}
	return save(tx, "billing", []byte(v.ID), v)
}
func releaseQueued(tx *bolt.Tx, userID, keyID, modelID, reason string) error {
	return releaseQueuedWhere(tx, reason, func(j Job) bool {
		return (userID == "" || j.UserID == userID) && (keyID == "" || j.KeyID == keyID) &&
			(modelID == "" || j.ModelID == modelID)
	})
}

func releaseQueuedWhere(tx *bolt.Tx, reason string, match func(Job) bool) error {
	return tx.Bucket([]byte("jobs")).ForEach(func(k, v []byte) error {
		var j Job
		if e := json.Unmarshal(v, &j); e != nil {
			return e
		}
		if j.Status != "queued" || !match(j) {
			return nil
		}
		j.Status = "cancelled"
		transition(&j, "cancelled")
		j.Reserved = 0
		j.Error = reason
		j.UpdatedAt = timestamp()
		if e := save(tx, "jobs", k, j); e != nil {
			return e
		}
		return event(tx, j, "released", 0)
	})
}
func (s *Store) CancelQueued(userID, jobID string) (Job, error) {
	return s.cancelQueued(userID, "", jobID)
}
func (s *Store) CancelQueuedForKey(userID, keyID, jobID string) (Job, error) {
	return s.cancelQueued(userID, keyID, jobID)
}
func (s *Store) cancelQueued(userID, keyID, jobID string) (Job, error) {
	var result Job
	e := s.db.Update(func(tx *bolt.Tx) error {
		j, e := load[Job](tx, "jobs", []byte(jobID))
		if e != nil {
			return e
		}
		if j.UserID != userID || (keyID != "" && j.KeyID != keyID) {
			return ErrNotFound
		}
		if j.Status != "queued" {
			return ErrConflict
		}
		j.Status = "cancelled"
		transition(&j, "cancelled")
		j.Reserved = 0
		j.UpdatedAt = timestamp()
		transition(&j, j.Status)
		if e := save(tx, "jobs", []byte(jobID), j); e != nil {
			return e
		}
		if e := event(tx, j, "released", 0); e != nil {
			return e
		}
		result = j
		return nil
	})
	return result, e
}
func (s *Store) Reconcile(jobID, action string, units int64) (Job, error) {
	var result Job
	e := s.db.Update(func(tx *bolt.Tx) error {
		j, e := load[Job](tx, "jobs", []byte(jobID))
		if e != nil {
			return e
		}
		if j.Status != "unknown" && j.Status != "resuming" {
			return ErrConflict
		}
		if action == "release" {
			j.Status = "failed"
			j.Reserved = 0
			j.Error = "Quota đã được giải phóng sau xác minh upstream."
		} else if action == "settle" {
			if units < 1 || units > j.MaxUnits {
				return ErrInvalid
			}
			j.BilledUnits = units
			j.Charged = units * j.UnitPrice
			if j.PriceUnit == "k_tokens" {
				j.Charged = ((units + 999) / 1000) * j.UnitPrice
			}
			if len(j.Output) > 0 {
				j.Status = "completed"
			} else {
				j.Status = "settled_no_result"
			}
			j.Reserved = 0
			j.Error = "Upstream đã ghi nhận sử dụng, nhưng chưa có kết quả được lưu."
		} else {
			return ErrInvalid
		}
		j.UpdatedAt = timestamp()
		transition(&j, j.Status)
		if e = save(tx, "jobs", []byte(jobID), j); e != nil {
			return e
		}
		if e = event(tx, j, action, j.Charged); e != nil {
			return e
		}
		result = j
		return nil
	})
	return result, e
}
func (s *Store) SetKeyRate(keyID string, rate int64) error {
	if rate < 1 || rate > 10000 {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		k, e := load[APIKey](tx, "keys", []byte(keyID))
		if e != nil {
			return e
		}
		k.RequestsPerMinute = rate
		return save(tx, "keys", []byte(keyID), k)
	})
}
func (s *Store) CancelQueuedByUser(userID, reason string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("jobs")).ForEach(func(k, v []byte) error {
			var j Job
			if e := json.Unmarshal(v, &j); e != nil {
				return e
			}
			if j.UserID != userID || j.Status != "queued" {
				return nil
			}
			j.Status = "cancelled"
			transition(&j, "cancelled")
			j.Reserved = 0
			j.Error = reason
			j.UpdatedAt = timestamp()
			if e := save(tx, "jobs", k, j); e != nil {
				return e
			}
			return event(tx, j, "released", 0)
		})
	})
}
func (s *Store) ValidatePluginRoute(modelID, kind, action string) error {
	return s.db.View(func(tx *bolt.Tx) error {
		plugins, e := list[Plugin](tx, "plugins")
		if e != nil {
			return e
		}
		for _, plugin := range plugins {
			for _, m := range plugin.Manifest.Models {
				if m.ID != modelID {
					continue
				}
				if plugin.Status != "approved" || m.Kind != kind {
					return ErrForbidden
				}
				for _, x := range m.Actions {
					if x == action {
						return nil
					}
				}
				return ErrForbidden
			}
		}
		return nil
	})
}
func (s *Store) ValidateOwnedKey(identity *Identity) error {
	if identity == nil || identity.User.ID == "" || identity.Key.ID == "" {
		return ErrUnauthorized
	}
	return s.db.View(func(tx *bolt.Tx) error {
		u, e := load[User](tx, "users", []byte(identity.User.ID))
		if e != nil || u.Status != "active" {
			return ErrUnauthorized
		}
		k, e := load[APIKey](tx, "keys", []byte(identity.Key.ID))
		if e != nil || k.Status != "active" {
			return ErrUnauthorized
		}
		if k.UserID != u.ID {
			return errors.New("key owner mismatch")
		}
		return nil
	})
}
