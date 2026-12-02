package tenantcli

import (
	"errors"
	"testing"
	"time"
)

func TestTenantFinishRejectsInvalidStateAndClearsTerminalReservation(t *testing.T) {
	for _, status := range []string{"completed", "failed", "cancelled", "unknown"} {
		t.Run(status, func(t *testing.T) {
			s := openTest(t)
			u, identity, _ := seedTest(t, s)
			job, err := s.Submit(identity, "codex-text", "text", "generate", "finish-state-test", []byte(`{"prompt":"test"}`))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Claim(); err != nil {
				t.Fatal(err)
			}
			if err = s.Finish(job.ID, "queued", nil, 0, "", ""); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid state accepted: %v", err)
			}
			if err = s.Finish(job.ID, status, nil, 1, "", ""); err != nil {
				t.Fatal(err)
			}
			got, err := s.GetJob(u.ID, job.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := int64(0)
			if status == "unknown" {
				want = job.Reserved
			}
			if got.Status != status || got.Reserved != want {
				t.Fatalf("status=%s reserved=%d want=%d", got.Status, got.Reserved, want)
			}
			if err = s.Finish(job.ID, status, nil, 1, "", ""); !errors.Is(err, ErrConflict) {
				t.Fatalf("duplicate finish accepted: %v", err)
			}
		})
	}
}

func TestTenantReconcileChargesOnceWithoutUpstreamResult(t *testing.T) {
	s := openTest(t)
	u, identity, _ := seedTest(t, s)
	override := int64(3)
	if err := s.SetPrice(u.ID, "codex-text", &override); err != nil {
		t.Fatal(err)
	}
	job, err := s.Submit(identity, "codex-text", "text", "generate", "bill-unknown-001", []byte(`{"prompt":"test"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Claim(); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(job.ID, "unknown", nil, 0, "", "provider result uncertain"); err != nil {
		t.Fatal(err)
	}
	before := s.Usage(u.ID, identity.Key.ID)
	if before != 3 {
		t.Fatalf("reservation was lost before reconciliation: %d", before)
	}
	resolved, err := s.Reconcile(job.ID, "settle", 1)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Status != "settled_no_result" || resolved.Charged != 3 || resolved.Reserved != 0 {
		t.Fatalf("invalid reconciliation state %+v", resolved)
	}
	after := s.Usage(u.ID, identity.Key.ID)
	if after != 3 {
		t.Fatalf("settled consumption missing: %d", after)
	}
	if _, err = s.Reconcile(job.ID, "settle", 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("double charge accepted %v", err)
	}
	if _, err = s.Reconcile(job.ID, "release", 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("settled quota refunded %v", err)
	}
	events, err := s.Billing()
	if err != nil {
		t.Fatal(err)
	}
	settled := 0
	for _, event := range events {
		if event.JobID == job.ID && event.Event == "settle" {
			settled++
		}
	}
	if settled != 1 {
		t.Fatalf("multiple settle ledger events: %d", settled)
	}
	stats, err := s.Stats(time.Time{}, time.Time{})
	if err != nil || stats.CreditCharged != 3 || stats.CreditReserved != 0 {
		t.Fatalf("stats do not match ledger %+v %v", stats, err)
	}
}

func TestTenantReconcileReleaseCannotDoubleRefund(t *testing.T) {
	s := openTest(t)
	u, identity, _ := seedTest(t, s)
	job, err := s.Submit(identity, "codex-text", "text", "generate", "bill-release-001", []byte(`{"prompt":"test"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Claim(); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(job.ID, "unknown", nil, 0, "", "upstream unknown"); err != nil {
		t.Fatal(err)
	}
	released, err := s.Reconcile(job.ID, "release", 0)
	if err != nil {
		t.Fatal(err)
	}
	if released.Reserved != 0 || s.Usage(u.ID, identity.Key.ID) != 0 {
		t.Fatal("held credits not released")
	}
	if _, err = s.Reconcile(job.ID, "release", 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("double refund permitted %v", err)
	}
}
