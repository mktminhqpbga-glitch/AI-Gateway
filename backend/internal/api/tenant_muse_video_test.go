package api

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
)

func TestMuseVideoPluginTenantRoute(t *testing.T) {
	for _, mode := range []string{"new", "existing"} {
		t.Run(mode, func(t *testing.T) { testMuseVideoPluginTenantRoute(t, mode) })
	}
}

func testMuseVideoPluginTenantRoute(t *testing.T, mode string) {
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
				ThreadID   string   `json:"thread_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil ||
				!strings.Contains(params.Prompt, "A red circle") ||
				!strings.Contains(params.Prompt, "[image1] is attachment 1. [image2] is attachment 2.") ||
				!slices.Equal(params.References, expected) {
				t.Error("worker did not receive references in the API's declared order")
			}
			if mode == "existing" {
				if action != "thread" || params.ThreadID != "owned-thread" ||
					!strings.Contains(params.Prompt, "assets from earlier in this conversation") {
					t.Error("worker did not receive the configured conversation")
				}
			} else if action != "" || params.ThreadID != "" {
				t.Error("a new job must use the default worker route")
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
	t.Setenv("MUSE_VIDEO_PLUGIN_THREADS", "")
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
	// Upload the two images in one order and request them in the opposite order.
	firstMedia, err := server.tenantAPI.Store.PutMedia(customer.User.ID, customer.Key.ID, "", bytes.NewReader(first), 100)
	if err != nil {
		t.Fatal(err)
	}
	secondMedia, err := server.tenantAPI.Store.PutMedia(customer.User.ID, customer.Key.ID, "", bytes.NewReader(second), 100)
	if err != nil {
		t.Fatal(err)
	}
	request := fmt.Sprintf(`{"prompt":"A red circle","seconds":"4","aspect_ratio":"9:16","resolution":"720p","references":[%q,%q]}`,
		secondMedia.ID, firstMedia.ID)
	if mode == "existing" {
		request = strings.TrimSuffix(request, "}") + `,"muse_conversation":"existing"}`
		denied := call(http.MethodPost, "/v1/tenant/models/"+customer.Models[0].ID+"/video/generate", customer.APIKey, request)
		if denied.Code != http.StatusForbidden || posts.Load() != 0 ||
			server.tenantAPI.Store.Usage(customer.User.ID, customer.Key.ID) != 0 {
			t.Fatalf("unbound request reached the worker or reserved quota: HTTP %d", denied.Code)
		}
		t.Setenv("MUSE_VIDEO_PLUGIN_THREADS", fmt.Sprintf(`{%q:"https://muse.ai/thread/owned-thread"}`, customer.Key.ID))
	}
	rec := call(http.MethodPost, "/v1/tenant/models/"+customer.Models[0].ID+"/video/generate", customer.APIKey, request)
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

func TestMuseConversationBindingsAreScoped(t *testing.T) {
	t.Setenv("MUSE_VIDEO_PLUGIN_THREADS", `{"key-a":"https://muse.ai/thread/owned-thread"}`)
	if id, err := resolveMuseConversation("existing", "key-a"); err != nil || id != "owned-thread" {
		t.Fatalf("own binding: got %q, %v", id, err)
	}
	if _, err := resolveMuseConversation("existing", "key-b"); err == nil {
		t.Fatal("unrelated key must not reuse another key's thread")
	}
	t.Setenv("MUSE_VIDEO_PLUGIN_THREADS", `{"key-a":"https://muse.ai/thread/owned-thread","key-b":"https://www.muse.ai/thread/owned-thread/"}`)
	if _, err := resolveMuseConversation("existing", "key-a"); err == nil {
		t.Fatal("shared binding must be rejected")
	}
	for _, link := range []string{
		"https://example.invalid/thread/abc", "http://muse.ai/thread/abc", "https://muse.ai/thread/new",
		"https://muse.ai/thread/a%2Fb", "https://muse.ai/thread/abc?share=true", "https://muse.ai:443/thread/abc",
	} {
		if id := museThreadFromURL(link); id != "" {
			t.Fatalf("accepted invalid conversation: %q", link)
		}
	}
}

func TestMuseVideoPluginConfigurationRejectsRemoteDestinations(t *testing.T) {
	t.Setenv("MUSE_VIDEO_PLUGIN_TOKEN", "test-worker-token-at-least-24-char")
	for _, address := range []string{"http://example.com:8765", "http://127.0.0.1:8765/path", "http://localhost:8765", "http://127.0.0.1:8765?bad=1"} {
		t.Setenv("MUSE_VIDEO_PLUGIN_URL", address)
		if configuredMuseVideoPlugin() != nil {
			t.Errorf("accepted invalid URL %q", address)
		}
	}
}
