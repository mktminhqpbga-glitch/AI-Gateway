package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
)

func TestTenantVoiceUsesOnlyVerifiedSpeechModels(t *testing.T) {
	for _, tc := range []struct {
		provider string
		model    string
		want     bool
	}{
		{"xai", "grok-tts", true},
		{"xai", "grok-voice-tts-1.0", true},
		{"xai", "grok-imagine-video", false},
		{"xai", "suno", false},
		{"openai", "grok-tts", false},
		{"unverified", "music-model", false},
	} {
		if got := tenantVoiceRouteAvailable(tc.provider, tc.model); got != tc.want {
			t.Errorf("tenantVoiceRouteAvailable(%q, %q) = %t, want %t", tc.provider, tc.model, got, tc.want)
		}
	}
}

func TestTenantVoiceCatalogAndAccountCreationAreProviderVerified(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "local-voice-test")
	models := registry.GetGlobalRegistry()
	const clientID = "tenant-voice-catalog-test"
	models.RegisterClient(clientID, "xai", []*registry.ModelInfo{
		{ID: "grok-tts", OwnedBy: "xai", Type: "xai"},
		{ID: "fictional-music-model", OwnedBy: "xai", Type: "xai"},
	})
	t.Cleanup(func() { models.UnregisterClient(clientID) })
	server := newTestServerWithOptions(t, WithLocalManagementPassword("local-voice-test"))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v0/management/tenants"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9000"
		req.Header.Set("Authorization", "Bearer local-voice-test")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	catalog := call(http.MethodGet, "/catalog", "")
	if catalog.Code != http.StatusOK {
		t.Fatalf("voice catalog HTTP %d", catalog.Code)
	}
	var data struct {
		Data []struct {
			ID    string `json:"id"`
			Voice bool   `json:"tenant_voice_generation"`
		} `json:"data"`
	}
	if err := json.Unmarshal(catalog.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	checks := map[string]bool{}
	for _, entry := range data.Data {
		checks[entry.ID] = entry.Voice
	}
	if !checks["grok-tts"] || checks["fictional-music-model"] {
		t.Fatalf("catalog did not distinguish verified TTS from unverified music: %v", checks)
	}
	unsupported := call(http.MethodPost, "/accounts", `{"name":"Music demo","requests_per_minute":60,"models":[{"kind":"voice","upstream_model":"fictional-music-model","price_credits":1}]}`)
	if unsupported.Code != http.StatusBadRequest {
		t.Fatalf("unsupported music should be rejected: %d", unsupported.Code)
	}
	created := call(http.MethodPost, "/accounts", `{"name":"Speech demo","requests_per_minute":60,"models":[{"kind":"voice","upstream_model":"grok-tts","price_credits":1}]}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("verified speech customer HTTP %d: %s", created.Code, created.Body.String())
	}
}
