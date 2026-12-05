package api

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

func TestMuseVideoPluginTenantRoute(t *testing.T) {
	const token = "test-muse-worker-token-long"
	var posts atomic.Int32
	created := make(chan string, 1)
	first := []byte("\x89PNG\r\n\x1a\nfirst")
	second := []byte("\xff\xd8\xffsecond")
	expected := []string{"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(second),
		"data:image/png;base64," + base64.StdEncoding.EncodeToString(first)}
	mp4 := []byte("\x00\x00\x00\x18ftypmp42fixture")
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("worker did not receive its dedicated credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/login" {
			_, _ = fmt.Fprint(w, `{"state":"ready"}`)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/jobs/")
		id, action, _ := strings.Cut(path, "/")
		if !museVideoJobID.MatchString(id) {
			t.Errorf("invalid plugin job ID %q", id)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			var params struct {
				Prompt     string   `json:"prompt"`
				References []string `json:"references"`
			}
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil ||
				!strings.Contains(params.Prompt, "A red circle") ||
				!strings.Contains(params.Prompt, "seconds=4, aspect_ratio=9:16, resolution=720p") ||
				!strings.Contains(params.Prompt, "[image1] is attachment 1. [image2] is attachment 2.") ||
				!slices.Equal(params.References, expected) {
				t.Error("worker did not receive media settings or references in the API's declared order")
			}
			if posts.Add(1) != 1 {
				t.Error("job was submitted more than once")
			}
			created <- id
			// Simulate loss of the receipt: the GET path can still find the job.
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if action == "video" {
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed"}`, id)
	}))
	defer worker.Close()
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", token)
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", worker.URL)
	t.Setenv("MANAGEMENT_PASSWORD", "local-test")
	server := newTestServer(t)
	t.Cleanup(server.tenantAPI.Stop)

	call := func(method, path, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:9000"
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "muse-video-test")
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	catalog := call(http.MethodGet, "/v0/management/tenants/catalog", "local-test", "")
	if catalog.Code != http.StatusOK || !strings.Contains(catalog.Body.String(), museVideoModel) {
		t.Fatalf("missing Muse video catalog entry: %d %s", catalog.Code, catalog.Body)
	}
	account := call(http.MethodPost, "/v0/management/tenants/accounts", "local-test",
		`{"name":"Muse customer","monthly_limit":10,"requests_per_minute":60,"models":[{"kind":"video","upstream_model":"muse-web-video","price_credits":2}]}`)
	var customer tenantcli.AccountCreated
	if account.Code != http.StatusCreated || json.Unmarshal(account.Body.Bytes(), &customer) != nil || len(customer.Models) != 1 {
		t.Fatalf("creating Muse customer failed: HTTP %d", account.Code)
	}
	capabilities := call(http.MethodGet, "/v1/tenant/capabilities", customer.APIKey, "")
	var routes struct {
		Data []struct {
			Generate   bool
			References bool
		}
	}
	if capabilities.Code != http.StatusOK || json.Unmarshal(capabilities.Body.Bytes(), &routes) != nil ||
		len(routes.Data) != 1 || !routes.Data[0].Generate || !routes.Data[0].References {
		t.Fatalf("Muse video capability must advertise image references: %s", capabilities.Body)
	}
	models := call(http.MethodGet, "/v1/tenant/models?available=true", customer.APIKey, "")
	if models.Code != http.StatusOK || !bytes.Contains(models.Body.Bytes(), []byte(`"field":"museSeconds"`)) ||
		bytes.Contains(models.Body.Bytes(), []byte(`"durationResolutionMap"`)) {
		t.Fatalf("Muse should expose prompt preferences, got %d %s", models.Code, models.Body)
	}
	endpoint := "/v1/tenant/models/" + customer.Models[0].ID + "/video/generate"
	invalid := call(http.MethodPost, endpoint, customer.APIKey, `{"prompt":"Test","duration":16}`)
	if invalid.Code != http.StatusBadRequest || posts.Load() != 0 || server.tenantAPI.Store.Usage(customer.User.ID, customer.Key.ID) != 0 {
		t.Fatalf("invalid media settings must fail before dispatch or reservation, got %d %s", invalid.Code, invalid.Body)
	}
	// Upload the two images in one order and request them in the opposite order.
	firstMedia, err := server.tenantAPI.Store.PutMedia(customer.User.ID, customer.Key.ID, "", bytes.NewReader(first), 100)
	if err != nil {
		t.Fatal(err)
	}
	secondMedia, err := server.tenantAPI.Store.PutMedia(customer.User.ID, customer.Key.ID, "", bytes.NewReader(second), 100)
	if err != nil {
		t.Fatal(err)
	}
	request := fmt.Sprintf(`{"prompt":"A red circle","duration":4,"aspect_ratio":"9:16","quality":"720p","references":[%q,%q]}`,
		secondMedia.ID, firstMedia.ID)
	rec := call(http.MethodPost, endpoint, customer.APIKey, request)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submitting Muse job failed: HTTP %d %s", rec.Code, rec.Body)
	}

	var id string
	select {
	case id = <-created:
	case <-time.After(5 * time.Second):
		t.Fatal("Muse plugin did not receive a job")
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		rec = call(http.MethodGet, "/v1/tenant/jobs/"+id, customer.APIKey, "")
		var result struct {
			Status string               `json:"status"`
			Output struct{ URL string } `json:"output"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Status == "failed" || result.Status == "unknown" {
			t.Fatalf("Muse job failed: %s", rec.Body)
		}
		if result.Status != "completed" {
			continue
		}
		media := call(http.MethodGet, result.Output.URL, customer.APIKey, "")
		if media.Code != 200 || !bytes.Equal(media.Body.Bytes(), mp4) {
			t.Fatalf("download failed: %d", media.Code)
		}
		if denied := call(http.MethodGet, result.Output.URL, "invalid", ""); denied.Code != 401 {
			t.Fatalf("unauthenticated download HTTP %d", denied.Code)
		}
		if used := server.tenantAPI.Store.Usage(customer.User.ID, customer.Key.ID); used != 2 {
			t.Fatalf("expected one charged request, got %d credits", used)
		}
		return
	}
	t.Fatal("Muse job did not complete")
}

func TestMuseVideoCredentialsFollowVerifiedSession(t *testing.T) {
	const token = "fixture-muse-credential-token"
	var ready atomic.Bool
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Method != http.MethodGet || r.URL.Path != "/login" {
			t.Errorf("unexpected request to worker: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if ready.Load() {
			_, _ = fmt.Fprint(w, `{"state":"ready","token":"sensitive-fixture","desktop_available":true}`)
		} else {
			_, _ = fmt.Fprint(w, `{"state":"needs_login"}`)
		}
	}))
	defer worker.Close()
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", worker.URL)
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", token)
	t.Setenv("MANAGEMENT_PASSWORD", "local-test")
	server := newTestServer(t)
	t.Cleanup(server.tenantAPI.Stop)
	get := func(path, key string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:9000"
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	const list = "/v8/management/credentials?name=" + museVideoCredentialName + "&page=1&page_size=1"
	var response struct {
		Files []struct {
			ID          string `json:"id"`
			Index       string `json:"auth_index"`
			Provider    string `json:"provider"`
			Status      string `json:"status"`
			RuntimeOnly bool   `json:"runtime_only"`
		} `json:"files"`
		Total int `json:"total"`
	}
	rec := get(list, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected management authentication, got %d", rec.Code)
	}
	rec = get(list, "local-test")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.Total != 0 {
		t.Fatalf("unverified profile was listed: %d %s", rec.Code, rec.Body)
	}

	ready.Store(true)
	rec = get(list, "local-test")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.Total != 1 || len(response.Files) != 1 {
		t.Fatalf("verified profile was not listed: %d %s", rec.Code, rec.Body)
	}
	credential := response.Files[0]
	if credential.ID != museVideoCredentialName || credential.Index == "" || credential.Provider != museVideoProvider ||
		credential.Status != "active" || !credential.RuntimeOnly ||
		strings.Contains(rec.Body.String(), "sensitive-fixture") || strings.Contains(rec.Body.String(), token) {
		t.Fatalf("invalid credential metadata: %s", rec.Body)
	}
	models := "/v8/management/credentials/models?name=" + museVideoCredentialName
	if rec = get(models, "local-test"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"type":"video"`) {
		t.Fatalf("Muse Video model was not exposed: %d %s", rec.Code, rec.Body)
	}
	ready.Store(false)
	if rec = get(list, "local-test"); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.Total != 0 {
		t.Fatalf("expired session was still listed: %d %s", rec.Code, rec.Body)
	}
	if rec = get(models, "local-test"); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), museVideoModel) {
		t.Fatalf("expired session still has available models: %d %s", rec.Code, rec.Body)
	}
}

