package tenantcli

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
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
	if err := s.SetUserQuota(u.ID, 1000, false); err != nil {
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

func TestUnlimitedTenantCreditAppliesOnlyToSelectedAccountAndActiveKeys(t *testing.T) {
	store := openTest(t)
	user, identity, secret := seedTest(t, store)
	activeKey, _, err := store.IssueKey(user.ID, 7, 12)
	if err != nil {
		t.Fatal(err)
	}
	revokedKey, _, err := store.IssueKey(user.ID, 6, 18)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeKey(revokedKey.ID); err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateUser("Other account", 50)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, _, err := store.IssueKey(other.ID, 20, 24)
	if err != nil {
		t.Fatal(err)
	}

	body := []byte(`{"prompt":"offline test"}`)
	if _, err := store.Submit(identity, "codex-text", "text", "generate", "existing-credit-job", body); err != nil {
		t.Fatal(err)
	}
	if err := store.SetUserQuota(user.ID, 1, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Submit(identity, "codex-text", "text", "generate", "unlimited-credit-job", body); !errors.Is(err, ErrQuota) {
		t.Fatalf("expected monthly quota rejection, got %v", err)
	}
	if err := store.SetKeyQuota(identity.Key.ID, 1); err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	NewAPI(store, nil).AdminRoutes(router.Group("/admin"))
	for range 2 {
		req := httptest.NewRequest(http.MethodPost, "/admin/users/"+user.ID+"/quota/unlimited", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("unlimited action returned %d: %s", rec.Code, rec.Body.String())
		}
	}
	got, err := store.Authenticate(secret)
	if err != nil || !got.User.AllModels || got.User.MonthlyLimit != 0 || got.Key.MonthlyLimit != 0 ||
		got.Key.RequestsPerMinute != identity.Key.RequestsPerMinute {
		t.Fatal("the original key did not gain unlimited monthly credit")
	}
	if used := store.Usage(user.ID, identity.Key.ID); used != 2 {
		t.Fatalf("existing reservation changed: %d", used)
	}
	if _, err := store.Submit(identity, "codex-text", "text", "generate", "unlimited-credit-job", body); err != nil {
		t.Fatalf("the existing key is still blocked: %v", err)
	}
	keys, err := store.Keys()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		switch key.ID {
		case activeKey.ID:
			if key.MonthlyLimit != 0 || key.RequestsPerMinute != 12 {
				t.Fatalf("other active key has wrong limits: %+v", key)
			}
		case revokedKey.ID:
			if key.MonthlyLimit != 6 || key.Status == "active" {
				t.Fatalf("revoked key was changed: %+v", key)
			}
		case otherKey.ID:
			if key.MonthlyLimit != 20 || key.RequestsPerMinute != 24 {
				t.Fatalf("unrelated account's key changed: %+v", key)
			}
		}
	}
	users, err := store.Users()
	if err != nil {
		t.Fatal(err)
	}
	for _, customer := range users {
		if customer.ID == other.ID && customer.MonthlyLimit != 50 {
			t.Fatalf("unrelated customer was changed: %+v", customer)
		}
	}
}

func TestModelAccessFollowsEnabledRoutesAndPreservesExplicitScopes(t *testing.T) {
	s := openTest(t)
	created, err := s.CreateAccount(AccountCreateRequest{Name: "All models", AllModels: true, RequestsPerMinute: 60})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateUser("Existing zero-credit-limit customer", 0)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, _, err := s.IssueScopedKey(other.ID, "", 0, 60, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"first-model", "later-model", "disabled-model"} {
		err := s.UpsertModel(Model{ID: route, Kind: "text", Label: route, Provider: "codex", UpstreamModel: route,
			PoolID: route, MaxConcurrent: 1, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: route != "disabled-model"})
		if err != nil {
			t.Fatal(err)
		}
		if route == "first-model" {
			if err := s.SetKeyDefault(created.Key.ID, "text", route); err != nil {
				t.Fatal(err)
			}
		}
	}
	assertModels := func(k APIKey, want int) {
		t.Helper()
		models, err := s.AllowedForKey(k)
		if err != nil || len(models) != want {
			t.Fatalf("model access: got %+v, want %d models, error %v", models, want, err)
		}
	}
	assertModels(created.Key, 2)
	assertModels(otherKey, 0)
	restricted, _, err := s.IssueScopedKeyWithAccess(created.User.ID, "Selected", 0, 60, "", &KeyAccess{
		ModelAccess: "selected", RouteIDs: []string{"first-model"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertModels(restricted, 1)
	identity, err := s.Authenticate(created.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.Submit(identity, "later-model", "text", "generate", "model-scope-test", []byte(`{"prompt":"test"}`))
	if err != nil {
		t.Fatalf("new enabled model could not be used: %v", err)
	}
	if err := s.SetKeyAccess(created.Key.ID, KeyAccess{ModelAccess: "selected", RouteIDs: []string{"first-model"},
		Defaults: map[string]string{"text": "disabled-model"}}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("invalid default did not roll back update: %v", err)
	}
	assertModels(created.Key, 2)
	if err := s.SetUserModelAccess(created.User.ID, false); err != nil {
		t.Fatal(err)
	}
	assertModels(created.Key, 0)
	assertModels(restricted, 1)
	cancelled, err := s.GetJobForKey(created.User.ID, created.Key.ID, job.ID)
	if err != nil || cancelled.Status != "cancelled" || cancelled.Reserved != 0 {
		t.Fatalf("revoked queued job kept its reservation: %+v, %v", cancelled, err)
	}
	if err := s.SetKeyAccess(created.Key.ID, KeyAccess{ModelAccess: "all", RouteIDs: []string{},
		Defaults: map[string]string{"text": "later-model"}}); err != nil {
		t.Fatal(err)
	}
	assertModels(created.Key, 2)
	m, err := s.DefaultModelForKey(created.Key, "text")
	if err != nil || m.ID != "later-model" {
		t.Fatalf("unexpected default: %+v, %v", m, err)
	}
}
