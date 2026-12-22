package tenantcli

import (
	"bytes"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
)

func TestTenantThreeCustomersScopesAndAuditOffline(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := openTest(t)
	for _, m := range []Model{
		{ID: "sample-text", Kind: "text", Label: "Text", Provider: "offline", UpstreamModel: "text", PoolID: "text", MaxConcurrent: 2, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true},
		{ID: "sample-image", Kind: "image", Label: "Image", Provider: "offline", UpstreamModel: "image", PoolID: "image", MaxConcurrent: 2, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true},
		{ID: "sample-video", Kind: "video", Label: "Video", Provider: "offline", UpstreamModel: "video", PoolID: "video", MaxConcurrent: 2, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true},
	} {
		if e := s.UpsertModel(m); e != nil {
			t.Fatal(e)
		}
	}
	keySecrets := []string{}
	keyIDs := []string{}
	for n, models := range [][]string{{"sample-text"}, {"sample-text", "sample-image"}, {"sample-text", "sample-image", "sample-video"}} {
		user, e := s.CreateUser([]string{"Khách A", "Khách B", "Khách C"}[n], 10)
		if e != nil {
			t.Fatal(e)
		}
		key, secret, e := s.IssueScopedKey(user.ID, "Ứng dụng thử", 3, 60, "")
		if e != nil {
			t.Fatal(e)
		}
		keySecrets = append(keySecrets, secret)
		keyIDs = append(keyIDs, key.ID)
		for _, modelID := range models {
			if e := s.GrantKey(key.ID, modelID, true); e != nil {
				t.Fatal(e)
			}
			kind := strings.TrimPrefix(modelID, "sample-")
			if e := s.SetKeyDefault(key.ID, kind, modelID); e != nil {
				t.Fatal(e)
			}
		}
	}
	router := gin.New()
	api := NewAPI(s, nil) // No real AI calls; tasks remain queued.
	api.ClientRoutes(router.Group("/v1/tenant"))
	admin := router.Group("/v0/management/tenants")
	admin.Use(func(c *gin.Context) {
		if c.GetHeader("X-Management-Key") != "test-admin" {
			c.AbortWithStatus(401)
			return
		}
		c.Next()
	})
	api.AdminRoutes(admin)
	request := func(method, path, secret, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "test-case-"+strings.TrimPrefix(path, "/v1/tenant/")+secret[:min(8, len(secret))])
		router.ServeHTTP(rec, req)
		return rec
	}
	expected := []int{1, 2, 3}
	for i, secret := range keySecrets {
		rec := request("GET", "/v1/tenant/models", secret, "")
		if rec.Code != 200 {
			t.Fatalf("key %d models HTTP %d %s", i, rec.Code, rec.Body.String())
		}
		var payload struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if e := json.Unmarshal(rec.Body.Bytes(), &payload); e != nil {
			t.Fatal(e)
		}
		if len(payload.Data) != expected[i] {
			t.Fatalf("key %d leaked models: %+v", i, payload.Data)
		}
	}
	filtered := request("GET", "/v1/tenant/models?available=true", keySecrets[2], "")
	var available struct {
		Data []struct{ ID string }
	}
	if filtered.Code != 200 || json.Unmarshal(filtered.Body.Bytes(), &available) != nil || len(available.Data) != 2 {
		t.Fatalf("available catalog did not exclude the unsupported video: %d %s", filtered.Code, filtered.Body.String())
	}
	for _, model := range available.Data {
		if model.ID == "sample-video" {
			t.Fatal("unsupported video was advertised as available")
		}
	}
	if rec := request("POST", "/v1/tenant/models/sample-image/image/generate", keySecrets[0], `{"prompt":"test"}`); rec.Code != 403 {
		t.Fatalf("Text-only key could create an image: %d %s", rec.Code, rec.Body.String())
	}
	if rec := request("POST", "/v1/tenant/models/sample-video/video/generate", keySecrets[1], `{"prompt":"test"}`); rec.Code != 501 {
		t.Fatalf("Unavailable video adapter must fail closed: %d", rec.Code)
	}
	rec := request("POST", "/v1/tenant/default/text/generate", keySecrets[0], `{"prompt":"hello"}`)
	if rec.Code != 202 {
		t.Fatalf("Text job was not queued: %d %s", rec.Code, rec.Body.String())
	}
	var queued struct {
		JobID string `json:"job_id"`
	}
	if e := json.Unmarshal(rec.Body.Bytes(), &queued); e != nil {
		t.Fatal(e)
	}
	if rec := request("GET", "/v1/tenant/jobs/"+queued.JobID, keySecrets[1], ""); rec.Code != 404 {
		t.Fatalf("Different customer accessed a private task: %d", rec.Code)
	}
	if rec := request("GET", "/v1/tenant/jobs/"+queued.JobID, keySecrets[0], ""); rec.Code != 200 || strings.Contains(rec.Body.String(), `"input"`) {
		t.Fatalf("customer detail must not expose raw request: %d", rec.Code)
	}
	adminReq := httptest.NewRequest("GET", "/v0/management/tenants/jobs/"+queued.JobID, nil)
	adminReq.Header.Set("X-Management-Key", "test-admin")
	adminRec := httptest.NewRecorder()
	router.ServeHTTP(adminRec, adminReq)
	var adminDetail struct {
		Input map[string]string `json:"input"`
	}
	if err := json.Unmarshal(adminRec.Body.Bytes(), &adminDetail); err != nil || adminRec.Code != 200 || adminDetail.Input["prompt"] != "hello" || adminRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("admin task detail missing original input or cache protection: %d %v", adminRec.Code, err)
	}
	if rec := request("GET", "/v0/management/tenants/jobs/"+queued.JobID, keySecrets[0], ""); rec.Code != 401 {
		t.Fatal("tenant key accessed raw admin task input")
	}
	if rec := request("GET", "/v1/tenant/quota", keySecrets[0], ""); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if rec := request("GET", "/v1/tenant/usage", keySecrets[0], ""); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if rec := request("GET", "/v0/management/tenants/request-logs", keySecrets[0], ""); rec.Code != 401 {
		t.Fatal("tenant key accessed management")
	}
	logs, total, e := s.RequestLogs(100, 0)
	if e != nil || total < 8 {
		t.Fatalf("request auditing unavailable: %d %+v %v", total, logs, e)
	}
	for _, row := range logs {
		if strings.Contains(row.Path, "agw_") {
			t.Fatal("secret in audit path")
		}
	}
	stats, e := s.Stats(time.Time{}, time.Time{})
	if e != nil || stats.Users != 3 || stats.Jobs != 1 || stats.JobsByKind["text"] != 1 || stats.RequestLogCount != total {
		t.Fatalf("real reporting mismatch %+v %v", stats, e)
	}
	if e := s.RevokeKey(keyIDs[0]); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Authenticate(keySecrets[0]); !errors.Is(e, ErrUnauthorized) {
		t.Fatal("revoked credential still accepted")
	}
	if _, e := s.Authenticate(keySecrets[1]); e != nil {
		t.Fatal("other key affected by revocation")
	}
	if stats.CreditReserved != 1 {
		t.Fatal("unexpected credit reservation")
	}
}
