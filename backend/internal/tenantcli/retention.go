package tenantcli

import (
	"sort"
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

const TaskRetention = 72 * time.Hour
const TaskStorageLimit int64 = 7_000_000_000

type TaskStorage struct {
	Bytes         int64 `json:"bytes"`
	LimitBytes    int64 `json:"limit_bytes"`
	RetentionDays int   `json:"retention_days"`
	ActiveBytes   int64 `json:"active_bytes"`
}

func taskCanExpire(j Job) bool {
	switch j.Status {
	case "completed", "failed", "cancelled", "settled_no_result":
		return true
	default:
		return false
	}
}

// Expired jobs retain a compact accounting/idempotency receipt. Payloads and
// dispatch history are removed, while monthly limits and duplicate prevention
// continue to use the same records.
func (s *Store) PruneTasks(now time.Time, limit int64) error {
	type candidate struct {
		id   string
		at   time.Time
		size int64
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("jobs"))
		var total int64
		var expired, remaining []candidate
		if err := b.ForEach(func(k, v []byte) error {
			var j Job
			if err := json.Unmarshal(v, &j); err != nil {
				return err
			}
			if j.ArchiveExpired {
				return nil
			}
			size := int64(len(v)) + j.InputBlobBytes
			total += size
			if !taskCanExpire(j) {
				return nil
			}
			at, err := time.Parse(time.RFC3339Nano, j.CreatedAt)
			if err != nil {
				return err
			}
			item := candidate{string(k), at, size}
			if !at.After(now.Add(-TaskRetention)) {
				expired = append(expired, item)
			} else {
				remaining = append(remaining, item)
			}
			return nil
		}); err != nil {
			return err
		}
		sort.Slice(remaining, func(i, j int) bool {
			if remaining[i].at.Equal(remaining[j].at) {
				return remaining[i].id < remaining[j].id
			}
			return remaining[i].at.Before(remaining[j].at)
		})
		remove := func(item candidate) error {
			j, err := load[Job](tx, "jobs", []byte(item.id))
			if err != nil {
				return err
			}
			j.ArchiveExpired = true
			j.Input, j.Output, j.Dispatches, j.Timeline = nil, nil, nil, nil
			if j.InputBlobBytes != 0 {
				if err := tx.Bucket([]byte(chatInputsBucket)).Delete([]byte(j.ID)); err != nil {
					return err
				}
				j.InputBlobBytes = 0
			}
			j.Error = ""
			j.Brief = ""
			j.UpstreamAuthID = ""
			if err := save(tx, "jobs", []byte(j.ID), j); err != nil {
				return err
			}
			total -= item.size
			return nil
		}
		for _, item := range expired {
			if err := remove(item); err != nil {
				return err
			}
		}
		for _, item := range remaining {
			if total <= limit {
				break
			}
			if err := remove(item); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) TaskStorage() (TaskStorage, error) {
	out := TaskStorage{LimitBytes: TaskStorageLimit, RetentionDays: 3}
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("jobs")).ForEach(func(_, v []byte) error {
			var j Job
			if err := json.Unmarshal(v, &j); err != nil {
				return err
			}
			if j.ArchiveExpired {
				return nil
			}
			size := int64(len(v)) + j.InputBlobBytes
			out.Bytes += size
			if !taskCanExpire(j) {
				out.ActiveBytes += size
			}
			return nil
		})
	})
	return out, err
}
