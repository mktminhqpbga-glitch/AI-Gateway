package tenantcli

import (
	"sort"
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

// TenantStats reports only values measured from the native tenant database.
// It is not a count of unrelated legacy CLI request traffic.
type TenantStats struct {
	Users              int            `json:"users"`
	ActiveUsers        int            `json:"active_users"`
	DisabledUsers      int            `json:"disabled_users"`
	Keys               int            `json:"keys"`
	ActiveKeys         int            `json:"active_keys"`
	Models             int            `json:"models"`
	ByKind             map[string]int `json:"by_kind"`
	JobsByKind         map[string]int `json:"jobs_by_kind"`
	JobStatuses        map[string]int `json:"job_statuses"`
	Jobs               int            `json:"jobs"`
	CreditCharged      int64          `json:"credit_charged"`
	CreditReserved     int64          `json:"credit_reserved"`
	ByProvider         map[string]int `json:"by_provider"`
	ByModel            map[string]int `json:"by_model"`
	ByCustomer         map[string]int `json:"by_customer"`
	RequestLogCount    int            `json:"request_log_count"`
	RequestSuccessful  int            `json:"request_successful"`
	RequestRejected    int            `json:"request_rejected"`
	RequestErrors      int            `json:"request_errors"`
	AverageLatencyMS   float64        `json:"average_latency_ms"`
	RequestSuccessRate float64        `json:"request_success_rate"`
	Scope              string         `json:"scope"`
	From               string         `json:"from,omitempty"`
	To                 string         `json:"to,omitempty"`
}

func (s *Store) Stats(from, to time.Time) (TenantStats, error) {
	result := TenantStats{ByKind: map[string]int{"text": 0, "image": 0, "video": 0, "voice": 0}, JobsByKind: map[string]int{"text": 0, "image": 0, "video": 0, "voice": 0}, JobStatuses: map[string]int{}, ByProvider: map[string]int{}, ByModel: map[string]int{}, ByCustomer: map[string]int{}, Scope: "native-tenant-only"}
	if !from.IsZero() {
		result.From = from.UTC().Format(time.RFC3339)
	}
	if !to.IsZero() {
		result.To = to.UTC().Format(time.RFC3339)
	}
	var summedLatency int64
	err := s.db.View(func(tx *bolt.Tx) error {
		users, e := list[User](tx, "users")
		if e != nil {
			return e
		}
		keys, e := list[APIKey](tx, "keys")
		if e != nil {
			return e
		}
		models, e := list[Model](tx, "models")
		if e != nil {
			return e
		}
		result.Users = len(users)
		result.Keys = len(keys)
		result.Models = len(models)
		for _, u := range users {
			if u.Status == "active" {
				result.ActiveUsers++
			} else if u.Status == "disabled" {
				result.DisabledUsers++
			}
		}
		for _, k := range keys {
			if keyActive(k) {
				result.ActiveKeys++
			}
		}
		for _, m := range models {
			result.ByKind[m.Kind]++
		}
		if err := tx.Bucket([]byte("jobs")).ForEach(func(_, value []byte) error {
			var j Job
			if e := json.Unmarshal(value, &j); e != nil {
				return e
			}
			at, e := time.Parse(time.RFC3339Nano, j.CreatedAt)
			if e != nil {
				return e
			}
			if !from.IsZero() && at.Before(from) {
				return nil
			}
			if !to.IsZero() && !at.Before(to) {
				return nil
			}
			result.Jobs++
			result.JobsByKind[j.Kind]++
			result.JobStatuses[j.Status]++
			result.ByProvider[j.Snapshot.Provider]++
			result.ByModel[j.ModelID]++
			result.ByCustomer[j.UserID]++
			if j.Status == "completed" || j.Status == "settled_no_result" {
				result.CreditCharged += j.Charged
			}
			if j.Status == "queued" || j.Status == "running" || j.Status == "unknown" || j.Status == "resuming" {
				result.CreditReserved += j.Reserved
			}
			return nil
		}); err != nil {
			return err
		}
		return tx.Bucket([]byte("request_logs")).ForEach(func(_, value []byte) error {
			var record RequestLog
			if e := json.Unmarshal(value, &record); e != nil {
				return e
			}
			at, e := time.Parse(time.RFC3339Nano, record.At)
			if e != nil {
				return e
			}
			if !from.IsZero() && at.Before(from) {
				return nil
			}
			if !to.IsZero() && !at.Before(to) {
				return nil
			}
			result.RequestLogCount++
			summedLatency += record.DurationMS
			if record.Status >= 200 && record.Status < 400 {
				result.RequestSuccessful++
			} else if record.Status == 401 || record.Status == 403 || record.Status == 404 || record.Status == 409 || record.Status == 429 {
				result.RequestRejected++
			} else if record.Status >= 400 {
				result.RequestErrors++
			}
			return nil
		})
	})
	if result.RequestLogCount > 0 {
		result.AverageLatencyMS = float64(summedLatency) / float64(result.RequestLogCount)
		result.RequestSuccessRate = float64(result.RequestSuccessful) * 100 / float64(result.RequestLogCount)
	}
	return result, err
}

// RequestLog contains only safe metadata. Never persist authorization headers, prompts or provider credentials.
type RequestLog struct {
	ID         string `json:"id"`
	At         string `json:"at"`
	UserID     string `json:"user_id,omitempty"`
	KeyID      string `json:"key_id,omitempty"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	Status     int    `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	JobID      string `json:"job_id,omitempty"`
	ModelID    string `json:"model_id,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
}

type RequestLogFilter struct {
	UserID     string
	KeyID      string
	Status     int
	ErrorsOnly bool
	From       time.Time
	To         time.Time
	Limit      int
	Offset     int
}

func (s *Store) FilterRequestLogs(filter RequestLogFilter) ([]RequestLog, int, error) {
	if filter.Limit < 1 || filter.Limit > 500 || filter.Offset < 0 || filter.Offset > 1000000 || filter.Status < 0 || filter.Status > 599 {
		return nil, 0, ErrInvalid
	}
	result := []RequestLog{}
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("request_logs")).ForEach(func(_, value []byte) error {
			var entry RequestLog
			if e := json.Unmarshal(value, &entry); e != nil {
				return e
			}
			if filter.UserID != "" && entry.UserID != filter.UserID {
				return nil
			}
			if filter.KeyID != "" && entry.KeyID != filter.KeyID {
				return nil
			}
			if filter.Status > 0 && entry.Status != filter.Status {
				return nil
			}
			if filter.ErrorsOnly && entry.Status < 400 {
				return nil
			}
			at, e := time.Parse(time.RFC3339Nano, entry.At)
			if e != nil {
				return e
			}
			if !filter.From.IsZero() && at.Before(filter.From) {
				return nil
			}
			if !filter.To.IsZero() && !at.Before(filter.To) {
				return nil
			}
			result = append(result, entry)
			return nil
		})
	})
	if err != nil {
		return nil, 0, err
	}
	sort.Slice(result, func(i, j int) bool { return result[i].At > result[j].At })
	total := len(result)
	if filter.Offset >= total {
		return []RequestLog{}, total, nil
	}
	end := filter.Offset + filter.Limit
	if end > total {
		end = total
	}
	return result[filter.Offset:end], total, nil
}

func (s *Store) RecordRequest(record RequestLog) error {
	if record.ID == "" || record.Method == "" || record.Status < 100 || record.Status > 599 {
		return ErrInvalid
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket([]byte("request_logs"))
		if err := save(tx, "request_logs", []byte(record.ID), record); err != nil {
			return err
		}
		// Retention must be an explicit administrator policy. Do not silently
		// delete historical request records when a fixed count is reached.
		// Future configurable cleanup requires a documented cutoff and backup.
		_ = bucket
		return nil
	})
}

func (s *Store) RequestLogs(limit, offset int) ([]RequestLog, int, error) {
	return s.FilterRequestLogs(RequestLogFilter{Limit: limit, Offset: offset})
}
