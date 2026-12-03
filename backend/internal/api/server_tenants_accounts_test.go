package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
)

func TestTenantAccountImageChoiceMatchesCatalog(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "local-test")
	models := registry.GetGlobalRegistry()
	const clientID = "tenant-account-image-regression"
	const xaiClientID = "tenant-account-video-regression"
	models.RegisterClient(clientID, "openai", []*registry.ModelInfo{
		{ID: "gpt-6-sol", OwnedBy: "openai", Type: "openai"},
		{ID: "gpt-image-2", OwnedBy: "openai", Type: registry.OpenAIImageModelType},
		{ID: "muse-video-fixture", OwnedBy: "meta", Type: "openai"},
	})
	models.RegisterClient(xaiClientID, "xai", []*registry.ModelInfo{
		{ID: "grok-imagine-video", OwnedBy: "xai", Type: "openai"},
	})
	t.Cleanup(func() {
		models.UnregisterClient(clientID)
		models.UnregisterClient(xaiClientID)
	})
	server := newTestServerWithOptions(t, WithLocalManagementPassword("local-test"))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v0/management/tenants"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9000"
		req.Header.Set("Authorization", "Bearer local-test")
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		server.engine.ServeHTTP(resp, req)
		return resp
	}
	catalog := call(http.MethodGet, "/catalog", "")
	if catalog.Code != http.StatusOK {
		t.Fatalf("catalog HTTP %d", catalog.Code)
	}
	var entries struct {
		Data []struct {
			ID                    string `json:"id"`
			ImageGeneration       bool   `json:"image_generation"`
			TenantVideoGeneration bool   `json:"tenant_video_generation"`
		} `json:"data"`
	}
	if err := json.Unmarshal(catalog.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	video := map[string]bool{}
	for _, entry := range entries.Data {
		found[entry.ID] = entry.ImageGeneration
		video[entry.ID] = entry.TenantVideoGeneration
	}
	if supported, exists := found["gpt-6-sol"]; !exists || supported || !found["gpt-image-2"] {
		t.Fatal("catalog did not distinguish text and image endpoint support")
	}
	body := `{"name":"Minh Test 1","app_name":"Â","monthly_limit":1000,"requests_per_minute":60,"models":[{"kind":"image","upstream_model":"gpt-6-sol","price_credits":1000}]}`
	rejected := call(http.MethodPost, "/accounts", body)
	if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "không hỗ trợ endpoint tạo ảnh") {
		t.Fatalf("expected explanation for unsupported image model, got HTTP %d", rejected.Code)
	}
	if supported, exists := video["muse-video-fixture"]; !exists || supported || !video["grok-imagine-video"] {
		t.Fatal("catalog did not distinguish tenant video capabilities")
	}
	videoBody := strings.ReplaceAll(strings.ReplaceAll(body, `"kind":"image"`, `"kind":"video"`), "gpt-6-sol", "muse-video-fixture")
	if resp := call(http.MethodPost, "/accounts", videoBody); resp.Code != http.StatusBadRequest || !strings.Contains(resp.Body.String(), "Grok Imagine Video") {
		t.Fatalf("unsupported video assignment HTTP %d: %s", resp.Code, resp.Body.String())
	}
	users, err := server.tenantAPI.Store.Users()
	if err != nil || len(users) != 0 {
		t.Fatal("rejected request must not create an account")
	}
	created := call(http.MethodPost, "/accounts", strings.ReplaceAll(body, "gpt-6-sol", "gpt-image-2"))
	if created.Code != http.StatusCreated {
		t.Fatalf("expected valid account to be created, got HTTP %d", created.Code)
	}
	if resp := call(http.MethodPost, "/accounts", strings.ReplaceAll(strings.ReplaceAll(videoBody, "muse-video-fixture", "grok-imagine-video"), "Minh Test 1", "Video customer")); resp.Code != http.StatusCreated {
		t.Fatalf("supported video assignment HTTP %d: %s", resp.Code, resp.Body.String())
	}
}
