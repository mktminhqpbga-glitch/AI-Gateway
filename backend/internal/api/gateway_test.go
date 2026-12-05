package api

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

func TestGatewayKeepsTenantKeysAndCoreAdministrationSeparate(t *testing.T) {
	const coreKey = "local-test-core-key"
	const adminKey = "local-test-admin-key"
	const videoModel = "grok-imagine-video"
	const upstreamModel = "gemini-2.5-pro"
	var chatCalls, rootCalls atomic.Int32
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v8/management/server/server-id" {
			if r.Header.Get("Authorization") != "Bearer "+adminKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"server_id":"official-test-core"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+coreKey {
			t.Error("unexpected credential reached the core")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			_, _ = fmt.Fprintf(w, `{"data":[{"id":%q,"owned_by":"google"},{"id":%q,"owned_by":"xai"}]}`, upstreamModel, videoModel)
		case "/v1/chat/completions":
			chatCalls.Add(1)
			body, err := io.ReadAll(r.Body)
			if err != nil || ojson.GetBytesNoCopy(body, "model").String() != upstreamModel {
				t.Error("core did not receive the configured model")
			}
			parts := ojson.GetBytesNoCopy(body, "messages.0.content")
			if parts.Get("0.text").String() == "Inspect these attachments" {
				want := []string{"text", "file", "image_url", "video_url", "text", "file", "image_url", "video_url", "text"}
				if len(parts.Array()) != len(want) {
					t.Errorf("multipart reached core with %d parts, want %d", len(parts.Array()), len(want))
				}
				for i, kind := range want {
					if parts.Get(fmt.Sprintf("%d.type", i)).String() != kind {
						t.Errorf("multipart part %d did not preserve %s", i, kind)
					}
				}
				if parts.Get("1.file.filename").String() != "a.pdf" || parts.Get("5.file.filename").String() != "b.pdf" ||
					parts.Get("4.text").String() != "Now compare the next set" || parts.Get("8.text").String() != "notes.txt\nExtra context" {
					t.Error("multipart lost filenames or text")
				}
			} else if parts.IsArray() {
				if len(body) <= 1_000_000 || parts.Get("1.file.filename").String() != "first.pdf" ||
					parts.Get("2.file.filename").String() != "second.pdf" {
					t.Error("the Gateway did not forward the large request with both files in order")
				}
			}
			_, _ = io.WriteString(w, `{"id":"response","choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop","index":0}],"usage":{"total_tokens":8}}`)
		case "/healthz":
			rootCalls.Add(1)
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		default:
			t.Errorf("unexpected core path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer core.Close()

	gateway, err := NewGateway(GatewayOptions{
		CoreAddress: core.URL, CoreKey: coreKey, StateConfigPath: filepath.Join(t.TempDir(), "config.yaml"),
		ConnectionTest: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gateway.Close() })
	store := gateway.server.tenantAPI.Store

	for _, test := range []struct {
		route, key string
		remote     bool
		status     int
	}{
		{"/healthz", coreKey, true, http.StatusOK},
		{"/v1/models", coreKey, true, http.StatusOK},
		{"/v8/management/tenants/users", "", false, http.StatusUnauthorized},
		{"/v8/management/tenants/users", coreKey, false, http.StatusUnauthorized},
		{"/v8/management/tenants/users", adminKey, true, http.StatusForbidden},
		{"/v8/management/server/server-id", adminKey, true, http.StatusForbidden},
		{"/v0/resource/plugins/muse/index.html", adminKey, true, http.StatusForbidden},
		{"/v8/management/tenants/users", adminKey, false, http.StatusOK},
		{"/v1/models", "agw_invalid", false, http.StatusUnauthorized},
	} {
		rec := gatewayRequest(gateway, http.MethodGet, test.route, test.key, "", test.remote)
		if rec.Code != test.status {
			t.Fatalf("GET %s got %d, want %d", test.route, rec.Code, test.status)
		}
	}
	if rootCalls.Load() != 1 {
		t.Fatal("the official health endpoint did not receive proxy traffic")
	}
	rec := gatewayRequest(gateway, http.MethodGet, "/v8/management/tenants/catalog", adminKey, "", false)
	catalog := ojson.GetBytesNoCopy(rec.Body.Bytes(), "data")
	if rec.Code != http.StatusOK || len(catalog.Array()) != 2 || catalog.Get("1.tenant_video_generation").Bool() {
		t.Fatal("catalog offered an unsupported tenant video route")
	}

	newAccount := fmt.Sprintf(`{"name":"Test","monthly_limit":20,"requests_per_minute":60,"models":[{"kind":"text","upstream_model":%q,"price_credits":1}]}`, upstreamModel)
	rec = gatewayRequest(gateway, http.MethodPost, "/v8/management/tenants/accounts", adminKey, newAccount, false)
	var account tenantcli.AccountCreated
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &account) != nil || len(account.Models) != 1 {
		t.Fatalf("could not create sample scoped account, got HTTP %d", rec.Code)
	}

	rec = gatewayRequest(gateway, http.MethodGet, "/v1/models", account.APIKey, "", true)
	if rec.Code != http.StatusOK || ojson.GetBytesNoCopy(rec.Body.Bytes(), "data.0.id").String() != account.Models[0].ID {
		t.Fatal("scoped key did not get its own model list")
	}
	rec = gatewayRequest(gateway, http.MethodGet, "/v1/models/"+videoModel, account.APIKey, "", true)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("scoped key read a model outside its grant: %d", rec.Code)
	}
	rec = gatewayRequest(gateway, http.MethodPost, "/v1/responses", account.APIKey, "{}", true)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("scoped key reached a native route: %d", rec.Code)
	}
	pdf := strings.Repeat("YWJj", 270_000)
	body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":[
		{"type":"text","text":"Compare the files"},
		{"type":"file","file":{"filename":"first.pdf","file_data":%q}},
		{"type":"file","file":{"filename":"second.pdf","file_data":"YWI="}}
	]}]}`, account.Models[0].ID, pdf)
	rec = gatewayRequest(gateway, http.MethodPost, "/v1/chat/completions", account.APIKey, body, true)
	if rec.Code != http.StatusOK || ojson.GetBytesNoCopy(rec.Body.Bytes(), "choices.0.message.content").String() != "OK" {
		t.Fatalf("tenant chat did not complete: HTTP %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("X-Tenant-Job-Id") == "" || store.Usage(account.User.ID, account.Key.ID) != 1 {
		t.Fatal("tenant call did not record exactly one charge")
	}

	var upload bytes.Buffer
	parts := multipart.NewWriter(&upload)
	addField := func(name, value string) {
		t.Helper()
		if err := parts.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	addFile := func(name, data string) {
		t.Helper()
		part, err := parts.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, data); err != nil {
			t.Fatal(err)
		}
	}
	addField("model", account.Models[0].ID)
	for i, prefix := range []string{"a", "b"} {
		addField("text", []string{"Inspect these attachments", "Now compare the next set"}[i])
		addFile(prefix+".pdf", "%PDF-1.6 fixture")
		addFile(prefix+".png", "\x89PNG\r\n\x1a\nfixture")
		addFile(prefix+".mp4", "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	}
	addFile("notes.txt", "Extra context")
	if err := parts.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/chat/completions", "/v1/tenant/models/" + account.Models[0].ID + "/text/generate"} {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(upload.Bytes()))
		req.Header.Set("Authorization", "Bearer "+account.APIKey)
		req.Header.Set("Content-Type", parts.FormDataContentType())
		req.Header.Set("Idempotency-Key", "gateway-test-batch-"+path)
		rec := httptest.NewRecorder()
		gateway.ServeHTTP(rec, req)
		want := http.StatusOK
		if path != "/v1/chat/completions" {
			want = http.StatusAccepted
		}
		if rec.Code != want {
			t.Fatalf("multipart %s got HTTP %d: %s", path, rec.Code, rec.Body)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for chatCalls.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if chatCalls.Load() != 3 {
		t.Fatal("both multipart requests must reach the core")
	}
	rec = gatewayRequest(gateway, http.MethodPost, "/v8/management/server/connection-test", adminKey,
		fmt.Sprintf(`{"model":%q,"kind":"text"}`, upstreamModel), false)
	if rec.Code != http.StatusOK || !ojson.GetBytesNoCopy(rec.Body.Bytes(), "ok").Bool() || chatCalls.Load() != 4 {
		t.Error("connection test did not execute through the core")
	}
	if err := store.RevokeKey(account.Key.ID); err != nil {
		t.Fatal(err)
	}
	rec = gatewayRequest(gateway, http.MethodGet, "/v1/models", account.APIKey, "", true)
	if rec.Code != http.StatusUnauthorized {
		t.Fatal("the revoked key fell through to the core")
	}
}

func TestGatewayMuseVideoUsesItsOwnWorker(t *testing.T) {
	const coreKey = "local-test-core-key"
	const adminKey = "local-test-admin-key"
	const token = "fixture-muse-worker-secret-only"
	var submissions atomic.Int32
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("Muse worker did not receive its own credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/login" {
			_, _ = io.WriteString(w, `{"state":"ready","desktop_available":true}`)
			return
		}
		id, suffix, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/jobs/"), "/")
		if !museVideoJobID.MatchString(id) {
			t.Error("invalid Muse job ID")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if suffix == "video" {
			_, _ = io.WriteString(w, "\x00\x00\x00\x18ftypmp42fixture")
			return
		}
		if r.Method == http.MethodPost {
			submissions.Add(1)
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed"}`, id)
	}))
	defer worker.Close()
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", worker.URL)
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", token)
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" && r.Header.Get("Authorization") == "Bearer "+coreKey {
			_, _ = io.WriteString(w, `{"data":[]}`)
		} else if r.URL.Path == "/v8/management/server/server-id" && r.Header.Get("Authorization") == "Bearer "+adminKey {
			_, _ = io.WriteString(w, `{"server_id":"fixture"}`)
		} else if r.URL.Path == "/v8/management/credentials" && r.Header.Get("Authorization") == "Bearer "+adminKey {
			if r.URL.Query().Has("page") || r.URL.Query().Has("page_size") {
				t.Error("core list must be fetched before Gateway pagination")
			}
			_, _ = io.WriteString(w, `{"files":[{"name":"codex.json","provider":"codex"}],"observed_at":"2026-01-01T00:00:00Z"}`)
		} else {
			t.Errorf("unexpected call to official core %s", r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer core.Close()

	gateway, err := NewGateway(GatewayOptions{
		CoreAddress: core.URL, CoreKey: coreKey, StateConfigPath: filepath.Join(t.TempDir(), "config.yaml"),
		MuseVideo: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gateway.Close() })
	rec := gatewayRequest(gateway, http.MethodGet, "/management/muse/", "", "", false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Mở đăng nhập Muse Web") {
		t.Fatalf("Muse account page is unavailable: HTTP %d", rec.Code)
	}
	rec = gatewayRequest(gateway, http.MethodGet, "/management/muse/", "", "", true)
	if rec.Code != http.StatusForbidden {
		t.Fatal("Muse account page should be local")
	}
	rec = gatewayRequest(gateway, http.MethodGet, "/v8/management/oauth/muse-video", adminKey, "", false)
	if rec.Code != http.StatusOK || ojson.GetBytesNoCopy(rec.Body.Bytes(), "state").String() != "ready" {
		t.Fatalf("Muse session did not come from the worker: %d %s", rec.Code, rec.Body)
	}
	rec = gatewayRequest(gateway, http.MethodGet, "/v8/management/credentials?page=2&page_size=1", adminKey, "", false)
	if rec.Code != http.StatusOK || ojson.GetBytesNoCopy(rec.Body.Bytes(), "total").Int() != 2 ||
		ojson.GetBytesNoCopy(rec.Body.Bytes(), "files.0.provider").String() != museVideoProvider ||
		strings.Contains(rec.Body.String(), token) {
		t.Fatalf("Gateway did not merge the Muse connection before pagination: %d %s", rec.Code, rec.Body)
	}
	accountBody := `{"name":"Muse test","monthly_limit":20,"requests_per_minute":60,"models":[{"kind":"video","upstream_model":"muse-web-video","price_credits":1}]}`
	rec = gatewayRequest(gateway, http.MethodPost, "/v8/management/tenants/accounts", adminKey, accountBody, false)
	var account tenantcli.AccountCreated
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &account) != nil || len(account.Models) != 1 {
		t.Fatalf("creating Muse route failed: %d %s", rec.Code, rec.Body)
	}
	rec = gatewayRequest(gateway, http.MethodPost, "/v1/tenant/models/"+account.Models[0].ID+"/video/generate", account.APIKey, `{"prompt":"cats"}`, true)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submitting Muse job failed: %d %s", rec.Code, rec.Body)
	}
	jobID := ojson.GetBytesNoCopy(rec.Body.Bytes(), "job_id").String()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		rec := gatewayRequest(gateway, http.MethodGet, "/v1/tenant/jobs/"+jobID, account.APIKey, "", true)
		if rec.Code != http.StatusOK {
			t.Fatalf("cannot read Muse job: HTTP %d", rec.Code)
		}
		result := ojson.GetBytesNoCopy(rec.Body.Bytes(), "@this")
		switch result.Get("status").String() {
		case "failed", "unknown":
			t.Fatalf("Muse job did not complete: %s", rec.Body)
		case "completed":
			media := gatewayRequest(gateway, http.MethodGet, result.Get("output.url").String(), account.APIKey, "", true)
			if submissions.Load() != 1 || media.Code != http.StatusOK || !strings.Contains(media.Body.String(), "ftypmp42") {
				t.Fatal("expected one submission and a scoped MP4")
			}
			return
		}
	}
	t.Fatal("timed out waiting for the Muse job")
}

