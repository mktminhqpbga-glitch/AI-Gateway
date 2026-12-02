package tenantcli

import "testing"

func TestTenantPersistedJobTimeline(t *testing.T) {
	s := openTest(t)
	u, identity, _ := seedTest(t, s)
	job, err := s.Submit(identity, "codex-text", "text", "generate", "timeline-test-001", []byte(`{"prompt":"test"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(job.Timeline) != 1 || job.Timeline[0].Status != "queued" {
		t.Fatalf("missing queued transition: %+v", job.Timeline)
	}
	running, err := s.Claim()
	if err != nil || running == nil {
		t.Fatalf("claim: %+v %v", running, err)
	}
	if len(running.Timeline) != 2 || running.Timeline[1].Status != "running" {
		t.Fatalf("missing running transition %+v", running.Timeline)
	}
	if err := s.Finish(job.ID, "completed", []byte(`{"choices":[]}`), 1, "", ""); err != nil {
		t.Fatal(err)
	}
	persisted, err := s.GetJob(u.ID, job.ID)
	if err != nil || len(persisted.Timeline) != 3 || persisted.Timeline[2].Status != "completed" {
		t.Fatalf("timeline after finalization %+v %v", persisted.Timeline, err)
	}
	for _, event := range persisted.Timeline {
		if event.At == "" {
			t.Fatal("transition without timestamp")
		}
	}
}
