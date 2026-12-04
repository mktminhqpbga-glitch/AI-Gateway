package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

type connectionProbeExecutor struct {
	codexSearchCaptureExecutor
	calls           int
	payload         []byte
	waitForDeadline bool
}

func (e *connectionProbeExecutor) Execute(ctx context.Context, _ *auth.Auth, req coreexecutor.Request, _ coreexecutor.Options) (coreexecutor.Response, error) {
	e.calls++
	if e.waitForDeadline {
		<-ctx.Done()
		return coreexecutor.Response{}, ctx.Err()
	}
	var body struct {
		MaxTokens int  `json:"max_tokens"`
		Stream    bool `json:"stream"`
	}
	if err := json.Unmarshal(req.Payload, &body); err != nil {
		return coreexecutor.Response{}, err
	}
	if e.payload != nil {
		return coreexecutor.Response{Payload: e.payload}, nil
	}
	return coreexecutor.Response{Payload: []byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`)}, nil
}
func TestManagementConnectionProbeRequiresAuthAndUsesModelRouting(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "test-management-key")
	server := newTestServer(t)
	executor := &connectionProbeExecutor{}
	server.handlers.AuthManager.RegisterExecutor(executor)
	const clientID = "connection-probe-test"
	if _, err := server.handlers.AuthManager.Register(context.Background(), &auth.Auth{
		ID: clientID, Provider: "codex", Status: auth.StatusActive, Metadata: map[string]any{"access_token": "fixture-token"},
	}); err != nil {
		t.Fatal(err)
	}
	models := registry.GetGlobalRegistry()
	models.RegisterClient(clientID, "codex", []*registry.ModelInfo{{ID: "probe-text-model", OwnedBy: "openai"}})
	t.Cleanup(func() { models.UnregisterClient(clientID) })
	call := func(key, model string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v8/management/server/connection-test", strings.NewReader(`{"model":"`+model+`"}`))
		req.RemoteAddr = "127.0.0.1:4567"
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	if got := call("", "probe-text-model"); got.Code != 401 {
		t.Fatalf("unauthenticated HTTP %d", got.Code)
	}
	if got := call("test-management-key", "missing"); got.Code != 400 {
		t.Fatalf("unknown model HTTP %d", got.Code)
	}
	if executor.calls != 0 {
		t.Fatal("invalid request reached upstream")
	}
	rec := call("test-management-key", "probe-text-model")
	var result struct {
		OK       bool   `json:"ok"`
		Status   int    `json:"status"`
		Stage    string `json:"stage"`
		Provider string `json:"provider"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || !result.OK || result.Status != 200 || result.Stage != "chat_completions" || result.Reason != "" || executor.calls != 1 {
		t.Fatalf("probe failed HTTP %d: %s", rec.Code, rec.Body.String())
	}
	executor.payload = []byte(`{"choices":[]}`)
	rec = call("test-management-key", "probe-text-model")
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || result.OK || result.Reason == "" || result.Stage != "chat_completions" {
		t.Fatalf("failed probe lacks diagnosis HTTP %d: %s", rec.Code, rec.Body.String())
	}

	for _, tc := range []struct {
		name         string
		probeTimeout time.Duration
		parentLimit  time.Duration
		status       int
		reason       string
	}{
		{"probe deadline", 100 * time.Millisecond, time.Second, 499, "probe_timeout"},
		{"caller deadline", time.Second, 100 * time.Millisecond, http.StatusOK, "upstream_timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor.waitForDeadline = true
			ctx, cancel := context.WithTimeout(context.Background(), tc.parentLimit)
			defer cancel()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v8/management/server/connection-test",
				strings.NewReader(`{"model":"probe-text-model"}`)).WithContext(ctx)
			c.Request.Header.Set("Content-Type", "application/json")
			server.testAIConnection(c, tc.probeTimeout)
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tc.status || result.OK || result.Reason != tc.reason {
				t.Fatalf("deadline returned HTTP %d: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestConnectionProbeUsesMinimalReasoningOnlyForMeta(t *testing.T) {
	for _, tc := range []struct {
		provider string
		want     string
	}{{"meta", "minimal"}, {"codex", ""}} {
		var body struct {
			Model           string `json:"model"`
			ReasoningEffort string `json:"reasoning_effort"`
			MaxTokens       int    `json:"max_tokens"`
		}
		if err := json.Unmarshal(connectionProbeBody("probe-model", tc.provider), &body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "probe-model" || body.MaxTokens != 16 || body.ReasoningEffort != tc.want {
			t.Fatalf("provider %s: probe body = %+v", tc.provider, body)
		}
	}
}

type mediaConnectionProbeExecutor struct {
	codexSearchCaptureExecutor
	calls []string
}

func (e *mediaConnectionProbeExecutor) Identifier() string { return "xai" }

func (e *mediaConnectionProbeExecutor) Execute(_ context.Context, _ *auth.Auth, req coreexecutor.Request, _ coreexecutor.Options) (coreexecutor.Response, error) {
	if req.Model == "grok-imagine-image" {
		e.calls = append(e.calls, "image")
		return coreexecutor.Response{Payload: []byte(`{"data":[{"b64_json":"aW1hZ2U="}]}`)}, nil
	}
	var request struct {
		ID string `json:"request_id"`
	}
	if err := json.Unmarshal(req.Payload, &request); err != nil {
		return coreexecutor.Response{}, err
	}
	if request.ID != "" {
		e.calls = append(e.calls, "video-status")
		return coreexecutor.Response{Payload: []byte(`{"status":"done"}`)}, nil
	}
	e.calls = append(e.calls, "video-create")
	return coreexecutor.Response{Payload: []byte(`{"request_id":"connection-probe-video","status":"pending"}`)}, nil
}

func TestManagementConnectionProbeMedia(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "test-management-key")
	server := newTestServer(t)
	executor := &mediaConnectionProbeExecutor{}
	manager := server.handlers.AuthManager
	manager.RegisterExecutor(executor)
	const clientID = "connection-probe-media-test"
	if _, err := manager.Register(context.Background(), &auth.Auth{
		ID: clientID, Provider: "xai", Status: auth.StatusActive,
	}); err != nil {
		t.Fatal(err)
	}
	models := registry.GetGlobalRegistry()
	models.RegisterClient(clientID, "xai", []*registry.ModelInfo{
		{ID: "grok-imagine-image", OwnedBy: "xai"},
		{ID: "grok-imagine-video", OwnedBy: "xai"},
	})
	manager.RefreshSchedulerEntry(clientID)
	t.Cleanup(func() { models.UnregisterClient(clientID) })

	for _, tc := range []struct {
		kind, model, stage string
		status             int
	}{
		{"video", "grok-imagine-image", "", http.StatusBadRequest},
		{"image", "grok-imagine-image", "image_generation", http.StatusOK},
		{"video", "grok-imagine-video", "video_generation", http.StatusOK},
	} {
		body, _ := json.Marshal(map[string]string{"kind": tc.kind, "model": tc.model})
		req := httptest.NewRequest(http.MethodPost, "/v8/management/server/connection-test", strings.NewReader(string(body)))
		req.RemoteAddr = "127.0.0.1:4567"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer test-management-key")
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s probe HTTP %d, want %d: %s", tc.kind, rec.Code, tc.status, rec.Body.String())
		}
		if tc.status == http.StatusOK {
			var result struct {
				OK    bool   `json:"ok"`
				Stage string `json:"stage"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || !result.OK || result.Stage != tc.stage {
				t.Fatalf("%s probe failed: %s (%v)", tc.kind, rec.Body.String(), err)
			}
		}
	}
	if got := strings.Join(executor.calls, ","); got != "image,video-create,video-status" {
		t.Fatalf("unexpected upstream calls: %s", got)
	}
}
