package tenantcli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
)

func TestTenantStandardAPIKeyGuardIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := openTest(t)
	u, _, legacyTenantKey := seedTest(t, s)
	scoped, scopedSecret, err := s.IssueScopedKey(u.ID, "Standard key", 10, 60, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.GrantKey(scoped.ID, "codex-text", true); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	legacyVisits := 0
	v1 := r.Group("/v1")
	api := NewAPI(s, func(_ context.Context, job Job) (json.RawMessage, int64, string, error) {
		return json.RawMessage(`{"id":"chatcmpl-test","object":"chat.completion","created":1,"model":"codex-text","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`), 1, "", nil
	})
	t.Cleanup(api.Stop)
	v1.Use(api.StandardAPIKeyGuard())
	v1.Use(func(c *gin.Context) {
		legacyVisits++
		if c.GetHeader("Authorization") != "Bearer legacy_test_key" && c.GetHeader("Authorization") != "Bearer agw_legacy_credential" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		c.Next()
	})
	v1.GET("/models", func(c *gin.Context) { c.JSON(200, gin.H{"legacy": true}) })
	v1.GET("/models/*model", func(c *gin.Context) { c.JSON(200, gin.H{"legacy": true}) })
	v1.POST("/chat/completions", func(c *gin.Context) { c.JSON(200, gin.H{"legacy": true}) })
	v1.POST("/images/generations", func(c *gin.Context) { c.JSON(200, gin.H{"legacy": true}) })
	v1.POST("/videos", func(c *gin.Context) { c.JSON(200, gin.H{"legacy": true}) })
	call := func(method, path, secret string, payload ...string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		body := `{"model":"codex-text","messages":[{"role":"user","content":"test"}]}`
		if len(payload) > 0 {
			body = payload[0]
		}
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		r.ServeHTTP(recorder, req)
		return recorder
	}
	granted := call(http.MethodGet, "/v1/models", scopedSecret)
	if granted.Code != 200 || !bytes.Contains(granted.Body.Bytes(), []byte("codex-text")) || bytes.Contains(granted.Body.Bytes(), []byte("legacy")) {
		t.Fatalf("scoped list not filtered: %d %s", granted.Code, granted.Body.String())
	}
	detail := call(http.MethodGet, "/v1/models/codex-text", scopedSecret)
	if detail.Code != 200 || !bytes.Contains(detail.Body.Bytes(), []byte(`"id":"codex-text"`)) || bytes.Contains(detail.Body.Bytes(), []byte("legacy")) {
		t.Fatalf("scoped model detail not filtered: %d %s", detail.Code, detail.Body.String())
	}
	if missing := call(http.MethodGet, "/v1/models/ungranted-text", scopedSecret); missing.Code != 404 || bytes.Contains(missing.Body.Bytes(), []byte("legacy")) {
		t.Fatalf("ungranted model detail leaked: %d %s", missing.Code, missing.Body.String())
	}
	for _, path := range []string{"/v1/images/generations", "/v1/videos"} {
		resp := call(http.MethodPost, path, scopedSecret)
		if resp.Code != 501 || bytes.Contains(resp.Body.Bytes(), []byte("legacy")) {
			t.Fatalf("tenant key reached legacy handler at %s: %d %s", path, resp.Code, resp.Body.String())
		}
	}
	if resp := call(http.MethodPost, "/v1/chat/completions", scopedSecret); resp.Code != 200 || !strings.Contains(resp.Body.String(), `"content":"OK"`) || resp.Header().Get("X-Tenant-Job-Id") == "" {
		t.Fatalf("tenant completion: %d %s", resp.Code, resp.Body.String())
	}
	stream := call(http.MethodPost, "/v1/chat/completions", scopedSecret, `{"model":"codex-text","stream":true,"messages":[{"role":"user","content":"test"}]}`)
	if stream.Code != 200 || !strings.HasPrefix(stream.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(stream.Body.String(), "data: [DONE]") {
		t.Fatalf("tenant completion stream: %d %s", stream.Code, stream.Body.String())
	}
	if resp := call(http.MethodPost, "/v1/chat/completions", scopedSecret, `{"model":"ungranted","messages":[{"role":"user","content":"test"}]}`); resp.Code != 403 {
		t.Fatalf("ungranted completion: %d %s", resp.Code, resp.Body.String())
	}
	if used := s.Usage(u.ID, scoped.ID); used != 4 {
		t.Fatalf("tenant completion usage: got %d, want 4", used)
	}
	if resp := call(http.MethodGet, "/v1/models", "agw_invalid"); resp.Code != 401 {
		t.Fatalf("bad key accepted: %d", resp.Code)
	}
	if resp := call(http.MethodPost, "/v1/chat/completions", "legacy_test_key"); resp.Code != 200 {
		t.Fatalf("legacy key changed: %d", resp.Code)
	}
	if resp := call(http.MethodGet, "/v1/models", "agw_legacy_credential"); resp.Code != 200 {
		t.Fatalf("historical legacy key with agw_ prefix was rejected: %d", resp.Code)
	}
	if legacyVisits != 3 {
		t.Fatalf("unexpected legacy handler visits: %d", legacyVisits)
	}
	if resp := call(http.MethodGet, "/v1/models", legacyTenantKey); resp.Code != 200 {
		t.Fatalf("existing tenant key cannot list: %d", resp.Code)
	}
	logs, total, err := s.RequestLogs(100, 0)
	if err != nil || total != 9 {
		t.Fatalf("standard tenant requests not audited: total=%d err=%v", total, err)
	}
	denied := 0
	for _, entry := range logs {
		if entry.Status == http.StatusNotImplemented && entry.ErrorCode == "http_501" && entry.KeyID == scoped.ID {
			denied++
		}
		if bytes.Contains([]byte(entry.Path), []byte(scopedSecret)) || bytes.Contains([]byte(entry.ID), []byte(scopedSecret)) {
			t.Fatal("tenant secret leaked into request log")
		}
	}
	if denied != 2 {
		t.Fatalf("missing denied standard API log rows: %d", denied)
	}
}