func TestMuseVideoPluginConfigurationRejectsRemoteDestinations(t *testing.T) {
	s := &Server{}
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", "test-worker-token-at-least-24-char")
	for _, address := range []string{"http://example.com:8765", "http://127.0.0.1:8765/path", "http://localhost:8765", "http://127.0.0.1:8765?bad=1"} {
		t.Setenv("MUSE_VIDEO_PLUGIN_URL", address)
		if s.configuredMuseVideoPlugin() != nil {
			t.Errorf("accepted invalid URL %q", address)
		}
	}
}

func TestMuseVideoPluginDiscoversLocalWorkerDuringRuntime(t *testing.T) {
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", "")
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", "")
	directory := t.TempDir()
	server := &Server{configFilePath: filepath.Join(directory, "config.yaml")}
	if server.configuredMuseVideoPlugin() != nil {
		t.Fatal("worker appeared before setup")
	}
	workerState := filepath.Join(directory, "muse-video")
	if err := os.Mkdir(workerState, 0700); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(workerState, "plugin.token")
	token := strings.Repeat("ab", 32)
	if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if worker := server.configuredMuseVideoPlugin(); worker == nil || worker.token != token || worker.url != museVideoLocalURL {
		t.Fatal("Gateway did not discover the private worker token")
	}
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", "http://127.0.0.1:8766")
	if server.configuredMuseVideoPlugin() != nil {
		t.Fatal("incomplete explicit configuration silently fell back to the token file")
	}
	const explicit = "explicit-test-token-at-least-24-char"
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", explicit)
	if worker := server.configuredMuseVideoPlugin(); worker == nil || worker.token != explicit || worker.url != "http://127.0.0.1:8766" {
		t.Fatal("explicit worker configuration did not take precedence")
	}
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", "")
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", "")
	if err := os.Chmod(tokenPath, 0644); err != nil {
		t.Fatal(err)
	}
	if server.configuredMuseVideoPlugin() != nil {
		t.Fatal("accepted a token readable by other users")
	}
}

