package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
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

func TestTenantGeminiVoiceCatalogAndWAV(t *testing.T) {
	for _, model := range []string{"gemini-2.5-flash-preview-tts", "gemini-3.8-flash-tts"} {
		t.Run(model, func(t *testing.T) {
			t.Run("integrated", func(t *testing.T) { testTenantGeminiVoiceCatalogAndWAV(t, model, false) })
			t.Run("proxy core", func(t *testing.T) { testTenantGeminiVoiceCatalogAndWAV(t, model, true) })
		})
	}
}

func testTenantGeminiVoiceCatalogAndWAV(t *testing.T, modelID string, proxy bool) {
	t.Helper()
	const managementKey = "local-gemini-voice-test"
	const coreKey = "fixture-core-key"
	t.Setenv("MANAGEMENT_PASSWORD", managementKey)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if proxy && req.URL.Path == "/v8/management/server/server-id" {
			if req.Header.Get("Authorization") != "Bearer "+managementKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"server_id":"test-gemini-core"}`))
			return
		}
		keyValid := req.Header.Get("x-goog-api-key") == "gemini-fixture-key"
		if proxy {
			keyValid = req.Header.Get("Authorization") == "Bearer "+coreKey
			if keyValid && req.URL.Path == "/v1/models" {
				_, _ = w.Write([]byte(`{"data":[{"id":"` + modelID + `","owned_by":"google","type":"gemini"}]}`))
				return
			}
		}
		if registry.IsGeminiInteractionsSpeechModel(modelID) {
			raw, err := io.ReadAll(req.Body)
			body := ojson.ParseBytes(raw)
			if req.URL.Path != "/v1beta/interactions" || !keyValid || err != nil ||
				body.Get("model").String() != modelID || body.Get("input").String() != "Xin chào" ||
				body.Get("response_format.type").String() != "audio" ||
				body.Get("generation_config.speech_config.0.voice").String() != "Kore" ||
				body.Get("store").Type != ojson.False {
				t.Error("expected a stateless Gemini Interactions request with the configured TTS voice")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"status":"completed","steps":[{"type":"model_output","content":[{"type":"audio","mime_type":"audio/pcm","data":"AQIDBA=="}]}]}`))
			return
		}
		var input struct {
			Contents []struct {
				Parts []struct{ Text string }
			}
			GenerationConfig struct {
				ResponseModalities []string
				SpeechConfig       struct {
					VoiceConfig struct {
						PrebuiltVoiceConfig struct{ VoiceName string }
					}
				}
			}
		}
		if req.URL.Path != "/v1beta/models/"+modelID+":generateContent" || !keyValid ||
			json.NewDecoder(req.Body).Decode(&input) != nil || len(input.Contents) != 1 || len(input.Contents[0].Parts) != 1 ||
			input.Contents[0].Parts[0].Text != "Xin chào" || len(input.GenerationConfig.ResponseModalities) != 1 ||
			input.GenerationConfig.ResponseModalities[0] != "AUDIO" || input.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName != "Kore" {
			t.Error("expected the Gemini text-to-speech request with the registered provider credential")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"audio/L16;codec=pcm;rate=24000","data":"AQIDBA=="}}]},"finishReason":"STOP"}]}`))
	}))
	t.Cleanup(upstream.Close)
	var s *Server
	var handler http.Handler
	if proxy {
		gateway, err := NewGateway(GatewayOptions{CoreAddress: upstream.URL, CoreKey: coreKey,
			StateConfigPath: filepath.Join(t.TempDir(), "config.yaml")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = gateway.Close() })
		s, handler = gateway.server, gateway
	} else {
		s = newTestServerWithOptions(t, WithLocalManagementPassword(managementKey))
		handler = s.engine
		t.Cleanup(func() {
			s.tenantAPI.Stop()
			_ = s.tenantAPI.Store.Close()
		})
		manager := s.handlers.AuthManager
		manager.RegisterExecutor(executor.NewGeminiExecutor(s.cfg))
		credential := &auth.Auth{ID: "tenant-gemini-speech-fixture", Provider: "gemini", Status: auth.StatusActive,
			Attributes: map[string]string{"base_url": upstream.URL, auth.AttributeAPIKey: "gemini-fixture-key"}}
		if _, err := manager.Register(context.Background(), credential); err != nil {
			t.Fatal(err)
		}
		models := registry.GetGlobalRegistry()
		models.RegisterClient(credential.ID, credential.Provider, []*registry.ModelInfo{{ID: modelID, OwnedBy: "google", Type: "gemini"}})
		t.Cleanup(func() { models.UnregisterClient(credential.ID) })
	}
	call := func(method, path, secret, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9000"
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	catalog := call(http.MethodGet, "/v8/management/tenants/catalog", managementKey, "", "")
	var entries struct {
		Data []struct {
			ID    string `json:"id"`
			Voice bool   `json:"tenant_voice_generation"`
		}
	}
	if err := json.Unmarshal(catalog.Body.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	selectable := false
	for _, entry := range entries.Data {
		selectable = selectable || entry.ID == modelID && entry.Voice
	}
	if !selectable {
		t.Fatalf("Gemini TTS was not selectable for Voice (%d)", catalog.Code)
	}
	store := s.tenantAPI.Store
	created := call(http.MethodPost, "/v8/management/tenants/accounts", managementKey, "", `{"name":"Voice Gemini","requests_per_minute":60,"models":[{"kind":"voice","upstream_model":"`+modelID+`","price_credits":2}]}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("could not assign the Gemini Voice model: HTTP %d %s", created.Code, created.Body)
	}
	var account tenantcli.AccountCreated
	if err := json.Unmarshal(created.Body.Bytes(), &account); err != nil || len(account.Models) != 1 || account.APIKey == "" {
		t.Fatal("could not read the created voice route and client key")
	}
	capabilities := call(http.MethodGet, "/v1/tenant/capabilities", account.APIKey, "", "")
	if capabilities.Code != http.StatusOK || !strings.Contains(capabilities.Body.String(), `"audio_formats":["wav"]`) {
		t.Fatalf("Gemini TTS should advertise WAV for Toonflow: %d %s", capabilities.Code, capabilities.Body)
	}
	path := "/v1/tenant/models/" + account.Models[0].ID + "/voice/generate"
	rejected := call(http.MethodPost, path, account.APIKey, "gemini-voice-invalid", `{"input":"Xin chào","response_format":"mp3"}`)
	if rejected.Code != http.StatusBadRequest {
		t.Fatalf("Gemini should reject unsupported audio format before queueing: %d", rejected.Code)
	}
	queued := call(http.MethodPost, path, account.APIKey, "gemini-voice-accepted", `{"input":"Xin chào","voice":"Kore","task":"tts"}`)
	var submission struct {
		ID string `json:"job_id"`
	}
	if err := json.Unmarshal(queued.Body.Bytes(), &submission); err != nil || queued.Code != http.StatusAccepted || submission.ID == "" {
		t.Fatalf("Gemini voice submission HTTP %d: %s", queued.Code, queued.Body)
	}
	var job tenantcli.Job
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		job, _ = store.GetJobForKey(account.User.ID, account.Key.ID, submission.ID)
		if job.Status != "queued" && job.Status != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	var output struct {
		URL  string
		MIME string
	}
	if err := json.Unmarshal(job.Output, &output); err != nil || job.Status != "completed" || output.MIME != "audio/wav" || job.Charged != 2 {
		t.Fatalf("Gemini voice job state=%q error=%q charged=%d", job.Status, job.Error, job.Charged)
	}
	wav := call(http.MethodGet, output.URL, account.APIKey, "", "")
	data := wav.Body.Bytes()
	if wav.Code != http.StatusOK || len(data) != 48 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" ||
		binary.LittleEndian.Uint32(data[24:28]) != 24000 || !bytes.Equal(data[44:], []byte{1, 2, 3, 4}) {
		t.Fatal("the voice route did not return a valid scoped WAV file")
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
