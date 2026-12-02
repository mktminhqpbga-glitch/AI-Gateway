package tenantcli

import (
	"errors"
	"testing"

	"github.com/MoeForge/moego/json"
	bolt "go.etcd.io/bbolt"
)

func TestTenantRevocationReleasesQueuedBilling(t *testing.T) {
	s := openTest(t)
	u, identity, _ := seedTest(t, s)
	job, err := s.Submit(identity, "codex-text", "text", "generate", "revoke-queued-job", []byte(`{"prompt":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Usage(u.ID, ""); got != job.Reserved {
		t.Fatalf("reserved %d", got)
	}
	if err := s.RevokeKey(identity.Key.ID); err != nil {
		t.Fatal(err)
	}
	current, err := s.GetJob(u.ID, job.ID)
	if err != nil || current.Status != "cancelled" {
		t.Fatalf("queued not released: %+v %v", current, err)
	}
	if got := s.Usage(u.ID, ""); got != 0 {
		t.Fatalf("reserved credits leaked %d", got)
	}
	events, err := s.Billing()
	if err != nil || len(events) != 2 || events[0].Event == events[1].Event {
		t.Fatalf("billing %+v %v", events, err)
	}
}

func TestTenantResumingNeverReposts(t *testing.T) {
	s := openTest(t)
	u, identity, _ := seedTest(t, s)
	job, err := s.Submit(identity, "codex-text", "text", "generate", "resume-with-id", []byte(`{"prompt":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		j, err := load[Job](tx, "jobs", []byte(job.ID))
		if err != nil {
			return err
		}
		j.Status = "running"
		j.UpstreamJobID = "verified-upstream-task"
		return save(tx, "jobs", []byte(j.ID), j)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreInterrupted(); err != nil {
		t.Fatal(err)
	}
	current, err := s.GetJob(u.ID, job.ID)
	if err != nil || current.Status != "resuming" {
		t.Fatalf("restore %+v %v", current, err)
	}
	claimed, err := s.Claim()
	if err != nil || claimed != nil {
		t.Fatalf("reposted a resumable job: %+v %v", claimed, err)
	}
	if _, err := s.Reconcile(job.ID, "release", 0); err != nil {
		t.Fatal(err)
	}
	if got := s.Usage(u.ID, ""); got != 0 {
		t.Fatalf("release failed %d", got)
	}
}

func TestTenantUnverifiedReferencesFailClosed(t *testing.T) {
	s := openTest(t)
	_, identity, _ := seedTest(t, s)
	_, err := s.Submit(identity, "codex-text", "text", "generate", "reference-fails", json.RawMessage(`{"prompt":"hello","references":[{"role":"document","mime":"application/pdf"}]}`))
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("references were silently accepted: %v", err)
	}
	jobs, err := s.Jobs("")
	if err != nil || len(jobs) != 0 {
		t.Fatalf("failed request billed: %+v %v", jobs, err)
	}
}

func TestTenantDeleteRevokesCredentialsWithoutErasingHistory(t *testing.T) {
	s := openTest(t)
	user, identity, secret := seedTest(t, s)
	job, err := s.Submit(identity, "codex-text", "text", "generate", "deleted-user-queue", []byte(`{"prompt":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(secret); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("deleted user still authenticated: %v", err)
	}
	if _, _, err := s.IssueKey(user.ID, 5, 20); !errors.Is(err, ErrForbidden) {
		t.Fatalf("created key for deleted user: %v", err)
	}
	if err := s.SetUserStatus(user.ID, "active"); !errors.Is(err, ErrConflict) {
		t.Fatalf("deleted user reactivated: %v", err)
	}
	current, err := s.GetJob(user.ID, job.ID)
	if err != nil || current.Status != "cancelled" {
		t.Fatalf("job evidence lost %+v %v", current, err)
	}
	if s.Usage(user.ID, "") != 0 {
		t.Fatal("quota not released")
	}
}

func TestTenantScopedKeysHaveIndependentModelPermissions(t *testing.T) {
	s := openTest(t)
	user, _, _ := seedTest(t, s)
	image := Model{ID: "offline-image", Label: "Offline image", Kind: "image", Provider: "offline", UpstreamModel: "image", PoolID: "offline", MaxConcurrent: 2, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true}
	if e := s.UpsertModel(image); e != nil {
		t.Fatal(e)
	}
	textKey, textSecret, e := s.IssueScopedKey(user.ID, "Chỉ văn bản", 0, 60, "")
	if e != nil {
		t.Fatal(e)
	}
	imageKey, imageSecret, e := s.IssueScopedKey(user.ID, "Chỉ ảnh", 0, 60, "")
	if e != nil {
		t.Fatal(e)
	}
	if models, e := s.AllowedForKey(textKey); e != nil || len(models) != 0 {
		t.Fatalf("key must begin with zero grants: %+v %v", models, e)
	}
	if e := s.GrantKey(textKey.ID, "codex-text", true); e != nil {
		t.Fatal(e)
	}
	if e := s.GrantKey(imageKey.ID, "offline-image", true); e != nil {
		t.Fatal(e)
	}
	if e := s.SetKeyDefault(textKey.ID, "text", "codex-text"); e != nil {
		t.Fatal(e)
	}
	if e := s.SetKeyDefault(imageKey.ID, "image", "offline-image"); e != nil {
		t.Fatal(e)
	}
	if e := s.SetKeyDefault(textKey.ID, "image", "offline-image"); !errors.Is(e, ErrForbidden) {
		t.Fatalf("ungranted default accepted %v", e)
	}
	textIdentity, e := s.Authenticate(textSecret)
	if e != nil {
		t.Fatal(e)
	}
	imageIdentity, e := s.Authenticate(imageSecret)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Submit(textIdentity, "offline-image", "image", "generate", "key-text-denied-img", []byte(`{"prompt":"test"}`)); !errors.Is(e, ErrForbidden) {
		t.Fatalf("text key created image task %v", e)
	}
	if _, e := s.Submit(imageIdentity, "codex-text", "text", "generate", "key-image-denied-txt", []byte(`{"prompt":"test"}`)); !errors.Is(e, ErrForbidden) {
		t.Fatalf("image key created text task %v", e)
	}
	job, e := s.Submit(textIdentity, "codex-text", "text", "generate", "key-text-allowed-001", []byte(`{"prompt":"test"}`))
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.GetJobForKey(user.ID, imageKey.ID, job.ID); !errors.Is(e, ErrNotFound) {
		t.Fatalf("second API Key could read first Key's task: %v", e)
	}
	if _, e := s.CancelQueuedForKey(user.ID, imageKey.ID, job.ID); !errors.Is(e, ErrNotFound) {
		t.Fatalf("second API Key could cancel first Key's task: %v", e)
	}
	if tasks, e := s.JobsForKey(user.ID, imageKey.ID); e != nil || len(tasks) != 0 {
		t.Fatalf("second API Key could list first Key's task: %+v %v", tasks, e)
	}
	if e := s.GrantKey(textKey.ID, "codex-text", false); e != nil {
		t.Fatal(e)
	}
	cancelled, e := s.GetJob(user.ID, job.ID)
	if e != nil || cancelled.Status != "cancelled" {
		t.Fatalf("revoked model left job queued %+v %v", cancelled, e)
	}
	if _, e := s.DefaultModelForKey(textKey, "text"); !errors.Is(e, ErrForbidden) {
		t.Fatalf("default still usable after revoke %v", e)
	}
	allowed, e := s.AllowedForKey(imageKey)
	if e != nil || len(allowed) != 1 || allowed[0].ID != "offline-image" {
		t.Fatalf("other key scope changed %+v %v", allowed, e)
	}
	all, e := s.KeyGrants(imageKey.ID)
	if e != nil || len(all) != 1 {
		t.Fatalf("key grants %+v %v", all, e)
	}
	_ = imageIdentity
}

func TestTenantScopedKeyExpiry(t *testing.T) {
	s := openTest(t)
	u, _, _ := seedTest(t, s)
	if _, _, e := s.IssueScopedKey(u.ID, "expired", 0, 60, "2020-01-01T00:00:00Z"); !errors.Is(e, ErrInvalid) {
		t.Fatalf("accepted past expiry %v", e)
	}
	key, secret, e := s.IssueScopedKey(u.ID, "temporary", 0, 60, "2099-01-01T00:00:00Z")
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.Authenticate(secret); e != nil {
		t.Fatal(e)
	}
	if e := s.db.Update(func(tx *bolt.Tx) error {
		old, e := load[APIKey](tx, "keys", []byte(key.ID))
		if e != nil {
			return e
		}
		old.ExpiresAt = "2020-01-01T00:00:00Z"
		return save(tx, "keys", []byte(key.ID), old)
	}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Authenticate(secret); !errors.Is(e, ErrUnauthorized) {
		t.Fatalf("expired key authenticated: %v", e)
	}
}