func TestMuseVideoLoginManagementRoute(t *testing.T) {
	const token = "test-muse-worker-token-long"
	var starts atomic.Int32
	var loginStatus atomic.Value
	loginStatus.Store("open")
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/login" {
			t.Error("incorrect worker request scope")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			if starts.Add(1) == 1 {
				w.WriteHeader(http.StatusAccepted)
			} else {
				w.WriteHeader(http.StatusConflict)
			}
			_, _ = fmt.Fprint(w, `{"state":"queued"}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"state":%q,"desktop_available":false}`, loginStatus.Load())
	}))
	defer worker.Close()
	t.Setenv("MANAGEMENT_PASSWORD", "muse-local-admin")
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", "")
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", token)
	server := newTestServer(t)

	call := func(method, remote, key string, wantStatus int, wantState string) {
		t.Helper()
		req := httptest.NewRequest(method, "/v8/management/oauth/muse-video", nil)
		req.RemoteAddr = remote
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		if rec.Code != wantStatus || (wantState != "" && !strings.Contains(rec.Body.String(), wantState)) {
			t.Fatalf("%s %s: HTTP %d, expected %d (%s): %s", method, remote, rec.Code, wantStatus, wantState, rec.Body)
		}
	}
	const local = "127.0.0.1:3456"
	call(http.MethodGet, local, "muse-local-admin", http.StatusOK, "unconfigured")
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", worker.URL)
	call(http.MethodPost, local, "", http.StatusUnauthorized, "")
	call(http.MethodPost, "192.0.2.5:3456", "muse-local-admin", http.StatusForbidden, "")
	call(http.MethodGet, local, "muse-local-admin", http.StatusOK, "open")
	for _, state := range []string{"verifying", "ready", "needs_login", "proxy_failed", "session_unverified", "desktop_required"} {
		loginStatus.Store(state)
		call(http.MethodGet, local, "muse-local-admin", http.StatusOK, state)
	}
	call(http.MethodPost, local, "muse-local-admin", http.StatusAccepted, "queued")
	call(http.MethodPost, local, "muse-local-admin", http.StatusConflict, "queued")
	if starts.Load() != 2 {
		t.Fatal("login requests escaped the local management boundary")
	}
}

