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
	models.RegisterClient(clientID, "openai", []*registry.ModelInfo{
		{ID: "gpt-6-sol", OwnedBy: "openai", Type: "openai"},
		{ID: "gpt-image-2", OwnedBy: "openai", Type: registry.OpenAIImageModelType},
	})
	t.Cleanup(func() { models.UnregisterClient(clientID) })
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
			ID              string `json:"id"`
			ImageGeneration bool   `json:"image_generation"`
		} `json:"data"`
	}
	if err := json.Unmarshal(catalog.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, entry := range entries.Data {
		found[entry.ID] = entry.ImageGeneration
	}
	if supported, exists := found["gpt-6-sol"]; !exists || supported || !found["gpt-image-2"] {
		t.Fatal("catalog did not distinguish text and image endpoint support")
	}
	body := `{"name":"Minh Test 1","app_name":"Â","monthly_limit":1000,"requests_per_minute":60,"models":[{"kind":"image","upstream_model":"gpt-6-sol","price_credits":1000}]}`
	rejected := call(http.MethodPost, "/accounts", body)
	if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "không hỗ trợ endpoint tạo ảnh") {
		t.Fatalf("expected explanation for unsupported image model, got HTTP %d", rejected.Code)
	}
	users, err := server.tenantAPI.Store.Users()
	if err != nil || len(users) != 0 {
		t.Fatal("rejected request must not create an account")
	}
	created := call(http.MethodPost, "/accounts", strings.ReplaceAll(body, "gpt-6-sol", "gpt-image-2"))
	if created.Code != http.StatusCreated {
		t.Fatalf("expected valid account to be created, got HTTP %d", created.Code)
	}
}
