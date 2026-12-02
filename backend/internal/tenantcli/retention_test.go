package tenantcli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

func TestTaskRetentionPreservesQuotaAndIdempotency(t *testing.T) {
	s := openTest(t)
	u, identity, _ := seedTest(t, s)
	input := []byte(`{"prompt":"original request"}`)
	j, err := s.Submit(identity, "codex-text", "text", "generate", "retention-request", input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(j.ID, "completed", json.RawMessage(`{"answer":"ok"}`), 1, "", ""); err != nil {
		t.Fatal(err)
	}
	usage := s.Usage(u.ID, identity.Key.ID)
	if err := s.PruneTasks(time.Now().Add(73*time.Hour), TaskStorageLimit); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetJob(u.ID, j.ID)
	if err != nil || !got.ArchiveExpired || (len(got.Input) != 0 && string(got.Input) != "null") || len(got.Output) != 0 {
		t.Fatal("expired payload was retained")
	}
	if s.Usage(u.ID, identity.Key.ID) != usage {
		t.Fatal("cleanup changed monthly usage")
	}
	repeated, err := s.Submit(identity, "codex-text", "text", "generate", "retention-request", input)
	if err != nil || repeated.ID != j.ID || !repeated.ArchiveExpired {
		t.Fatal("cleanup allowed a duplicate request")
	}
	if _, err := s.Submit(identity, "codex-text", "text", "generate", "retention-request", []byte(`{"prompt":"different"}`)); !errors.Is(err, ErrConflict) {
		t.Fatal("payload conflict lost")
	}
	items, total, err := s.QueryTasks(TaskFilter{Limit: 24})
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatal("expired task remains visible")
	}
}

func TestTaskRetentionEvictsOldestFinishedAndKeepsUnsettled(t *testing.T) {
	s := openTest(t)
	now := time.Now().UTC()
	jobs := []Job{
		{ID: "old", Status: "completed", CreatedAt: now.Add(-2 * time.Hour).Format(time.RFC3339Nano)},
		{ID: "new", Status: "completed", CreatedAt: now.Add(-time.Hour).Format(time.RFC3339Nano)},
		{ID: "pending", Status: "unknown", CreatedAt: now.Add(-100 * time.Hour).Format(time.RFC3339Nano)},
	}
	var limit int64
	if err := s.db.Update(func(tx *bolt.Tx) error {
		for _, j := range jobs {
			j.Output = json.RawMessage(`{"result":"` + strings.Repeat("x", 200) + `"}`)
			if err := save(tx, "jobs", []byte(j.ID), j); err != nil {
				return err
			}
			if j.ID != "old" {
				raw, _ := json.Marshal(j)
				limit += int64(len(raw))
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneTasks(now, limit); err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		got, err := s.GetJob("", j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.ArchiveExpired != (j.ID == "old") {
			t.Fatalf("wrong eviction for %s", j.ID)
		}
	}
	if err := s.PruneTasks(now, limit); err != nil {
		t.Fatal(err)
	}
	storage, err := s.TaskStorage()
	if err != nil || storage.Bytes > limit || storage.ActiveBytes == 0 {
		t.Fatal("unexpected storage accounting")
	}
	got, err := s.GetJob("", "pending")
	if err != nil || !bytes.Contains(got.Output, []byte("result")) {
		t.Fatal("unsettled evidence was removed")
	}
}

func TestTaskOrderingAcrossPagesAndTimezoneOffsets(t *testing.T) {
	s := openTest(t)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		for _, j := range []Job{
			{ID: "a", CreatedAt: "2026-12-02T10:00:00+07:00"},
			{ID: "b", CreatedAt: "2026-12-02T03:01:00Z"},
			{ID: "c", CreatedAt: "2026-12-02T03:01:00Z"},
		} {
			if err := save(tx, "jobs", []byte(j.ID), j); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	asc, total, err := s.QueryTasks(TaskFilter{Limit: 2, Order: "asc"})
	if err != nil || total != 3 || asc[0].ID != "a" || asc[1].ID != "b" {
		t.Fatal("ascending order is incorrect")
	}
	last, _, _ := s.QueryTasks(TaskFilter{Limit: 2, Offset: 2, Order: "asc"})
	if len(last) != 1 || last[0].ID != "c" {
		t.Fatal("page boundary is incorrect")
	}
	desc, _, err := s.QueryTasks(TaskFilter{Limit: 2, Order: "desc"})
	if err != nil || desc[0].ID != "c" || desc[1].ID != "b" {
		t.Fatal("descending order is incorrect")
	}
}
