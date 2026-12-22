package tenantcli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/google/uuid"
	bolt "go.etcd.io/bbolt"
)

const MuseProvider = "muse-http"

type MuseAccount struct {
	ID           string `json:"id"`
	KeyID        string `json:"key_id"`
	Daily        int    `json:"daily_limit"`
	ProxyEnabled bool   `json:"proxy_enabled"`
}
type MusePolicy struct {
	Paused bool `json:"paused"`
	Limit  int  `json:"limit"`
}
type MuseUsage struct {
	MusePolicy
	MuseAccount
	Day     string `json:"day"`
	Used    int    `json:"used"`
	Running bool   `json:"running,omitempty"`
}

func MuseKind(model string) string {
	switch model {
	case "muse-http-chat":
		return "text"
	case "muse-http-image":
		return "image"
	case "muse-http-video", "muse-http-video-edit", "muse-http-video-extend":
		return "video"
	}
	return ""
}

// MuseSnapshot is immutable. Imports only append and publish a new slice.
func (s *Store) MuseSnapshot() []MuseAccount {
	s.museMu.RLock()
	defer s.museMu.RUnlock()
	return s.museAccounts
}
func (s *Store) ReplaceMuseAccounts(rows []MuseAccount) {
	s.museMu.Lock()
	defer s.museMu.Unlock()
	s.museAccounts = rows
}
func (s *Store) CanImportMuse(k string) bool {
	return s.db.View(func(tx *bolt.Tx) error {
		_, err := projectOwner(tx, k)
		return err
	}) == nil
}
func (s *Store) HasMuseKey(keyID string) bool {
	for _, a := range s.MuseSnapshot() {
		if a.KeyID == keyID {
			return true
		}
	}
	return false
}

func (s *Store) validateMuse(tx *bolt.Tx, m Model, keyID, action string, p map[string]json.RawMessage) error {
	if m.Provider != MuseProvider {
		return nil
	}
	if !s.HasMuseKey(keyID) || MuseKind(m.UpstreamModel) != m.Kind || m.PricingUnit != "request" {
		return ErrForbidden
	}
	for name, raw := range p {
		switch name {
		case "model", "messages", "prompt", "references", "source_media_id":
		case "seconds", "resolution", "aspect_ratio":
			if name != "seconds" && (len(raw) == 0 || raw[0] != '"') {
				return ErrInvalid
			}
			var v string
			if json.Unmarshal(raw, &v) != nil {
				v = string(raw)
			}
			switch name {
			case "seconds":
				n, err := strconv.Atoi(v)
				if m.Kind != "video" || err != nil || n < 1 || n > 60 {
					return ErrInvalid
				}
			case "resolution":
				if m.Kind == "text" || (v != "480p" && v != "720p" && v != "1080p") {
					return ErrInvalid
				}
			case "aspect_ratio":
				if m.Kind == "text" || (v != "16:9" && v != "9:16" && v != "1:1") {
					return ErrInvalid
				}
			}
		default:
			return fmt.Errorf("%w: tùy chọn Muse chưa hỗ trợ", ErrInvalid)
		}
	}
	var prompt string
	if m.Kind == "text" && p["messages"] != nil {
		var messages []struct{ Role, Content string }
		if p["prompt"] != nil || json.Unmarshal(p["messages"], &messages) != nil || len(messages) == 0 {
			return ErrInvalid
		}
		for _, msg := range messages {
			if (msg.Role != "user" && msg.Role != "system" && msg.Role != "assistant") || strings.TrimSpace(msg.Content) == "" {
				return ErrInvalid
			}
			prompt += msg.Role + ": " + msg.Content + "\n"
		}
	} else if json.Unmarshal(p["prompt"], &prompt) != nil || p["messages"] != nil {
		return ErrInvalid
	}
	if len(prompt) > 16000 || strings.TrimSpace(prompt) == "" {
		return ErrInvalid
	}
	source := m.UpstreamModel == "muse-http-video-edit" || m.UpstreamModel == "muse-http-video-extend"
	if source != (p["source_media_id"] != nil) {
		return fmt.Errorf("%w: kiểm tra video nguồn", ErrInvalid)
	}
	if source {
		var id string
		if json.Unmarshal(p["source_media_id"], &id) != nil {
			return ErrInvalid
		}
		item, err := load[Media](tx, "files", []byte(id))
		if err != nil || item.KeyID != keyID || item.MIME != "video/mp4" {
			return ErrInvalid
		}
	}
	var refs []string
	if p["references"] != nil {
		if json.Unmarshal(p["references"], &refs) != nil || len(refs) > 7 {
			return ErrInvalid
		}
		var total int64
		for _, id := range refs {
			item, err := load[Media](tx, "files", []byte(id))
			if err != nil || item.KeyID != keyID || !strings.HasPrefix(item.MIME, "image/") && !(m.Kind == "text" && chatDocument(item.MIME)) || item.Size > 2<<20 {
				return ErrInvalid
			}
			total += item.Size
		}
		if total > 2800000 {
			return fmt.Errorf("%w: ảnh tham chiếu quá lớn", ErrInvalid)
		}
	}
	if m.Kind == "image" && action == "edit" && len(refs) == 0 {
		return ErrInvalid
	}
	return nil
}

