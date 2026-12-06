package tenantcli

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	bolt "go.etcd.io/bbolt"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, e := Open(filepath.Join(t.TempDir(), "tenant.db"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func BenchmarkClaimWithCompletedHistory(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "tenant.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	result := append(append([]byte(`{"text":"`), bytes.Repeat([]byte("a"), 64<<10)...), '"', '}')
	if err = s.db.Update(func(tx *bolt.Tx) error {
		for i := range 200 {
			id := fmt.Sprintf("job-%04d", i)
			job := Job{ID: id, Status: "completed", CreatedAt: timestamp(), Output: result}
			if err := save(tx, "jobs", []byte(id), job); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if job, err := s.Claim(); err != nil || job != nil {
			b.Fatalf("claiming from completed history: job=%v, err=%v", job, err)
		}
	}
}
func seedTest(t *testing.T, s *Store) (User, *Identity, string) {
	t.Helper()
	u, e := s.CreateUser("Khách thử", 20)
	if e != nil {
		t.Fatal(e)
	}
	key, secret, e := s.IssueKey(u.ID, 10, 60)
	if e != nil {
		t.Fatal(e)
	}
	if key.Hash == "" {
		t.Fatal("key hash missing before save")
	}
	identity, e := s.Authenticate(secret)
	if e != nil {
		t.Fatal(e)
	}
	m := Model{ID: "codex-text", Label: "Codex text", Kind: "text", Provider: "codex", UpstreamModel: "gpt-text", PoolID: "codex", MaxConcurrent: 1, PriceCredits: 2, PricingUnit: "request", MaxUnits: 1, Enabled: true}
	if e := s.UpsertModel(m); e != nil {
		t.Fatal(e)
	}
	if e := s.Grant(u.ID, m.ID, true); e != nil {
		t.Fatal(e)
	}
	if e := s.SetDefault(u.ID, "text", m.ID); e != nil {
		t.Fatal(e)
	}
	return u, identity, secret
}
func TestTenantPrivateKeysAndGrants(t *testing.T) {
	s := openTest(t)
	u, a, secret := seedTest(t, s)
	keys, e := s.Keys()
	if e != nil {
		t.Fatal(e)
	}
	if len(keys) != 1 || keys[0].Hash != "" {
		t.Fatalf("key hash leaked: %#v", keys)
	}
	if _, e := s.Authenticate("agw_invalid"); !errors.Is(e, ErrUnauthorized) {
		t.Fatalf("invalid auth: %v", e)
	}
	models, e := s.Allowed(u.ID)
	if e != nil || len(models) != 1 {
		t.Fatalf("models: %v %v", models, e)
	}
	denied, e := s.CreateUser("Người khác", 20)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.DefaultModel(denied.ID, "text"); !errors.Is(e, ErrForbidden) {
		t.Fatalf("missing default accepted: %v", e)
	}
	job, e := s.Submit(a, "codex-text", "text", "generate", "unique-key-001", []byte(`{"prompt":"xin chào"}`))
	if e != nil {
		t.Fatal(e)
	}
	again, e := s.Submit(a, "codex-text", "text", "generate", "unique-key-001", []byte(`{"prompt":"xin chào"}`))
	if e != nil || again.ID != job.ID {
		t.Fatalf("dedupe failed: %v", e)
	}
	if _, e := s.Submit(a, "codex-text", "text", "generate", "unique-key-001", []byte(`{"prompt":"chào khác"}`)); !errors.Is(e, ErrConflict) {
		t.Fatalf("idempotency mismatch: %v", e)
	}
	if _, e := s.GetJob(denied.ID, job.ID); !errors.Is(e, ErrNotFound) {
		t.Fatalf("cross-tenant read: %v", e)
	}
	if _, e := s.Authenticate(secret); e != nil {
		t.Fatal(e)
	}
	if e := s.RevokeKey(a.Key.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Authenticate(secret); !errors.Is(e, ErrUnauthorized) {
		t.Fatalf("revocation: %v", e)
	}
}
func TestTenantPriceQuotaPoolAndRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tenant.db")
	s, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	u, a, _ := seedTest(t, s)
	value := int64(3)
	if e := s.SetPrice(u.ID, "codex-text", &value); e != nil {
		t.Fatal(e)
	}
	job, e := s.Submit(a, "codex-text", "text", "generate", "test-job-1", []byte(`{"prompt":"a"}`))
	if e != nil || job.Reserved != 3 {
		t.Fatalf("price: %d %v", job.Reserved, e)
	}
	if _, e := s.Submit(a, "codex-text", "text", "generate", "test-job-2", []byte(`{"prompt":"b"}`)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Submit(a, "codex-text", "text", "generate", "test-job-3", []byte(`{"prompt":"c"}`)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Submit(a, "codex-text", "text", "generate", "test-job-4", []byte(`{"prompt":"d"}`)); !errors.Is(e, ErrQuota) {
		t.Fatalf("quota: %v", e)
	}
	first, e := s.Claim()
	if e != nil || first == nil {
		t.Fatalf("claim %v", e)
	}
	second, e := s.Claim()
	if e != nil || second != nil {
		t.Fatalf("pool concurrency violated %v", e)
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e := s.RestoreInterrupted(); e != nil {
		t.Fatal(e)
	}
	restored, e := s.GetJob(u.ID, first.ID)
	if e != nil || restored.Status != "unknown" {
		t.Fatalf("restart unknown %v %v", restored.Status, e)
	}
	if _, e := s.Claim(); e != nil {
		t.Fatal(e)
	}
}
func TestTenantRoutesAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := openTest(t)
	u, _, key := seedTest(t, s)
	r := gin.New()
	api := NewAPI(s, nil)
	admin := r.Group("/v0/management/tenants")
	admin.Use(func(c *gin.Context) {
		if c.GetHeader("X-Management-Key") != "local-admin" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	api.AdminRoutes(admin)
	clients := r.Group("/v1/tenant")
	api.ClientRoutes(clients)
	call := func(method, path, auth, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "route-test-0001")
		if auth == "admin" {
			req.Header.Set("X-Management-Key", "local-admin")
		}
		r.ServeHTTP(w, req)
		return w
	}
	if res := call(http.MethodGet, "/v1/tenant/models", key, ""); res.Code != 200 {
		t.Fatalf("models: %v %s", res.Code, res.Body.String())
	}
	if res := call(http.MethodGet, "/v1/tenant/models", "bad", ""); res.Code != 401 {
		t.Fatalf("unauthenticated %d", res.Code)
	}
	if res := call(http.MethodGet, "/v0/management/tenants/users", key, ""); res.Code != 401 {
		t.Fatalf("management auth bypass %d", res.Code)
	}
	if res := call(http.MethodGet, "/v0/management/tenants/users", "admin", ""); res.Code != 200 {
		t.Fatalf("management auth failure %d", res.Code)
	}
	capabilities := call(http.MethodGet, "/v0/management/tenants/capabilities", "admin", "")
	if capabilities.Code != 200 || !bytes.Contains(capabilities.Body.Bytes(), []byte(`"video_generate":false`)) ||
		!bytes.Contains(capabilities.Body.Bytes(), []byte(`"reference_upload":false`)) {
		t.Fatalf("tenant capability status misleading: %d %s", capabilities.Code, capabilities.Body.String())
	}
	if res := call(http.MethodGet, "/v0/management/tenants/capabilities", key, ""); res.Code != 401 {
		t.Fatalf("tenant capability admin auth bypass: %d", res.Code)
	}
	keysResponse := call(http.MethodGet, "/v0/management/tenants/keys", "admin", "")
	if keysResponse.Code != 200 || bytes.Contains(keysResponse.Body.Bytes(), []byte(`"hash"`)) {
		t.Fatalf("admin key hash field exposed: %d %s", keysResponse.Code, keysResponse.Body.String())
	}
	response := call(http.MethodPost, "/v1/tenant/default/text/generate", key, `{"prompt":"xin chào"}`)
	if response.Code != 202 {
		t.Fatalf("submit: %d %s", response.Code, response.Body.String())
	}
	jobs, e := s.Jobs(u.ID)
	if e != nil || len(jobs) != 1 {
		t.Fatalf("stored jobs %v %v", jobs, e)
	}
	if jobs[0].Status != "queued" {
		t.Fatal("unexpected real execution")
	}
}