func TestMuseVideoLoginStartsWorkerAndQueuesLogin(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("the managed Muse worker requires macOS or Linux")
	}
	if _, err := museWorkerPython(); err != nil {
		t.Skip("Python is required to exercise the Muse worker launcher")
	}
	t.Setenv("DISPLAY", ":test")
	t.Setenv("MUSE_VIDEO_PLUGIN_URL", "")
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", "")
	t.Setenv("MANAGEMENT_PASSWORD", "muse-local-admin")
	token := strings.Repeat("ab", 32)
	var logins atomic.Int32
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login" || r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodPost {
			logins.Add(1)
			w.WriteHeader(http.StatusAccepted)
		}
		state := "idle"
		if logins.Load() != 0 {
			state = "queued"
		}
		_, _ = fmt.Fprintf(w, `{"state":%q}`, state)
	}))
	defer worker.Close()
	server := newTestServer(t)
	repo := t.TempDir()
	server.configFilePath = filepath.Join(repo, "config.yaml")
	if err := os.WriteFile(server.configFilePath, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(repo, "plugins", "muse-video", "start.py")
	if err := os.MkdirAll(filepath.Dir(launcher), 0700); err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf(`import os
from pathlib import Path
import sys
import time

assert sys.argv[2:] == ["--managed"]
time.sleep(0.25)
os.umask(0o077)
state = Path(sys.argv[1]).parent / "muse-video"
(state / "plugin.token").write_text(%q)
(state / "plugin.port").write_text(%q)
`, token, strings.TrimPrefix(worker.URL, "http://127.0.0.1:"))
	if err := os.WriteFile(launcher, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(method string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v8/management/oauth/muse-video", nil)
		req.RemoteAddr = "127.0.0.1:3456"
		req.Header.Set("Authorization", "Bearer muse-local-admin")
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	if rec := call(http.MethodGet); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"can_start_worker":true`) {
		t.Fatalf("worker start not offered: %d %s", rec.Code, rec.Body)
	}
	for range 2 {
		if rec := call(http.MethodPost); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"worker_starting"`) {
			t.Fatalf("worker did not start: %d %s", rec.Code, rec.Body)
		}
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if rec := call(http.MethodGet); rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"queued"`) {
			if logins.Load() != 1 {
				t.Fatalf("expected one login request, got %d", logins.Load())
			}
			return
		}
	}
	t.Fatalf("login was not queued: %s", call(http.MethodGet).Body)
}
