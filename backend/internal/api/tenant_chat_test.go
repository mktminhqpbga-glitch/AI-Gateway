package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestTenantChatWithConfiguredUpstream(t *testing.T) {
	const upstreamModel = "gpt-toonflow-fixture"
	const modelID = "cli-text-gpt-toonflow-fixture"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/chat/completions" || req.Header.Get("Authorization") != "Bearer provider-fixture-key" {
			t.Error("tenant request used the wrong upstream path or credential")
		}
		var body struct {
			Model    string `json:"model"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.Model != upstreamModel || body.Stream || len(body.Messages) != 1 {
			t.Errorf("wrong upstream payload %+v (%v)", body, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if body.Messages[0].Content == "reject upstream" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"fixture provider credential detail"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"chatcmpl-toonflow","object":"chat.completion","created":1,"model":"gpt-toonflow-fixture","choices":[{"index":0,"message":{"role":"assistant","content":"Hi Toonflow!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`))
	}))
	t.Cleanup(upstream.Close)
	s := newTestServerWithOptions(t)
	t.Cleanup(func() {
		s.tenantAPI.Stop()
		_ = s.tenantAPI.Store.Close()
	})
	manager := s.handlers.AuthManager
	manager.RegisterExecutor(executor.NewOpenAICompatExecutor("openai", s.cfg))
	credential := &auth.Auth{
		ID: "tenant-toonflow-upstream-fixture", Provider: "openai", Status: auth.StatusActive,
		Attributes: map[string]string{"base_url": upstream.URL + "/v1", auth.AttributeAPIKey: "provider-fixture-key"},
	}
	if _, err := manager.Register(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	models := registry.GetGlobalRegistry()
	models.RegisterClient(credential.ID, credential.Provider, []*registry.ModelInfo{{ID: upstreamModel}})
	t.Cleanup(func() { models.UnregisterClient(credential.ID) })
	store := s.tenantAPI.Store
	model := tenantcli.Model{ID: modelID, Label: "Toonflow fixture", Kind: "text", Provider: "openai", UpstreamModel: upstreamModel,
		PoolID: "toonflow-test", MaxConcurrent: 1, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true}
	if err := store.UpsertModel(model); err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser("Toonflow test", 5)
	if err != nil {
		t.Fatal(err)
	}
	key, secret, err := store.IssueScopedKey(user.ID, "Toonflow test", 5, 60, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.GrantKey(key.ID, model.ID, true); err != nil {
		t.Fatal(err)
	}
	call := func(key, content string) *httptest.ResponseRecorder {
		body := `{"model":"` + modelID + `","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":` + content + `}]}`
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		s.engine.ServeHTTP(resp, req)
		return resp
	}
	if response := call("agw_invalid", `"hi"`); response.Code != http.StatusUnauthorized {
		t.Fatalf("invalid gateway key returned HTTP %d", response.Code)
	}
	if response := call(secret, `"hi"`); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Hi Toonflow!") {
		t.Fatalf("Toonflow chat returned HTTP %d: %s", response.Code, response.Body)
	}
	video := call(secret, `[{"type":"text","text":"Describe this video"},{"type":"video_url","video_url":{"url":"data:video/mp4;base64,AAAA"}}]`)
	if video.Code != http.StatusBadRequest || !strings.Contains(video.Body.String(), "Chọn một model Gemini") {
		t.Fatalf("unsupported GPT video input returned HTTP %d: %s", video.Code, video.Body)
	}
	rejected := call(secret, `"reject upstream"`)
	if rejected.Code != http.StatusBadGateway || rejected.Header().Get("X-Should-Retry") != "false" ||
		strings.Contains(rejected.Body.String(), "fixture provider credential detail") {
		t.Fatalf("upstream auth was confused with gateway auth, HTTP %d: %s", rejected.Code, rejected.Body)
	}
	if usage := store.Usage(user.ID, key.ID); usage != 1 {
		t.Fatalf("only the completed chat should be billed, got %d", usage)
	}
}