func TestGatewayRejectsCutoverWithEnabledIntegratedVideo(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "tenant-platform", "tenants.db")
	store, err := tenantcli.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	err = store.UpsertModel(tenantcli.Model{
		ID: "legacy-grok", Kind: "video", Label: "Legacy Grok video", Provider: "xai",
		UpstreamModel: "grok-imagine-video", PoolID: "xai", MaxConcurrent: 1,
		PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true,
	})
	if closeErr := store.Close(); err != nil || closeErr != nil {
		t.Fatalf("prepare legacy video state: %v %v", err, closeErr)
	}
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer core.Close()
	gateway, err := NewGateway(GatewayOptions{CoreAddress: core.URL, CoreKey: "test-core-key", StateConfigPath: filepath.Join(dir, "config.yaml")})
	if gateway != nil {
		_ = gateway.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "legacy-grok") {
		t.Fatalf("expected a clear cutover block for the existing route, got %v", err)
	}
}

func gatewayRequest(gateway http.Handler, method, route, key, body string, remote bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, route, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1234"
	if remote {
		req.RemoteAddr = "192.0.2.100:5678"
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if method == http.MethodPost {
		req.Header.Set("Idempotency-Key", "gateway-contract-001")
	}
	rec := httptest.NewRecorder()
	gateway.ServeHTTP(rec, req)
	return rec
}
