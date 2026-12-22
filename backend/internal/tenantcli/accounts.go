package tenantcli

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

// AccountModelChoice comes from a CLI model already verified by the management route.
// Kind is assigned by the administrator; discovering a model never implies media support.
type AccountModelChoice struct {
	Kind          string `json:"kind"`
	UpstreamModel string `json:"upstream_model"`
	Provider      string `json:"provider"`
	PriceCredits  int64  `json:"price_credits"`
}

type AccountCreateRequest struct {
	Name              string               `json:"name"`
	AppName           string               `json:"app_name"`
	Notes             string               `json:"notes"`
	MonthlyLimit      int64                `json:"monthly_limit"`
	RequestsPerMinute int64                `json:"requests_per_minute"`
	Models            []AccountModelChoice `json:"models"`
}

type AccountCreated struct {
	User   User    `json:"user"`
	Key    APIKey  `json:"key"`
	APIKey string  `json:"api_key"`
	Models []Model `json:"models"`
}

func catalogAlias(kind, upstream string) string {
	var b strings.Builder
	b.WriteString("cli-")
	b.WriteString(kind)
	b.WriteByte('-')
	lastDash := false
	for _, r := range strings.ToLower(upstream) {
		valid := r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
		if valid {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 62 {
			break
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// CreateAccount commits the customer, a scoped API key, model grants and
// per-kind defaults together. Invalid model settings roll back everything.
func (s *Store) CreateAccount(req AccountCreateRequest) (AccountCreated, error) {
	req.Name, req.AppName, req.Notes = strings.TrimSpace(req.Name), strings.TrimSpace(req.AppName), strings.TrimSpace(req.Notes)
	if req.Name == "" || len(req.Name) > 100 || len(req.AppName) > 120 || len(req.Notes) > 1000 || req.MonthlyLimit < 0 || req.RequestsPerMinute < 1 || req.RequestsPerMinute > 10000 || len(req.Models) == 0 || len(req.Models) > 4 {
		return AccountCreated{}, ErrInvalid
	}
	used := map[string]bool{}
	candidates := make([]Model, 0, len(req.Models))
	for _, choice := range req.Models {
		if choice.Kind != "text" && choice.Kind != "image" && choice.Kind != "video" && choice.Kind != "voice" || used[choice.Kind] || choice.UpstreamModel == "" || len(choice.UpstreamModel) > 200 || choice.Provider == "" || len(choice.Provider) > 100 || choice.PriceCredits < 0 || choice.PriceCredits > 1000000000 {
			return AccountCreated{}, ErrInvalid
		}
		used[choice.Kind] = true
		modelID := catalogAlias(choice.Kind, choice.UpstreamModel)
		m := Model{ID: modelID, Label: choice.UpstreamModel, Kind: choice.Kind, UpstreamModel: choice.UpstreamModel, Provider: choice.Provider, PoolID: modelID, MaxConcurrent: 1, PriceCredits: choice.PriceCredits, PricingUnit: "request", MaxUnits: 1, Enabled: true, InputMIMEs: []string{}}
		if m.Provider == MuseProvider && m.Kind == "video" {
			m.MaxConcurrent = 3
		}
		if !validModel(m) {
			return AccountCreated{}, ErrInvalid
		}
		candidates = append(candidates, m)
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return AccountCreated{}, err
	}
	secret := "agw_" + hex.EncodeToString(raw[:])
	now := timestamp()
	user := User{ID: id(), Name: req.Name, AppName: req.AppName, Notes: req.Notes, Status: "active", MonthlyLimit: req.MonthlyLimit, CreatedAt: now, UpdatedAt: now}
	k := APIKey{ID: id(), UserID: user.ID, Hash: hashed(secret), Prefix: secret[:8], Status: "active", MonthlyLimit: req.MonthlyLimit, RequestsPerMinute: req.RequestsPerMinute, Scoped: true, Name: "Khóa chính"}
	result := AccountCreated{User: user, Key: k, Models: make([]Model, 0, len(candidates))}
	err := s.db.Update(func(tx *bolt.Tx) error {
		// Read-only validation precedes all writes in the single transaction.
		existing := make([]Model, 0, len(candidates))
		all, e := list[Model](tx, "models")
		if e != nil {
			return e
		}
		for _, m := range candidates {
			if old, e := load[Model](tx, "models", []byte(m.ID)); e == nil {
				if !old.Enabled || old.Kind != m.Kind || old.UpstreamModel != m.UpstreamModel || old.Provider != m.Provider {
					return ErrConflict
				}
				existing = append(existing, old)
			} else if e == ErrNotFound {
				if e := s.pluginModelGuard(tx, m); e != nil {
					return e
				}
				for _, other := range all {
					if other.ID != m.ID && other.PoolID == m.PoolID && other.MaxConcurrent != m.MaxConcurrent {
						return ErrConflict
					}
				}
				existing = append(existing, m)
			} else {
				return e
			}
		}
		if err := save(tx, "users", []byte(user.ID), user); err != nil {
			return err
		}
		if err := s.saveIssuedKey(tx, k, secret); err != nil {
			return err
		}
		for _, m := range existing {
			if err := save(tx, "models", []byte(m.ID), m); err != nil {
				return err
			}
			if err := save(tx, "key_grants", key(k.ID, m.ID), KeyGrant{KeyID: k.ID, RouteID: m.ID, Enabled: true}); err != nil {
				return err
			}
			if err := save(tx, "grants", key(user.ID, m.ID), Grant{UserID: user.ID, RouteID: m.ID, Enabled: true}); err != nil {
				return err
			}
			// A route may already exist for another tenant with a different price.
			// Keep this customer's chosen price without mutating other customers.
			for _, choice := range req.Models {
				if choice.Kind == m.Kind {
					if err := save(tx, "prices", key(user.ID, m.ID), Price{UserID: user.ID, RouteID: m.ID, UnitPrice: choice.PriceCredits}); err != nil {
						return err
					}
					break
				}
			}
			if err := save(tx, "key_defaults", key(k.ID, m.Kind), KeyDefault{KeyID: k.ID, Kind: m.Kind, RouteID: m.ID}); err != nil {
				return err
			}
			if err := save(tx, "defaults", key(user.ID, m.Kind), Default{UserID: user.ID, Kind: m.Kind, RouteID: m.ID}); err != nil {
				return err
			}
			result.Models = append(result.Models, m)
		}
		return nil
	})
	if err != nil {
		return AccountCreated{}, err
	}
	result.APIKey = secret
	result.Key.Hash = ""
	return result, nil
}

type TaskFilter struct {
	Order  string
	UserID string
	KeyID  string
	Kind   string
	Status string
	Query  string
	Limit  int
	Offset int
}
type TaskSummary struct {
	Total           int            `json:"total"`
	Queued          int            `json:"queued"`
	Running         int            `json:"running"`
	Completed       int            `json:"completed"`
	Failed          int            `json:"failed"`
	Unknown         int            `json:"unknown"`
	ChargedCredits  int64          `json:"charged_credits"`
	ReservedCredits int64          `json:"reserved_credits"`
	ByKind          map[string]int `json:"by_kind"`
}

func (s *Store) TaskOverview(userID string) (TaskSummary, error) {
	out := TaskSummary{ByKind: map[string]int{"text": 0, "image": 0, "video": 0, "voice": 0}}
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("jobs")).ForEach(func(_, value []byte) error {
			var j Job
			if e := json.Unmarshal(value, &j); e != nil {
				return e
			}
			if j.ArchiveExpired || userID != "" && j.UserID != userID {
				return nil
			}
			out.Total++
			out.ByKind[j.Kind]++
			switch j.Status {
			case "queued":
				out.Queued++
				out.ReservedCredits += j.Reserved
			case "running":
				out.Running++
				out.ReservedCredits += j.Reserved
			case "completed":
				out.Completed++
				out.ChargedCredits += j.Charged
			case "failed", "cancelled":
				out.Failed++
			case "unknown", "resuming":
				out.Unknown++
				out.ReservedCredits += j.Reserved
			case "settled_no_result":
				out.Failed++
				out.ChargedCredits += j.Charged
			}
			return nil
		})
	})
	return out, err
}
func (s *Store) QueryTasks(filter TaskFilter) ([]Job, int, error) {
	if (filter.Order != "" && filter.Order != "asc" && filter.Order != "desc") || filter.Limit < 1 || filter.Limit > 100 || filter.Offset < 0 || filter.Offset > 1000000 {
		return nil, 0, ErrInvalid
	}
	jobs := []Job{}
	query := strings.ToLower(strings.TrimSpace(filter.Query))
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("jobs")).ForEach(func(_, value []byte) error {
			var j Job
			if err := json.Unmarshal(value, &j); err != nil {
				return err
			}
			if j.ArchiveExpired || filter.UserID != "" && j.UserID != filter.UserID || filter.KeyID != "" && j.KeyID != filter.KeyID || filter.Kind != "" && j.Kind != filter.Kind || filter.Status != "" && j.Status != filter.Status {
				return nil
			}
			if query != "" && !strings.Contains(strings.ToLower(j.ID), query) && !strings.Contains(strings.ToLower(j.ModelID), query) && !strings.Contains(strings.ToLower(j.Snapshot.Provider), query) && !strings.Contains(strings.ToLower(j.UpstreamJobID), query) {
				return nil
			}
			// Lists carry metadata only. Full content is loaded by GetJob.
			j.Input, j.Output, j.Dispatches = nil, nil, nil
			jobs = append(jobs, j)
			return nil
		})
	})
	if err != nil {
		return nil, 0, err
	}
	sort.Slice(jobs, func(i, j int) bool {
		left, _ := time.Parse(time.RFC3339Nano, jobs[i].CreatedAt)
		right, _ := time.Parse(time.RFC3339Nano, jobs[j].CreatedAt)
		if left.Equal(right) {
			if filter.Order == "asc" {
				return jobs[i].ID < jobs[j].ID
			}
			return jobs[i].ID > jobs[j].ID
		}
		if filter.Order == "asc" {
			return left.Before(right)
		}
		return left.After(right)
	})
	total := len(jobs)
	if filter.Offset >= total {
		return []Job{}, total, nil
	}
	end := filter.Offset + filter.Limit
	if end > total {
		end = total
	}
	return jobs[filter.Offset:end], total, nil
}

func (s *Store) RecentTasks(userID string, limit int) ([]Job, error) {
	items, _, err := s.QueryTasks(TaskFilter{UserID: userID, Limit: limit, Offset: 0})
	return items, err
}

func (s *Store) CustomerExists(userID string) (bool, error) {
	var exists bool
	err := s.db.View(func(tx *bolt.Tx) error {
		_, e := load[User](tx, "users", []byte(userID))
		if e == ErrNotFound {
			return nil
		}
		exists = e == nil
		return e
	})
	return exists, err
}
