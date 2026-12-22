package tenantcli

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func museSetup(t *testing.T, m string) (*Store, *Identity, Model) {
	t.Helper()
	s := openTest(t)
	u, i, _ := seedTest(t, s)
	model := Model{ID: m, Label: m, Kind: MuseKind(m), Provider: MuseProvider, UpstreamModel: m, PoolID: "muse", MaxConcurrent: 4, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true}
	if err := s.UpsertModel(model); err != nil {
		t.Fatal(err)
	}
	if err := s.Grant(u.ID, m, true); err != nil {
		t.Fatal(err)
	}
	s.museAccounts = []MuseAccount{{"one", i.Key.ID, 1, true}, {"two", i.Key.ID, 1, false}}
	return s, i, model
}

func TestMuseRecovery(t *testing.T) {
	for _, m := range []string{"muse-http-chat", "muse-http-image", "muse-http-video"} {
		t.Run(m, func(t *testing.T) {
			s, i, model := museSetup(t, m)
			submit := func(k string) Job {
				j, err := s.Submit(i, model.ID, model.Kind, "generate", k, []byte(`{"prompt":"hello"}`))
				if err != nil {
					t.Fatal(err)
				}
				return j
			}
			first := submit("unique-01")
			if submit("unique-01").ID != first.ID {
				t.Fatal("duplicated")
			}
			j, err := s.Claim()
			if err != nil || j == nil || !j.MuseNewTurn || j.UpstreamJobID == "" || j.UpstreamAuthID != "one" {
				t.Fatalf("missing durable intent: %v %#v", err, j)
			}
			if err = s.RestoreInterrupted(); err != nil {
				t.Fatal(err)
			}
			r, err := s.Claim()
			if err != nil || r == nil || r.MuseNewTurn || r.UpstreamJobID != j.UpstreamJobID || r.UpstreamAuthID != j.UpstreamAuthID {
				t.Fatal("unsafe resume", err, r)
			}
			if err = s.Finish(j.ID, "unknown", nil, 0, "", "unknown"); err != nil {
				t.Fatal(err)
			}
			if x, err := s.Claim(); err != nil || x != nil {
				t.Fatal("retried unknown job")
			}
			if err = s.RequeueVideoReconcile(j.ID); err != nil {
				t.Fatal(err)
			}
			r, err = s.Claim()
			if err != nil || r == nil || r.MuseNewTurn || r.UpstreamJobID != j.UpstreamJobID {
				t.Fatal("replayed send")
			}
			if err = s.Finish(j.ID, "completed", []byte("{}"), 1, j.UpstreamJobID, ""); err != nil {
				t.Fatal(err)
			}
			submit("unique-02")
			next, err := s.Claim()
			if err != nil || next == nil || next.UpstreamAuthID != "two" {
				t.Fatal("quota", err, next)
			}
			submit("unique-03")
			if x, err := s.Claim(); err != nil || x != nil {
				t.Fatal("quota bypass")
			}
			report, err := s.MuseReport()
			if err != nil || report[0].Used != 1 || report[1].Used != 1 {
				t.Fatal("usage", err, report)
			}
		})
	}
}

func TestMuseSource(t *testing.T) {
	s, i, m := museSetup(t, "muse-http-video-extend")
	mp4 := []byte("0000ftypisom")
	source := func(key string) string {
		item, err := s.putMedia(i.User.ID, key, "", bytes.NewReader(mp4), 100, true)
		if err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	if _, err := s.PutMedia(i.User.ID, i.Key.ID, "", bytes.NewReader(mp4), 100); err == nil {
		t.Fatal("legacy upload accepts MP4")
	}
	submit := func(id string) error {
		_, err := s.Submit(i, m.ID, m.Kind, "generate", "unique-01", []byte(`{"prompt":"extend","source_media_id":"`+id+`"}`))
		return err
	}
	if err := submit(source("other")); !errors.Is(err, ErrInvalid) {
		t.Fatal("cross-key", err)
	}
	if err := submit(source(i.Key.ID)); err != nil {
		t.Fatal(err)
	}
	if jobTimeout(Job{Snapshot: m, Kind: m.Kind}) != 30*time.Minute || jobTimeout(Job{}) != 10*time.Minute {
		t.Fatal("timeout")
	}
}

func TestMuseSingleFlight(t *testing.T) {
	s, i, m := museSetup(t, "muse-http-chat")
	s.museAccounts = []MuseAccount{{"one", i.Key.ID, 7, true}}
	for _, k := range []string{"unique-01", "unique-02"} {
		if _, err := s.Submit(i, m.ID, m.Kind, "generate", k, []byte(`{"messages":[{"role":"user","content":"test"}]}`)); err != nil {
			t.Fatal(err)
		}
	}
	if j, err := s.Claim(); err != nil || j == nil {
		t.Fatal(err)
	}
	if j, err := s.Claim(); err != nil || j != nil {
		t.Fatal("concurrent dispatch", err)
	}
}

func TestMusePolicy(t *testing.T) {
	s, i, m := museSetup(t, "muse-http-chat")
	s.museAccounts[1].Daily = 5
	if e := s.SetMusePolicy("one", MusePolicy{Paused: true}); e != nil {
		t.Fatal(e)
	}
	if e := s.SetMusePolicy("two", MusePolicy{Limit: 6}); e == nil {
		t.Fatal("limit raised")
	}
	if e := s.SetMusePolicy("two", MusePolicy{Limit: 1}); e != nil {
		t.Fatal(e)
	}
	for _, k := range []string{"policy-01", "policy-02"} {
		if _, e := s.Submit(i, m.ID, "text", "generate", k, []byte(`{"prompt":"hi"}`)); e != nil {
			t.Fatal(e)
		}
	}
	first, e := s.Claim()
	if e != nil || first == nil || first.UpstreamAuthID != "two" {
		t.Fatal(e, first)
	}
	if e = s.Finish(first.ID, "completed", []byte("{}"), 1, first.UpstreamJobID, ""); e != nil {
		t.Fatal(e)
	}
	if j, e := s.Claim(); j != nil || e != nil {
		t.Fatal("limit ignored", e, j)
	}
}
