package tenantcli

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

var (
	ErrUnauthorized    = errors.New("API Key không hợp lệ")
	ErrForbidden       = errors.New("Không được cấp quyền model")
	ErrInvalid         = errors.New("Dữ liệu không hợp lệ")
	ErrNotFound        = errors.New("Không tìm thấy tài nguyên")
	ErrQuota           = errors.New("Vượt hạn mức")
	ErrStorageCapacity = errors.New("Kho tác vụ đã đạt giới hạn 7 GB; hãy chờ hoàn tất hoặc đối soát tác vụ đang giữ dữ liệu")
	ErrConflict        = errors.New("Xung đột dữ liệu")
)

type User struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	AppName      string `json:"app_name,omitempty"`
	Notes        string `json:"notes,omitempty"`
	Status       string `json:"status"`
	MonthlyLimit int64  `json:"monthly_limit"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}
type APIKey struct {
	ID                string `json:"id"`
	UserID            string `json:"user_id"`
	Hash              string `json:"hash"`
	Prefix            string `json:"prefix"`
	Status            string `json:"status"`
	MonthlyLimit      int64  `json:"monthly_limit"`
	RequestsPerMinute int64  `json:"requests_per_minute"`
	Scoped            bool   `json:"scoped,omitempty"`
	Name              string `json:"name,omitempty"`
	ExpiresAt         string `json:"expires_at,omitempty"`
}
type Model struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Kind          string   `json:"kind"`
	UpstreamModel string   `json:"upstream_model"`
	Provider      string   `json:"provider"`
	PoolID        string   `json:"pool_id"`
	MaxConcurrent int64    `json:"max_concurrent"`
	PriceCredits  int64    `json:"price_credits"`
	PricingUnit   string   `json:"pricing_unit"`
	MaxUnits      int64    `json:"max_units"`
	Enabled       bool     `json:"enabled"`
	InputMIMEs    []string `json:"input_mimes"`
}
type Grant struct {
	UserID  string `json:"user_id"`
	RouteID string `json:"route_id"`
	Enabled bool   `json:"enabled"`
}
type Default struct {
	UserID  string `json:"user_id"`
	Kind    string `json:"kind"`
	RouteID string `json:"route_id"`
}
type Price struct {
	UserID    string `json:"user_id"`
	RouteID   string `json:"route_id"`
	UnitPrice int64  `json:"unit_price"`
}
type Job struct {
	Thread         string          `json:"thread,omitempty"`
	Brief          string          `json:"brief,omitempty"`
	MuseTurn       int             `json:"muse_turn,omitempty"`
	EmployeeID     string          `json:"employee_id,omitempty"`
	Project        string          `json:"project,omitempty"`
	MuseNewTurn    bool            `json:"-"`
	ArchiveExpired bool            `json:"archive_expired,omitempty"`
	Dispatches     []Dispatch      `json:"dispatches,omitempty"`
	ID             string          `json:"id"`
	UserID         string          `json:"user_id"`
	KeyID          string          `json:"key_id"`
	ModelID        string          `json:"model"`
	Kind           string          `json:"type"`
	Action         string          `json:"action"`
	PoolID         string          `json:"pool_id"`
	Status         string          `json:"status"`
	Idempotency    string          `json:"idempotency"`
	PayloadHash    string          `json:"hash"`
	Input          json.RawMessage `json:"input"`
	InputBlobBytes int64           `json:"input_blob_bytes,omitempty"`
	Output         json.RawMessage `json:"output,omitempty"`
	Error          string          `json:"error,omitempty"`
	Snapshot       Model           `json:"snapshot"`
	Reserved       int64           `json:"reserved_credits"`
	Charged        int64           `json:"charged_credits"`
	BilledUnits    int64           `json:"billed_units"`
	UnitPrice      int64           `json:"unit_price"`
	PriceUnit      string          `json:"pricing_unit"`
	MaxUnits       int64           `json:"max_units"`
	UpstreamJobID  string          `json:"upstream_job_id,omitempty"`
	UpstreamAuthID string          `json:"upstream_auth_id,omitempty"`
	CreatedAt      string          `json:"created_at"`
	UpdatedAt      string          `json:"updated_at"`
	Timeline       []JobTransition `json:"timeline,omitempty"`
}
type JobTransition struct {
	At     string `json:"at"`
	Status string `json:"status"`
}

func transition(j *Job, status string) {
	if len(j.Timeline) > 0 && j.Timeline[len(j.Timeline)-1].Status == status {
		return
	}
	// Explicit transitions are durable evidence, never fabricated progress percentages.
	if len(j.Timeline) >= 64 {
		j.Timeline = j.Timeline[1:]
	}
	j.Timeline = append(j.Timeline, JobTransition{At: timestamp(), Status: status})
}

type Identity struct {
	User User
	Key  APIKey
}

func voiceAudioFormats(provider string) []string {
	switch provider {
	case "gemini", "google":
		return []string{"wav"}
	case "xai":
		return []string{"mp3", "wav"}
	default:
		return nil
	}
}

type Store struct {
	museMu       sync.RWMutex
	museAccounts []MuseAccount
	// ValidateJobInput can apply provider-specific policy before quota reservation.
	// Set it before accepting requests.
	ValidateJobInput func(Model, string, map[string]json.RawMessage) error
	db               *bolt.DB
	path             string
	keyVault         cipher.AEAD
	mediaMu          sync.Mutex
}

var bucketNames = []string{"users", "keys", "models", "grants", "defaults", "prices", "jobs", "idempotency", "plugins", "files", "billing", "key_grants", "key_defaults", "request_logs", keySecretsBucket, chatInputsBucket}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second * 2})
	if err != nil {
		return nil, err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range bucketNames {
			if _, err := tx.CreateBucketIfNotExists([]byte(name)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	vault, err := openKeyVault(db, path)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db, path: path, keyVault: vault}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func id() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func hashed(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
func timestamp() string      { return time.Now().UTC().Format(time.RFC3339Nano) }
func key(a, b string) []byte { return []byte(a + "\x00" + b) }
func save(tx *bolt.Tx, b string, k []byte, v any) error {
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return tx.Bucket([]byte(b)).Put(k, raw)
}
func load[T any](tx *bolt.Tx, b string, k []byte) (T, error) {
	var out T
	raw := tx.Bucket([]byte(b)).Get(k)
	if raw == nil {
		return out, ErrNotFound
	}
	e := json.Unmarshal(raw, &out)
	return out, e
}
func list[T any](tx *bolt.Tx, b string) ([]T, error) {
	out := []T{}
	err := tx.Bucket([]byte(b)).ForEach(func(k, v []byte) error {
		var item T
		if e := json.Unmarshal(v, &item); e != nil {
			return e
		}
		out = append(out, item)
		return nil
	})
	return out, err
}
func (s *Store) Users() ([]User, error) {
	var out []User
	err := s.db.View(func(tx *bolt.Tx) error { var e error; out, e = list[User](tx, "users"); return e })
	return out, err
}
func (s *Store) CreateUser(name string, limit int64, details ...string) (User, error) {
	u := User{ID: id(), Name: strings.TrimSpace(name), Status: "active", MonthlyLimit: limit, CreatedAt: timestamp(), UpdatedAt: timestamp()}
	if len(details) > 0 {
		u.AppName = strings.TrimSpace(details[0])
	}
	if len(details) > 1 {
		u.Notes = strings.TrimSpace(details[1])
	}
	if u.Name == "" || len(u.Name) > 100 || len(u.AppName) > 120 || len(u.Notes) > 1000 || limit < 0 {
		return User{}, ErrInvalid
	}
	e := s.db.Update(func(tx *bolt.Tx) error { return save(tx, "users", []byte(u.ID), u) })
	return u, e
}
func (s *Store) UpdateUser(userID, name, appName, notes string) error {
	name, appName, notes = strings.TrimSpace(name), strings.TrimSpace(appName), strings.TrimSpace(notes)
	if name == "" || len(name) > 100 || len(appName) > 120 || len(notes) > 1000 {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		u, err := load[User](tx, "users", []byte(userID))
		if err != nil {
			return err
		}
		if u.Status == "deleted" {
			return ErrConflict
		}
		u.Name, u.AppName, u.Notes, u.UpdatedAt = name, appName, notes, timestamp()
		return save(tx, "users", []byte(userID), u)
	})
}
func (s *Store) SetUserStatus(userID, status string) error {
	if status != "active" && status != "disabled" {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		u, e := load[User](tx, "users", []byte(userID))
		if e != nil {
			return e
		}
		if u.Status == "deleted" {
			return ErrConflict
		}
		u.Status = status
		if e := save(tx, "users", []byte(userID), u); e != nil {
			return e
		}
		if status == "disabled" {
			return releaseQueued(tx, userID, "", "", "User disabled before upstream submission")
		}
		return nil
	})
}
func (s *Store) IssueKey(userID string, limit int64, rate int64) (APIKey, string, error) {
	if limit < 0 || rate < 1 || rate > 10000 {
		return APIKey{}, "", ErrInvalid
	}
	var raw [32]byte
	if _, e := rand.Read(raw[:]); e != nil {
		return APIKey{}, "", e
	}
	secret := "agw_" + hex.EncodeToString(raw[:])
	k := APIKey{ID: id(), UserID: userID, Hash: hashed(secret), Prefix: secret[:8], Status: "active", MonthlyLimit: limit, RequestsPerMinute: rate}
	e := s.db.Update(func(tx *bolt.Tx) error {
		user, e := load[User](tx, "users", []byte(userID))
		if e != nil {
			return e
		}
		if user.Status != "active" {
			return ErrForbidden
		}
		return s.saveIssuedKey(tx, k, secret)
	})
	return k, secret, e
}
func (s *Store) Keys() ([]APIKey, error) {
	var out []APIKey
	e := s.db.View(func(tx *bolt.Tx) error { var err error; out, err = list[APIKey](tx, "keys"); return err })
	for i := range out {
		out[i].Hash = ""
	}
	return out, e
}
func (s *Store) RevokeKey(keyID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		k, e := load[APIKey](tx, "keys", []byte(keyID))
		if e != nil {
			return e
		}
		k.Status = "revoked"
		if e := save(tx, "keys", []byte(keyID), k); e != nil {
			return e
		}
		return releaseQueued(tx, "", keyID, "", "API Key revoked before upstream submission")
	})
}
func (s *Store) Authenticate(secret string) (*Identity, error) {
	if !strings.HasPrefix(secret, "agw_") || len(secret) > 128 {
		return nil, ErrUnauthorized
	}
	digest := hashed(secret)
	var found *Identity
	e := s.db.View(func(tx *bolt.Tx) error {
		keys, err := list[APIKey](tx, "keys")
		if err != nil {
			return err
		}
		for _, k := range keys {
			if subtle.ConstantTimeCompare([]byte(k.Hash), []byte(digest)) == 1 {
				u, e := load[User](tx, "users", []byte(k.UserID))
				if e != nil || u.Status != "active" || !keyActive(k) {
					return ErrUnauthorized
				}
				found = &Identity{User: u, Key: k}
				return nil
			}
		}
		return ErrUnauthorized
	})
	return found, e
}

// HasIssuedKey recognizes a tenant-issued credential even after it was revoked.
// Unknown credentials are left to the existing CLI authentication pipeline,
// which may legitimately contain a historical key with the same prefix.
func (s *Store) HasIssuedKey(secret string) bool {
	if secret == "" || len(secret) > 128 {
		return false
	}
	digest := hashed(secret)
	known := false
	_ = s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("keys")).ForEach(func(_, data []byte) error {
			var entry APIKey
			if err := json.Unmarshal(data, &entry); err != nil {
				return err
			}
			if subtle.ConstantTimeCompare([]byte(entry.Hash), []byte(digest)) == 1 {
				known = true
			}
			return nil
		})
	})
	return known
}
func (s *Store) Models() ([]Model, error) {
	var out []Model
	e := s.db.View(func(tx *bolt.Tx) error { var err error; out, err = list[Model](tx, "models"); return err })
	return out, e
}
func validSlug(v string) bool {
	if len(v) < 2 || len(v) > 64 || v[0] < 'a' || v[0] > 'z' {
		return false
	}
	for _, r := range v {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}
func validModel(m Model) bool {
	if !validSlug(m.ID) || !validSlug(m.PoolID) || m.Label == "" || m.Provider == "" || m.UpstreamModel == "" || m.MaxConcurrent < 1 || m.MaxConcurrent > 128 || m.PriceCredits < 0 || m.PriceCredits > 1000000000 || m.MaxUnits < 1 || m.MaxUnits > 1000000 {
		return false
	}
	if m.Kind != "text" && m.Kind != "image" && m.Kind != "video" && m.Kind != "voice" {
		return false
	}
	switch m.PricingUnit {
	case "request":
		return m.MaxUnits == 1
	case "k_tokens":
		return m.Kind == "text"
	case "image":
		return m.Kind == "image"
	case "video_second":
		return m.Kind == "video"
	default:
		return false
	}
}
func (s *Store) UpsertModel(m Model) error {
	if !validModel(m) {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		if old, e := load[Model](tx, "models", []byte(m.ID)); e == nil && old.Kind != m.Kind {
			return ErrConflict
		}
		if e := s.pluginModelGuard(tx, m); e != nil {
			return e
		}
		models, e := list[Model](tx, "models")
		if e != nil {
			return e
		}
		for _, other := range models {
			if other.ID != m.ID && other.PoolID == m.PoolID && other.MaxConcurrent != m.MaxConcurrent {
				return ErrConflict
			}
		}
		if e := save(tx, "models", []byte(m.ID), m); e != nil {
			return e
		}
		if !m.Enabled {
			return releaseQueued(tx, "", "", m.ID, "Model disabled before upstream submission")
		}
		return nil
	})
}
func (s *Store) Grants() ([]Grant, error) {
	var out []Grant
	e := s.db.View(func(tx *bolt.Tx) error { var err error; out, err = list[Grant](tx, "grants"); return err })
	return out, e
}
func (s *Store) Grant(userID, modelID string, enabled bool) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if _, e := load[User](tx, "users", []byte(userID)); e != nil {
			return e
		}
		if _, e := load[Model](tx, "models", []byte(modelID)); e != nil {
			return e
		}
		if e := save(tx, "grants", key(userID, modelID), Grant{userID, modelID, enabled}); e != nil {
			return e
		}
		if !enabled {
			return releaseQueued(tx, userID, "", modelID, "Model grant revoked before upstream submission")
		}
		return nil
	})
}
func (s *Store) Allowed(userID string) ([]Model, error) {
	allowed := []Model{}
	e := s.db.View(func(tx *bolt.Tx) error {
		models, err := list[Model](tx, "models")
		if err != nil {
			return err
		}
		for _, m := range models {
			g, e := load[Grant](tx, "grants", key(userID, m.ID))
			if e == nil && g.Enabled && m.Enabled {
				allowed = append(allowed, m)
			}
		}
		return nil
	})
	return allowed, e
}
func (s *Store) Defaults() ([]Default, error) {
	var out []Default
	e := s.db.View(func(tx *bolt.Tx) error { var err error; out, err = list[Default](tx, "defaults"); return err })
	return out, e
}
func (s *Store) SetDefault(userID, kind, modelID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		g, e := load[Grant](tx, "grants", key(userID, modelID))
		if e != nil || !g.Enabled {
			return ErrForbidden
		}
		m, e := load[Model](tx, "models", []byte(modelID))
		if e != nil || !m.Enabled || m.Kind != kind {
			return ErrForbidden
		}
		return save(tx, "defaults", key(userID, kind), Default{userID, kind, modelID})
	})
}
func (s *Store) DefaultModel(userID, kind string) (Model, error) {
	var model Model
	e := s.db.View(func(tx *bolt.Tx) error {
		d, e := load[Default](tx, "defaults", key(userID, kind))
		if e != nil {
			return ErrForbidden
		}
		grant, e := load[Grant](tx, "grants", key(userID, d.RouteID))
		if e != nil || !grant.Enabled {
			return ErrForbidden
		}
		model, e = load[Model](tx, "models", []byte(d.RouteID))
		if e != nil || !model.Enabled || model.Kind != kind {
			return ErrForbidden
		}
		return nil
	})
	return model, e
}
func (s *Store) Prices() ([]Price, error) {
	var out []Price
	e := s.db.View(func(tx *bolt.Tx) error { var err error; out, err = list[Price](tx, "prices"); return err })
	return out, e
}
func (s *Store) SetPrice(userID, modelID string, price *int64) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if _, e := load[User](tx, "users", []byte(userID)); e != nil {
			return e
		}
		m, e := load[Model](tx, "models", []byte(modelID))
		if e != nil {
			return e
		}
		if price == nil {
			return tx.Bucket([]byte("prices")).Delete(key(userID, modelID))
		}
		if *price < 0 || *price > 1000000000 {
			return ErrInvalid
		}
		m.PriceCredits = *price
		if !validModel(m) {
			return ErrInvalid
		}
		return save(tx, "prices", key(userID, modelID), Price{userID, modelID, *price})
	})
}
func (s *Store) Jobs(userID string) ([]Job, error) {
	jobs := []Job{}
	e := s.db.View(func(tx *bolt.Tx) error { var err error; jobs, err = list[Job](tx, "jobs"); return err })
	if e != nil {
		return nil, e
	}
	out := []Job{}
	for _, j := range jobs {
		if !j.ArchiveExpired && (userID == "" || j.UserID == userID) {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	if len(out) > 500 {
		out = out[:500]
	}
	return out, nil
}
func (s *Store) GetJob(userID, jobID string) (Job, error) {
	return s.getJob(userID, "", jobID)
}

func (s *Store) GetJobForKey(userID, keyID, jobID string) (Job, error) {
	if userID == "" || keyID == "" {
		return Job{}, ErrNotFound
	}
	return s.getJob(userID, keyID, jobID)
}

func (s *Store) getJob(userID, keyID, jobID string) (Job, error) {
	var job Job
	err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		job, err = load[Job](tx, "jobs", []byte(jobID))
		if err != nil {
			return err
		}
		if userID != "" && userID != job.UserID || keyID != "" && keyID != job.KeyID {
			return ErrNotFound
		}
		// Customer task polling only needs status and output.
		if keyID == "" && job.InputBlobBytes != 0 {
			return loadChatInput(tx, &job)
		}
		return nil
	})
	if err != nil {
		return Job{}, err
	}
	return job, nil
}

func (s *Store) JobsForKey(userID, keyID string) ([]Job, error) {
	out := []Job{}
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("jobs")).ForEach(func(_, value []byte) error {
			var job Job
			if err := json.Unmarshal(value, &job); err != nil {
				return err
			}
			if !job.ArchiveExpired && job.UserID == userID && job.KeyID == keyID {
				out = append(out, job)
			}
			return nil
		})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	if len(out) > 500 {
		out = out[:500]
	}
	return out, err
}
func credit(m Model, units int64) int64 {
	if m.PricingUnit == "k_tokens" {
		return ((units + 999) / 1000) * m.PriceCredits
	}
	return units * m.PriceCredits
}
func (s *Store) Submit(identity *Identity, modelID, kind, action, requestKey string, input []byte) (Job, error) {
	return s.submitFor(identity, modelID, kind, action, requestKey, input, "")
}
func (s *Store) submitFor(identity *Identity, modelID, kind, action, requestKey string, input []byte, employee string) (Job, error) {
	return s.submitBound(identity, modelID, kind, action, requestKey, input, employee, nil)
}

// bind records the workflow link atomically with the job and credit reservation.
func (s *Store) submitBound(identity *Identity, modelID, kind, action, requestKey string, input []byte, employee string, bind func(*bolt.Tx, *Job) error) (Job, error) {
	if employee != "" && !validSlug(employee) {
		return Job{}, ErrInvalid
	}
	if len(requestKey) < 8 || len(requestKey) > 128 || len(input) == 0 {
		return Job{}, ErrInvalid
	}
	if kind == "text" {
		if len(input) > maxChatRequestBytes {
			return Job{}, errChatRequestTooLarge
		}
	} else if len(input) > defaultRequestBytes {
		return Job{}, ErrInvalid
	}
	if err := validateStoredRequest(input); err != nil {
		return Job{}, err
	}
	if kind == "image" {
		if action != "generate" && action != "edit" {
			return Job{}, ErrInvalid
		}
	} else if kind != "text" && kind != "video" && kind != "voice" || action != "generate" {
		return Job{}, ErrInvalid
	}
	payloadHash := hashed(modelID + "|" + kind + "|" + action + "|" + string(input))
	if employee != "" {
		payloadHash = hashed(employee + "|" + payloadHash)
	}
	var job Job
	e := s.db.Update(func(tx *bolt.Tx) error {
		// Re-check authorization inside the same transaction as reservation.
		// A revoked key or disabled user must not win a race against an in-flight POST.
		currentUser, userErr := load[User](tx, "users", []byte(identity.User.ID))
		currentKey, keyErr := load[APIKey](tx, "keys", []byte(identity.Key.ID))
		if userErr != nil || keyErr != nil || currentUser.Status != "active" ||
			!keyActive(currentKey) || currentKey.UserID != currentUser.ID {
			return ErrUnauthorized
		}
		oldID := tx.Bucket([]byte("idempotency")).Get(key(identity.Key.ID, requestKey))
		if oldID != nil {
			old, e := load[Job](tx, "jobs", oldID)
			if e != nil {
				return e
			}
			if old.PayloadHash != payloadHash {
				return ErrConflict
			}
			job = old
			return nil
		}
		m, e := load[Model](tx, routeBucket(currentKey), []byte(modelID))
		if e != nil || !m.Enabled || m.Kind != kind {
			return ErrForbidden
		}
		if !keyCanUse(tx, currentKey, modelID) {
			return ErrForbidden
		}
		var payload map[string]json.RawMessage
		if e = json.Unmarshal(input, &payload); e != nil {
			return ErrInvalid
		}
		if len(payload["prompt"]) == 0 && len(payload["messages"]) == 0 && (kind != "voice" || len(payload["input"]) == 0 && len(payload["text"]) == 0) {
			return ErrInvalid
		}
		var member Employee
		if employee != "" {
			member, input, e = employeePrompt(tx, currentKey.ID, employee, modelID, payload)
			if e != nil {
				return e
			}
		}
		if err := s.validateMuse(tx, m, currentKey.ID, action, payload); err != nil {
			return err
		}
		if kind == "voice" {
			var text string
			for _, field := range []string{"input", "text", "prompt"} {
				if raw := payload[field]; len(raw) > 0 {
					if json.Unmarshal(raw, &text) != nil {
						return ErrInvalid
					}
					if strings.TrimSpace(text) != "" {
						break
					}
				}
			}
			if len([]rune(strings.TrimSpace(text))) == 0 || len([]rune(text)) > 60000 {
				return ErrInvalid
			}
			if raw := payload["task"]; len(raw) > 0 {
				var task string
				if json.Unmarshal(raw, &task) != nil || task != "tts" {
					return fmt.Errorf("%w: tạo nhạc AI chưa có nhà cung cấp được xác minh", ErrInvalid)
				}
			}
			if raw := payload["response_format"]; len(raw) > 0 {
				var format string
				if json.Unmarshal(raw, &format) != nil {
					return ErrInvalid
				}
				formats := voiceAudioFormats(m.Provider)
				if !slices.Contains(formats, format) {
					return fmt.Errorf("%w: định dạng Voice TTS được hỗ trợ: %s", ErrInvalid, strings.Join(formats, ", "))
				}
			}
			canonical, err := json.Marshal(strings.TrimSpace(text))
			if err != nil {
				return ErrInvalid
			}
			payload["input"] = canonical
			input, err = json.Marshal(payload)
			if err != nil || len(input) > defaultRequestBytes {
				return ErrInvalid
			}
		}
		if kind == "text" {
			hasFile, changed, err := prepareChatAttachments(payload, m.Provider)
			if err != nil {
				return err
			}
			if !hasFile && len(input) > defaultRequestBytes {
				return errTextRequestTooLarge
			}
			if changed {
				input, err = json.Marshal(payload)
				if err != nil {
					return err
				}
				if len(input) > maxChatRequestBytes {
					return errChatRequestTooLarge
				}
			}
		}
		mediaSettings := settingsKind(m)
		if mediaSettings != noMediaSettings {
			if err := normalizeTenantMediaSettings(m, payload); err != nil {
				return err
			}
			input, e = json.Marshal(payload)
			if e != nil || len(input) > defaultRequestBytes {
				return ErrInvalid
			}
		}
		if s.ValidateJobInput != nil {
			if err := s.ValidateJobInput(m, currentKey.ID, payload); err != nil {
				return err
			}
		}
		if kind == "video" || kind == "voice" || action == "edit" {
			// Media references must be uploaded and scoped before reservation;
			// provider URLs and inline data would bypass ownership and size checks.
			for _, field := range []string{"images", "image", "image_url", "reference_images", "reference_image_urls", "input_reference", "mask", "videos", "files", "audios"} {
				if len(payload[field]) > 0 && string(payload[field]) != "null" {
					return ErrInvalid
				}
			}
			if action == "edit" && (len(payload["references"]) == 0 || string(payload["references"]) == "[]" || string(payload["references"]) == "null") {
				return ErrInvalid
			}
		}
		if raw := payload["references"]; len(raw) > 0 && string(raw) != "[]" && string(raw) != "null" {
			if kind == "text" && m.Provider != MuseProvider || kind == "voice" || kind == "image" && action != "edit" {
				return ErrInvalid
			}
			var refs []string
			limit := 20
			if mediaSettings == veoVideoSettings {
				limit = 1
			} else if kind == "video" {
				limit = 7
			}
			if json.Unmarshal(raw, &refs) != nil || len(refs) == 0 || len(refs) > limit {
				return ErrInvalid
			}
			var total int64
			for _, mediaID := range refs {
				item, err := load[Media](tx, "files", []byte(mediaID))
				if err != nil || item.UserID != currentUser.ID || item.KeyID != currentKey.ID ||
					!(kind == "text" && m.Provider == MuseProvider) && !strings.HasPrefix(item.MIME, "image/") {
					return ErrInvalid
				}
				if mediaSettings == veoVideoSettings && item.MIME != "image/png" && item.MIME != "image/jpeg" {
					return fmt.Errorf("%w: Veo chỉ hỗ trợ ảnh đầu vào PNG hoặc JPEG", ErrInvalid)
				}
				total += item.Size
				if total > MaxMediaReferenceBytes {
					return ErrInvalid
				}
			}
		}
		if p, e := load[Price](tx, "prices", key(identity.User.ID, modelID)); e == nil {
			m.PriceCredits = p.UnitPrice
		}
		reserved := credit(m, m.MaxUnits)
		if reserved > 1e12 {
			return ErrInvalid
		}
		usedU, usedK, usedMember := int64(0), int64(0), int64(0)
		var retainedBytes int64
		e = tx.Bucket([]byte("jobs")).ForEach(func(k, v []byte) error {
			var j Job
			if e := json.Unmarshal(v, &j); e != nil {
				return e
			}
			if !j.ArchiveExpired {
				retainedBytes += int64(len(v)) + j.InputBlobBytes
			}
			if j.UserID != identity.User.ID || !strings.HasPrefix(j.CreatedAt, time.Now().UTC().Format("2006-01")) {
				return nil
			}
			amount := int64(0)
			switch j.Status {
			case "queued", "resuming", "running", "unknown":
				amount = j.Reserved
			case "completed", "settled_no_result":
				amount = j.Charged
			}
			usedU += amount
			if j.KeyID == identity.Key.ID {
				usedK += amount
				if employee != "" && employee == j.EmployeeID {
					usedMember += amount
				}
			}
			return nil
		})
		if e != nil {
			return e
		}
		if currentUser.MonthlyLimit > 0 && usedU+reserved > currentUser.MonthlyLimit {
			return ErrQuota
		}
		if currentKey.MonthlyLimit > 0 && usedK+reserved > currentKey.MonthlyLimit {
			return ErrQuota
		}
		if member.Budget > 0 && usedMember+reserved > member.Budget {
			return ErrQuota
		}
		j := Job{EmployeeID: employee, Project: member.Project, ID: id(), UserID: identity.User.ID, KeyID: identity.Key.ID, ModelID: m.ID, Kind: kind, Action: action, PoolID: m.PoolID, Status: "queued", Idempotency: requestKey, PayloadHash: payloadHash, Input: input, Snapshot: m, Reserved: reserved, UnitPrice: m.PriceCredits, PriceUnit: m.PricingUnit, MaxUnits: m.MaxUnits, CreatedAt: timestamp(), UpdatedAt: timestamp()}
		if bind != nil {
			if e = bind(tx, &j); e != nil {
				return e
			}
		}
		if kind == "text" && len(input) > defaultRequestBytes {
			j.InputBlobBytes = int64(len(input))
			j.Input = nil
		}
		transition(&j, "queued")
		raw, err := json.Marshal(j)
		if err != nil {
			return err
		}
		if retainedBytes+int64(len(raw))+j.InputBlobBytes > TaskStorageLimit {
			return ErrStorageCapacity
		}
		if j.InputBlobBytes != 0 {
			if err := tx.Bucket([]byte(chatInputsBucket)).Put([]byte(j.ID), input); err != nil {
				return err
			}
		}
		if e = save(tx, "jobs", []byte(j.ID), j); e != nil {
			return e
		}
		if e = tx.Bucket([]byte("idempotency")).Put(key(identity.Key.ID, requestKey), []byte(j.ID)); e != nil {
			return e
		}
		if reserved > 0 {
			if e = event(tx, j, "reserved", reserved); e != nil {
				return e
			}
		}
		job = j
		return nil
	})
	return job, e
}
func (s *Store) Claim() (*Job, error) {
	var result *Job
	e := s.db.Update(func(tx *bolt.Tx) error {
		type candidate struct {
			raw       []byte
			createdAt string
		}
		var candidates []candidate
		active := map[string]int{}
		busy := map[string]bool{}
		// Parse only scheduling fields while scanning. The values are borrowed
		// from Bolt for this transaction and decoded in full only when considered.
		err := tx.Bucket([]byte("jobs")).ForEach(func(_, raw []byte) error {
			var job struct {
				Snapshot struct {
					Provider string `json:"provider"`
				} `json:"snapshot"`
				PoolID         string `json:"pool_id"`
				Status         string `json:"status"`
				Kind           string `json:"type"`
				UpstreamJobID  string `json:"upstream_job_id"`
				UpstreamAuthID string `json:"upstream_auth_id"`
				CreatedAt      string `json:"created_at"`
			}
			if err := json.UnmarshalNoCopy(raw, &job); err != nil {
				return err
			}
			if job.Status == "running" {
				active[job.PoolID]++
				if job.Snapshot.Provider == MuseProvider {
					busy[job.UpstreamAuthID] = true
				}
			}
			// Resume known video receipts and direct Muse sessions by reading only.
			if job.Status == "queued" || (job.Status == "resuming" && (job.Kind == "video" || job.Snapshot.Provider == MuseProvider) && job.UpstreamJobID != "" && job.UpstreamAuthID != "") {
				candidates = append(candidates, candidate{raw: raw, createdAt: job.CreatedAt})
			}
			return nil
		})
		if err != nil {
			return err
		}
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].createdAt < candidates[j].createdAt })
		// A stalled key can have many queued jobs. Inspect its account pool once
		// per transaction, but always check pinned recovery sessions separately.
		stalled := make(map[string]bool)
		for _, candidate := range candidates {
			var j Job
			if err := json.Unmarshal(candidate.raw, &j); err != nil {
				return err
			}
			freshMuse := j.Snapshot.Provider == MuseProvider && j.Status == "queued" && j.UpstreamAuthID == ""
			if freshMuse && stalled[j.KeyID] {
				continue
			}
			u, e := load[User](tx, "users", []byte(j.UserID))
			if e != nil || u.Status != "active" {
				continue
			}
			k, e := load[APIKey](tx, "keys", []byte(j.KeyID))
			if e != nil || !keyActive(k) {
				continue
			}
			m, e := load[Model](tx, routeBucket(k), []byte(j.ModelID))
			if e != nil || !m.Enabled {
				continue
			}
			if !keyCanUse(tx, k, j.ModelID) {
				continue
			}
			if active[j.PoolID] >= int(m.MaxConcurrent) {
				continue
			}
			ok, err := s.claimMuse(tx, &j, busy)
			if err != nil {
				return err
			}
			if !ok {
				if freshMuse {
					stalled[j.KeyID] = true
				}
				continue
			}
			j.Status = "running"
			transition(&j, "running")
			j.UpdatedAt = timestamp()
			if e = save(tx, "jobs", []byte(j.ID), j); e != nil {
				return e
			}
			if j.InputBlobBytes != 0 {
				if err := loadChatInput(tx, &j); err != nil {
					return err
				}
			}
			result = &j
			return nil
		}
		return nil
	})
	return result, e
}

func loadChatInput(tx *bolt.Tx, job *Job) error {
	raw := tx.Bucket([]byte(chatInputsBucket)).Get([]byte(job.ID))
	if int64(len(raw)) != job.InputBlobBytes {
		return errors.New("tenant chat input is missing or incomplete")
	}
	job.Input = append(json.RawMessage(nil), raw...)
	return nil
}

// SaveVideoReceipt commits the upstream ID and selected credential before the
// first poll. A crash after this point resumes by GET and never repeats POST.
func (s *Store) SaveVideoReceipt(jobID, upstreamID, authID string) error {
	if upstreamID == "" || authID == "" {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		j, err := load[Job](tx, "jobs", []byte(jobID))
		if err != nil {
			return err
		}
		if j.Status != "running" || j.Kind != "video" {
			return ErrConflict
		}
		if j.UpstreamJobID != "" && (j.UpstreamJobID != upstreamID || j.UpstreamAuthID != authID) {
			return ErrConflict
		}
		j.UpstreamJobID, j.UpstreamAuthID = upstreamID, authID
		j.UpdatedAt = timestamp()
		return save(tx, "jobs", []byte(jobID), j)
	})
}
func (s *Store) RequeueVideoReconcile(jobID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		j, err := load[Job](tx, "jobs", []byte(jobID))
		if err != nil {
			return err
		}
		if (j.Kind != "video" && j.Snapshot.Provider != MuseProvider) || j.Status != "unknown" || j.UpstreamJobID == "" || j.UpstreamAuthID == "" {
			return ErrConflict
		}
		j.Status = "resuming"
		j.UpdatedAt = timestamp()
		transition(&j, j.Status)
		return save(tx, "jobs", []byte(jobID), j)
	})
}
func (s *Store) Finish(jobID, status string, output json.RawMessage, units int64, upstreamID, errorMsg string) error {
	switch status {
	case "completed", "unknown", "failed", "cancelled":
	default:
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		j, e := load[Job](tx, "jobs", []byte(jobID))
		if e != nil {
			return e
		}
		if j.Status != "running" && j.Status != "resuming" {
			return ErrConflict
		}
		j.Status = status
		j.Output = redactStoredJSON(output)
		j.Error = errorMsg
		if j.Snapshot.Provider != MuseProvider {
			j.UpstreamJobID = upstreamID
		}
		j.UpdatedAt = timestamp()
		if status == "completed" {
			if units <= 0 || units > j.MaxUnits {
				j.Status = "unknown"
				j.Error = "Thiếu usage hoặc vượt max_units; cần đối soát."
			} else {
				j.Charged = credit(j.Snapshot, units)
				j.BilledUnits = units
			}
		}
		if j.Status != "unknown" {
			j.Reserved = 0
		}
		transition(&j, j.Status)
		if e = save(tx, "jobs", []byte(jobID), j); e != nil {
			return e
		}
		switch j.Status {
		case "completed":
			return event(tx, j, "settled", j.Charged)
		case "unknown":
			return event(tx, j, "pending", j.Reserved)
		case "failed", "cancelled":
			return event(tx, j, "released", 0)
		}
		return nil
	})
}
func (s *Store) RestoreInterrupted() error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("jobs")).ForEach(func(k, v []byte) error {
			var j Job
			if e := json.Unmarshal(v, &j); e != nil {
				return e
			}
			if j.Status != "running" {
				return nil
			}
			if j.UpstreamJobID != "" {
				j.Status = "resuming"
			} else {
				j.Status = "unknown"
				j.Error = "Mất phiên xử lý; không tự gửi lại POST."
			}
			j.UpdatedAt = timestamp()
			transition(&j, j.Status)
			return save(tx, "jobs", k, j)
		})
	})
}
