package tenantcli

import (
	"errors"
	"fmt"
	"testing"
)

func TestTenantAccountCreateAtomicModelsAndKey(t *testing.T) {
	s := openTest(t)
	req := AccountCreateRequest{
		Name: "Cửa hàng A", AppName: "App API", MonthlyLimit: 250, RequestsPerMinute: 60,
		Models: []AccountModelChoice{
			{Kind: "text", UpstreamModel: "demo-text", Provider: "test", PriceCredits: 2},
			{Kind: "image", UpstreamModel: "demo-image", Provider: "test", PriceCredits: 5},
			{Kind: "video", UpstreamModel: "demo-video", Provider: "test", PriceCredits: 8},
		},
	}
	created, err := s.CreateAccount(req)
	if err != nil {
		t.Fatal(err)
	}
	if created.APIKey == "" || created.Key.Hash != "" || !created.Key.Scoped {
		t.Fatal("secret exposure or scoped key missing")
	}
	identity, err := s.Authenticate(created.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	visible, err := s.AllowedForKey(identity.Key)
	if err != nil || len(visible) != 3 {
		t.Fatalf("granted models: %+v %v", visible, err)
	}
	for _, kind := range []string{"text", "image", "video"} {
		model, err := s.DefaultModelForKey(identity.Key, kind)
		if err != nil || model.Kind != kind {
			t.Fatalf("default %s: %+v %v", kind, model, err)
		}
	}
	stats, err := s.TaskOverview(created.User.ID)
	if err != nil || stats.Total != 0 {
		t.Fatalf("unexpected usage %+v %v", stats, err)
	}
	if _, err := s.CreateAccount(req); err != nil {
		t.Fatalf("additional accounts should work: %v", err)
	}
	users, _ := s.Users()
	keys, _ := s.Keys()
	if len(users) != 2 || len(keys) != 2 {
		t.Fatalf("unexpected accounts %d keys %d", len(users), len(keys))
	}
}
func TestTenantAccountCreateRollbackOnInvalidConfiguration(t *testing.T) {
	s := openTest(t)
	bad := AccountCreateRequest{Name: "Invalid", MonthlyLimit: 2, RequestsPerMinute: 60, Models: []AccountModelChoice{{Kind: "text", UpstreamModel: "demo", Provider: "test", PriceCredits: 1}, {Kind: "text", UpstreamModel: "duplicate", Provider: "test", PriceCredits: 1}}}
	if _, err := s.CreateAccount(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted duplicate type %v", err)
	}
	users, _ := s.Users()
	keys, _ := s.Keys()
	models, _ := s.Models()
	if len(users) != 0 || len(keys) != 0 || len(models) != 0 {
		t.Fatalf("partial commit user %d keys %d models %d", len(users), len(keys), len(models))
	}
	bad.Models = []AccountModelChoice{{Kind: "video", UpstreamModel: "demo-video", Provider: "test", PriceCredits: -1}}
	if _, err := s.CreateAccount(bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid credit not rejected: %v", err)
	}
}
func TestTenantTaskWarehousePaginationAndSummary(t *testing.T) {
	s := openTest(t)
	u, identity, _ := seedTest(t, s)
	if err := s.SetUserQuota(u.ID, 1000); err != nil {
		t.Fatal(err)
	}
	if err := s.SetKeyQuota(identity.Key.ID, 1000); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 37; i++ {
		name := fmt.Sprintf("idempotency-%02d", i)
		if _, err := s.Submit(identity, "codex-text", "text", "generate", name, []byte(`{"prompt":"offline test"}`)); err != nil {
			t.Fatal(err)
		}
	}
	items, total, err := s.QueryTasks(TaskFilter{Limit: 10, Offset: 20, UserID: u.ID, Kind: "text", Status: "queued"})
	if err != nil || total != 37 || len(items) != 10 {
		t.Fatalf("paginated tasks: total %d, page %d, err %v", total, len(items), err)
	}
	end, total, err := s.QueryTasks(TaskFilter{Limit: 10, Offset: 35, UserID: u.ID})
	if err != nil || total != 37 || len(end) != 2 {
		t.Fatalf("last page wrong: total %d, len %d, err %v", total, len(end), err)
	}
	stats, err := s.TaskOverview(u.ID)
	if err != nil || stats.Total != 37 || stats.Queued != 37 || stats.ByKind["text"] != 37 {
		t.Fatalf("account stats mismatch: %+v %v", stats, err)
	}
	other, err := s.CreateUser("Unrelated", 0)
	if err != nil {
		t.Fatal(err)
	}
	stats, err = s.TaskOverview(other.ID)
	if err != nil || stats.Total != 0 {
		t.Fatalf("cross-account count leak: %+v %v", stats, err)
	}
	if _, _, err := s.QueryTasks(TaskFilter{Limit: 101}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unbounded query permitted: %v", err)
	}
}