func museUsage(tx *bolt.Tx, a MuseAccount, day string) (MuseUsage, error) {
	u := MuseUsage{MuseAccount: a, Day: day}
	if b := tx.Bucket([]byte("muse_usage")); b != nil {
		var old MuseUsage
		if data := b.Get([]byte(a.ID)); data != nil {
			if err := json.Unmarshal(data, &old); err != nil {
				return u, err
			}
			if old.Day == day {
				u.Used = old.Used
			}
		}
	}
	if b := tx.Bucket([]byte("muse_policy")); b != nil {
		if data := b.Get(key(a.KeyID, a.ID)); data != nil {
			if err := json.Unmarshal(data, &u.MusePolicy); err != nil {
				return u, err
			}
		}
	}
	return u, nil
}

func (s *Store) SetMusePolicy(account string, policy MusePolicy) error {
	for _, m := range s.MuseSnapshot() {
		if m.ID != account {
			continue
		}
		if policy.Limit < 0 || policy.Limit > m.Daily {
			return ErrInvalid
		}
		return s.db.Update(func(tx *bolt.Tx) error {
			if _, err := tx.CreateBucketIfNotExists([]byte("muse_policy")); err != nil {
				return err
			}
			return save(tx, "muse_policy", key(m.KeyID, m.ID), policy)
		})
	}
	return ErrNotFound
}
func (s *Store) MuseReport() ([]MuseUsage, error) {
	result := []MuseUsage{}
	err := s.db.View(func(tx *bolt.Tx) error {
		busy := make(map[string]bool)
		if err := tx.Bucket([]byte("jobs")).ForEach(func(_, raw []byte) error {
			var j struct {
				Status   string `json:"status"`
				Account  string `json:"upstream_auth_id"`
				Snapshot struct {
					Provider string `json:"provider"`
				} `json:"snapshot"`
			}
			if err := json.UnmarshalNoCopy(raw, &j); err != nil {
				return err
			}
			if j.Status == "running" && j.Snapshot.Provider == MuseProvider {
				busy[j.Account] = true
			}
			return nil
		}); err != nil {
			return err
		}
		day := time.Now().UTC().Format(time.DateOnly)
		for _, a := range s.MuseSnapshot() {
			u, err := museUsage(tx, a, day)
			if err != nil {
				return err
			}
			u.Running = busy[a.ID]
			result = append(result, u)
		}
		return nil
	})
	return result, err
}

// Reserve one daily attempt and a unique session in the same transaction as Claim.
// A restart can read the session but must never submit another turn.
func (s *Store) claimMuse(tx *bolt.Tx, j *Job, busy map[string]bool) (bool, error) {
	if j.Snapshot.Provider != MuseProvider {
		return true, nil
	}
	var best *MuseUsage
	day := time.Now().UTC().Format(time.DateOnly)
	for _, a := range s.MuseSnapshot() {
		if a.KeyID != j.KeyID || busy[a.ID] || (j.UpstreamAuthID != "" && j.UpstreamAuthID != a.ID) {
			continue
		}
		if j.Status == "resuming" {
			if j.UpstreamAuthID == a.ID && j.UpstreamJobID != "" {
				return true, nil
			}
			continue
		}
		u, err := museUsage(tx, a, day)
		if err != nil {
			return false, err
		}
		if !u.Paused && (u.Limit == 0 || u.Used < u.Limit) && u.Used < u.Daily && (best == nil || u.Used < best.Used) {
			best = &u
			if u.Used == 0 {
				break
			}
		}
	}
	if best == nil {
		return false, nil
	}
	if _, err := tx.CreateBucketIfNotExists([]byte("muse_usage")); err != nil {
		return false, err
	}
	best.Used++
	j.UpstreamAuthID = best.ID
	if j.UpstreamJobID == "" {
		j.UpstreamJobID = uuid.NewString()
	}
	if j.Thread != "" {
		r, err := threadFor(tx, j.KeyID, j.Thread)
		if err != nil {
			return false, err
		}
		if r.Account != "" && r.Account != best.ID {
			return false, ErrConflict
		}
		if r.Account == "" {
			r.Account = best.ID
			r.Version++
			if err := save(tx, conversations, key(j.KeyID, r.ID), r); err != nil {
				return false, err
			}
		}
	}
	j.MuseNewTurn = true
	return true, save(tx, "muse_usage", []byte(best.ID), best)
}

func jobTimeout(j Job) time.Duration {
	if j.Snapshot.Provider == MuseProvider && j.Kind == "video" {
		if j.Snapshot.UpstreamModel == "muse-http-video" {
			return 15 * time.Minute
		}
		return 30 * time.Minute
	}
	return tenantExecutionTimeout
}
