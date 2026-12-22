package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

type vertexVeoFixtureExecutor struct{ codexSearchCaptureExecutor }

func (*vertexVeoFixtureExecutor) Identifier() string { return "vertex" }
func (*vertexVeoFixtureExecutor) PrepareRequest(req *http.Request, credential *coreauth.Auth) error {
	req.Header.Set("X-Vertex-Fixture", credential.ID)
	return nil
}

func TestTenantVertexVeoPersistsOperationAndResumesWithoutSubmittingAgain(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "test-local")
	server := newTestServer(t)
	server.tenantAPI.Stop()
	store := server.tenantAPI.Store
	manager := server.handlers.AuthManager
	manager.RegisterExecutor(&vertexVeoFixtureExecutor{})
	const model = "veo-3.1-fast-generate-001"
	const route = "cli-video-veo-3-1-fast-generate-001"
	const authID = "vertex-veo-fixture"
	credential := &coreauth.Auth{ID: authID, Provider: "vertex", Status: coreauth.StatusActive,
		Metadata: map[string]any{"project_id": "fixture-project", "location": "us-central1",
			"service_account": map[string]any{"fixture": true}}}
	if _, err := manager.Register(context.Background(), credential); err != nil {
		t.Fatal(err)
	}
	models := registry.GetGlobalRegistry()
	models.RegisterClient(authID, "vertex", []*registry.ModelInfo{{ID: model, OwnedBy: "google", Type: "vertex"}})
	t.Cleanup(func() { models.UnregisterClient(authID) })
	routeModel := tenantcli.Model{Kind: "video", Provider: "vertex", UpstreamModel: model, PricingUnit: "video_second"}
	available := server.tenantVideoAvailable(context.Background(), routeModel)
	routeModel.Provider = "meta"
	if !available || server.tenantVideoAvailable(context.Background(), routeModel) {
		t.Fatal("incorrect Veo availability")
	}
	req := httptest.NewRequest(http.MethodGet, "/v0/management/tenants/catalog", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer test-local")
	rec := httptest.NewRecorder()
	server.engine.ServeHTTP(rec, req)
	var catalog struct {
		Data []struct {
			ID          string `json:"id"`
			Provider    string `json:"provider"`
			Video       bool   `json:"video_generation"`
			TenantVideo bool   `json:"tenant_video_generation"`
		} `json:"data"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &catalog) != nil {
		t.Fatalf("catalog HTTP %d: %s", rec.Code, rec.Body.String())
	}
	if len(catalog.Data) != 1 || catalog.Data[0].ID != model || catalog.Data[0].Provider != "vertex" ||
		!catalog.Data[0].Video || !catalog.Data[0].TenantVideo {
		t.Fatalf("Veo video catalog entry missing: %s", rec.Body.String())
	}
	user, err := store.CreateUser("Veo test", 100)
	if err != nil {
		t.Fatal(err)
	}
	key, secret, err := store.IssueScopedKey(user.ID, "Veo test", 100, 60, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertModel(tenantcli.Model{ID: route, Label: model, Kind: "video", Provider: "vertex", Enabled: true,
		UpstreamModel: model, PoolID: route, MaxConcurrent: 1, PricingUnit: "video_second", PriceCredits: 2, MaxUnits: 8}); err != nil {
		t.Fatal(err)
	}
	if err := store.GrantKey(key.ID, route, true); err != nil {
		t.Fatal(err)
	}
	identity, err := store.Authenticate(secret)
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/tenant/models?available=true", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	server.engine.ServeHTTP(rec, req)
	var scopedCatalog struct {
		Data []struct {
			ID        string `json:"id"`
			ModelInfo struct {
				VideoOptions []struct {
					Durations   []int    `json:"duration"`
					Resolutions []string `json:"resolution"`
					Ratios      []string `json:"ratio"`
				} `json:"durationResolutionMap"`
			} `json:"modelInfo"`
		} `json:"data"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &scopedCatalog) != nil ||
		len(scopedCatalog.Data) != 1 || scopedCatalog.Data[0].ID != route {
		t.Fatalf("missing scoped Veo route: %d %s", rec.Code, rec.Body.String())
	}
	options := scopedCatalog.Data[0].ModelInfo.VideoOptions
	if len(options) != 2 || !slices.Equal(options[0].Durations, []int{4, 6}) ||
		!slices.Equal(options[1].Durations, []int{8}) ||
		!slices.Equal(options[1].Resolutions, []string{"720p", "1080p"}) ||
		!slices.Equal(options[1].Ratios, []string{"16:9", "9:16"}) {
		t.Fatalf("wrong Video options: %+v", options)
	}
	req = httptest.NewRequest(http.MethodPost, "/v1/tenant/models/"+route+"/video/generate",
		strings.NewReader(`{"prompt":"A red circle","seconds":6,"quality":"1080p"}`))
	req.Header.Set("Authorization", "Bearer "+secret)
	rec = httptest.NewRecorder()
	server.engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || store.Usage(user.ID, key.ID) != 0 {
		t.Fatalf("invalid Veo options reached reservation: %d %s", rec.Code, rec.Body.String())
	}
	_, err = store.Submit(identity, route, "video", "generate", "veo-fixture-key", []byte(`{"prompt":"A red circle","duration":4,"aspect_ratio":"portrait"}`))
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.Claim()
	if err != nil || claimed == nil {
		t.Fatalf("claim: %v", err)
	}

	endpoint, resource := vertexVeoEndpoint(credential, model)
	operation := strings.Replace(resource, "projects/fixture-project/", "projects/123456789/", 1) + "/operations/test-operation"
	pixels := []byte("\x00\x00\x00\x18ftypmp42fixture")
	starts, polls := 0, 0
	transport := codexSearchSIWCTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.Header.Get("X-Vertex-Fixture") != authID {
			t.Fatal("Vertex request did not use the scoped service account")
		}
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		var response string
		switch req.URL.String() {
		case endpoint + ":predictLongRunning":
			starts++
			if !bytes.Contains(raw, []byte(`"durationSeconds":4`)) || !bytes.Contains(raw, []byte(`"aspectRatio":"9:16"`)) {
				t.Fatalf("wrong Vertex request: %s", raw)
			}
			response = `{"name":"` + operation + `"}`
		case endpoint + ":fetchPredictOperation":
			polls++
			if string(raw) != `{"operationName":"`+operation+`"}` {
				t.Fatalf("wrong Vertex operation: %s", raw)
			}
			response = `{"name":"` + operation + `","done":true,"response":{"videos":[{"bytesBase64Encoded":"` +
				base64.StdEncoding.EncodeToString(pixels) + `"}]}}`
		default:
			t.Fatalf("unexpected Vertex request URL %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response)), Header: http.Header{}}, nil
	})
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(transport))
	first, cancel := context.WithCancel(ctx)
	first = context.WithValue(first, "cliproxy.roundtripper", http.RoundTripper(codexSearchSIWCTransport(func(req *http.Request) (*http.Response, error) {
		response, err := transport.RoundTrip(req)
		cancel()
		return response, err
	})))
	defer cancel()
	if _, _, id, err := server.tenantAPI.Executor(first, *claimed); id != operation || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected interruption after saving operation: id=%s err=%v", id, err)
	}
	persisted, err := store.GetJobForKey(user.ID, key.ID, claimed.ID)
	if err != nil || persisted.UpstreamAuthID != authID || persisted.UpstreamJobID != operation {
		t.Fatalf("operation receipt not persisted: %v", err)
	}
	out, units, _, err := server.tenantAPI.Executor(ctx, persisted)
	if err != nil || units != 4 || starts != 1 || polls != 1 {
		t.Fatalf("resume: starts=%d polls=%d units=%d err=%v", starts, polls, units, err)
	}
	var result struct {
		MediaID string `json:"media_id"`
	}
	if err := json.Unmarshal(out, &result); err != nil || result.MediaID == "" || bytes.Contains(out, []byte("bytesBase64Encoded")) {
		t.Fatalf("expected a stored media reference, got %s", out)
	}
	media, file, err := store.GetMedia(user.ID, key.ID, result.MediaID)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	video, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(video, pixels) || media.MIME != "video/mp4" {
		t.Fatalf("unexpected stored video %v %s", err, media.MIME)
	}
}

func TestVertexVeoValidatesOptionsAndMapsImage(t *testing.T) {
	body, seconds, err := vertexVeoPayload(map[string]any{"prompt": "Test", "seconds": "8", "resolution": "1080p",
		"reference_images": []any{"data:image/png;base64,AA=="}})
	if err != nil || seconds != 8 {
		t.Fatalf("video payload: %v", err)
	}
	data, _ := json.Marshal(body)
	if !bytes.Contains(data, []byte(`"image":{"bytesBase64Encoded":"AA==","mimeType":"image/png"}`)) {
		t.Fatalf("reference did not map to a Vertex input image: %s", data)
	}
	for _, options := range []map[string]any{
		{"prompt": "Test", "seconds": "5"},
		{"prompt": "Test", "seconds": "4", "resolution": "1080p"},
		{"prompt": "Test", "reference_images": []any{"https://example.com/ref.png"}},
		{"prompt": "Test", "aspect_ratio": "1:1"},
	} {
		if _, _, err := vertexVeoPayload(options); err == nil {
			t.Fatalf("accepted an unsupported request: %v", options)
		}
	}
}
