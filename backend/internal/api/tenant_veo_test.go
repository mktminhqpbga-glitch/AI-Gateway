package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	runtimeexecutor "github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

const veoTestModel = "veo-3.1-generate-001"

type veoTestExecutor struct {
	*runtimeexecutor.GeminiVertexExecutor
}

func (veoTestExecutor) PrepareRequest(req *http.Request, auth *coreauth.Auth) error {
	req.Header.Set("Authorization", "Bearer fixture-"+auth.ID)
	return nil
}

func registerVeoTestCredential(t *testing.T, s *Server, id string) {
	t.Helper()
	manager := s.handlers.AuthManager
	manager.RegisterExecutor(veoTestExecutor{runtimeexecutor.NewGeminiVertexExecutor(s.getConfig())})
	_, err := manager.Register(context.Background(), &coreauth.Auth{
		ID: id, Provider: "vertex", Status: coreauth.StatusActive,
		Metadata: map[string]any{"project_id": "veo-fixture-project", "service_account": map[string]any{"type": "service_account"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	catalog := registry.GetGlobalRegistry()
	catalog.RegisterClient(id, "vertex", []*registry.ModelInfo{{ID: veoTestModel, OwnedBy: "google", Type: "vertex"}})
	t.Cleanup(func() { catalog.UnregisterClient(id) })
}

func TestTenantVeoAppearsInCatalogAndChecksInputBeforeReservation(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "local-test")
	server := newTestServer(t)
	t.Cleanup(server.tenantAPI.Stop)
	registerVeoTestCredential(t, server, "veo-catalog-test")
	call := func(method, path, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9000"
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "veo-test-input")
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	catalog := call(http.MethodGet, "/v0/management/tenants/catalog", "local-test", "")
	var entries struct {
		Data []struct {
			ID              string
			VideoGeneration bool `json:"video_generation"`
		}
	}
	if catalog.Code != http.StatusOK || json.Unmarshal(catalog.Body.Bytes(), &entries) != nil {
		t.Fatalf("catalog HTTP %d", catalog.Code)
	}
	found := false
	for _, entry := range entries.Data {
		if entry.ID == veoTestModel {
			found = entry.VideoGeneration
			break
		}
	}
	if !found {
		t.Fatal("published Vertex Veo model was missing or disabled")
	}
	account := call(http.MethodPost, "/v0/management/tenants/accounts", "local-test",
		`{"name":"Veo customer","requests_per_minute":60,"models":[{"kind":"video","upstream_model":"veo-3.1-generate-001","price_credits":2}]}`)
	var customer tenantcli.AccountCreated
	if account.Code != http.StatusCreated || json.Unmarshal(account.Body.Bytes(), &customer) != nil || len(customer.Models) != 1 {
		t.Fatalf("Veo account HTTP %d: %s", account.Code, account.Body)
	}
	models := call(http.MethodGet, "/v1/tenant/models", customer.APIKey, "")
	if models.Code != http.StatusOK || !strings.Contains(models.Body.String(), `"tenant_generation_available":true`) {
		t.Fatalf("Veo route missing from tenant models: %s", models.Body)
	}
	path := "/v1/tenant/models/" + customer.Models[0].ID + "/video/generate"
	for _, body := range []string{`{"prompt":"move","seconds":5}`, `{"prompt":"move","references":["one","two"]}`,
		`{"prompt":"move","resolution":"1080p","seconds":6}`, `{"prompt":"move","storageUri":"gs://other-bucket/"}`} {
		bad := call(http.MethodPost, path, customer.APIKey, body)
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("invalid input returned %d: %s", bad.Code, bad.Body)
		}
	}
	if used := server.tenantAPI.Store.Usage(customer.User.ID, customer.Key.ID); used != 0 {
		t.Fatalf("invalid input reserved quota: %d", used)
	}
}

type veoRoundTripper func(*http.Request) (*http.Response, error)

func (f veoRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestTenantVeoPersistsReceiptAndResumesWithoutSubmittingAgain(t *testing.T) {
	server := newTestServer(t)
	t.Cleanup(server.tenantAPI.Stop)
	const authID = "veo-job-test"
	registerVeoTestCredential(t, server, authID)
	store, err := tenantcli.Open(filepath.Join(t.TempDir(), "tenants.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	customer, err := store.CreateAccount(tenantcli.AccountCreateRequest{
		Name: "Veo test", RequestsPerMinute: 60,
		Models: []tenantcli.AccountModelChoice{{Kind: "video", UpstreamModel: veoTestModel, Provider: "vertex", PriceCredits: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	identity, err := store.Authenticate(customer.APIKey)
	if err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\nfixture")
	reference, err := store.PutMedia(customer.User.ID, customer.Key.ID, "", bytes.NewReader(png), 100)
	if err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"prompt":"Animate","seconds":"6","aspect_ratio":"9:16","references":[%q]}`, reference.ID)
	job, err := store.Submit(identity, customer.Models[0].ID, "video", "generate", "veo-fixture-key", []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.Claim()
	if err != nil || claimed == nil {
		t.Fatalf("claim Veo job: %v", err)
	}

	const resource = "projects/veo-fixture-project/locations/us-central1/publishers/google/models/" + veoTestModel
	const operation = "projects/12345678/locations/us-central1/publishers/google/models/" + veoTestModel + "/operations/job-1"
	video := []byte("\x00\x00\x00\x18ftypmp42fixture")
	submits, polls := 0, 0
	transport := veoRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Host != "us-central1-aiplatform.googleapis.com" ||
			r.Header.Get("Authorization") != "Bearer fixture-"+authID {
			t.Fatal("wrong Veo endpoint or credential")
		}
		reply := func(status int, data any) (*http.Response, error) {
			raw, err := json.Marshal(data)
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(raw)), ContentLength: int64(len(raw))}, nil
		}
		switch r.URL.Path {
		case "/v1/" + resource + ":predictLongRunning":
			submits++
			var request struct {
				Instances []struct {
					Prompt string
					Image  veoImage
				}
				Parameters struct {
					DurationSeconds int
					AspectRatio     string
					SampleCount     int
				}
			}
			if json.NewDecoder(r.Body).Decode(&request) != nil || len(request.Instances) != 1 ||
				request.Instances[0].Prompt != "Animate" || request.Instances[0].Image.MIMEType != "image/png" ||
				!bytes.Equal(request.Instances[0].Image.Bytes, png) || request.Parameters.DurationSeconds != 6 ||
				request.Parameters.AspectRatio != "9:16" || request.Parameters.SampleCount != 1 {
				t.Fatal("incorrect Vertex Veo input")
			}
			return reply(http.StatusOK, map[string]any{"name": operation})
		case "/v1/" + resource + ":fetchPredictOperation":
			polls++
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["operationName"] != operation {
				t.Fatal("incorrect operation receipt")
			}
			if polls == 1 {
				return reply(http.StatusServiceUnavailable, nil)
			}
			return reply(http.StatusOK, map[string]any{"name": operation, "done": true, "response": map[string]any{
				"videos": []map[string]any{{"bytesBase64Encoded": video, "mimeType": "video/mp4"}},
			}})
		default:
			return nil, fmt.Errorf("unexpected request path %s", r.URL.Path)
		}
	})
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", transport)
	if _, _, id, err := server.executeTenantVeo(ctx, store, *claimed); id != operation || err == nil {
		t.Fatalf("expected persisted receipt after polling stopped: %q %v", id, err)
	}
	if err := store.RestoreInterrupted(); err != nil {
		t.Fatal(err)
	}
	claimed, err = store.Claim()
	if err != nil || claimed == nil || claimed.UpstreamAuthID != authID {
		t.Fatalf("resume claim lost original auth: %v", err)
	}
	raw, units, id, err := server.executeTenantVeo(ctx, store, *claimed)
	if err != nil || id != operation || units != 1 || submits != 1 || polls != 2 {
		t.Fatalf("resume = %s, %d units, %d submissions, %d polls: %v", id, units, submits, polls, err)
	}
	var result struct {
		MediaID string `json:"media_id"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	media, file, err := store.GetMedia(job.UserID, job.KeyID, result.MediaID)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(got, video) || media.MIME != "video/mp4" {
		t.Fatal("Veo output was not stored as scoped MP4")
	}
}
