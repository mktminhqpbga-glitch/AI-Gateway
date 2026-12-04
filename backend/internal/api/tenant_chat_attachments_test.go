package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestTenantChatAnalyzesMultipleAttachments(t *testing.T) {
	const upstreamModel = "gemini-2.5-flash-tenant-test"
	const authID = "tenant-chat-attachments-test"
	const chatPath = "/v1/chat/completions"
	videoData := strings.Repeat("abcd", 300_000)
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		parts := ojson.GetBytesNoCopy(raw, "contents.0.parts").Array()
		if len(parts) != 6 ||
			parts[0].Get("text").String() != "phân tích" ||
			parts[1].Get("inlineData.mime_type").String() != "image/png" ||
			parts[2].Get("inlineData.mime_type").String() != "application/pdf" ||
			parts[3].Get("inlineData.data").String() != "cGRmMg==" ||
			parts[4].Get("text").String() != "notes.txt\nhello" ||
			parts[5].Get("inlineData.mime_type").String() != "video/mp4" ||
			parts[5].Get("inlineData.data").String() != videoData {
			t.Errorf("upstream did not receive every part in order or received altered video data (parts=%d)", len(parts))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"Kịch bản mẫu"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`)
	}))
	defer upstream.Close()

	server := newTestServer(t)
	t.Cleanup(server.tenantAPI.Stop)
	manager := server.handlers.AuthManager
	manager.RegisterExecutor(executor.NewGeminiExecutor(server.cfg))
	if _, err := manager.Register(context.Background(), &coreauth.Auth{
		ID: authID, Provider: "gemini", Status: coreauth.StatusActive,
		Attributes: map[string]string{"base_url": upstream.URL, "api_key": "gemini-test"},
	}); err != nil {
		t.Fatal(err)
	}
	models := registry.GetGlobalRegistry()
	models.RegisterClient(authID, "gemini", []*registry.ModelInfo{{ID: upstreamModel, Type: "gemini"}})
	t.Cleanup(func() { models.UnregisterClient(authID) })

	store := server.tenantAPI.Store
	user, err := store.CreateUser("Attachment test", 10)
	if err != nil {
		t.Fatal(err)
	}
	key, secret, err := store.IssueKey(user.ID, 10, 60)
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []tenantcli.Model{
		{ID: "tenant-gemini", Kind: "text", Label: "Gemini", Provider: "gemini", UpstreamModel: upstreamModel, PoolID: "gemini", MaxConcurrent: 1, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true},
		{ID: "tenant-gpt", Kind: "text", Label: "GPT", Provider: "codex", UpstreamModel: "gpt-6-sol", PoolID: "codex", MaxConcurrent: 1, PriceCredits: 1, PricingUnit: "request", MaxUnits: 1, Enabled: true},
	} {
		if err := store.UpsertModel(model); err != nil {
			t.Fatal(err)
		}
		if err := store.Grant(user.ID, model.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	call := func(path, body, requestID string, chunked bool) *httptest.ResponseRecorder {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Idempotency-Key", requestID)
		if chunked {
			req.ContentLength = -1
			req.TransferEncoding = []string{"chunked"}
		}
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	body := `{"model":"tenant-gemini","messages":[{"role":"user","content":[
		{"type":"text","text":"phân tích"},
		{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}},
		{"type":"file","file":{"filename":"first.pdf","file_data":"data:application/pdf;base64,cGRmMQ=="}},
		{"type":"file","file":{"filename":"second.pdf","file_data":"cGRmMg=="}},
		{"type":"file","file":{"filename":"notes.txt","file_data":"aGVsbG8="}},
		{"type":"video_url","video_url":{"url":"data:video/mp4;base64,` + videoData + `"}}
	]}]}`
	bad := call(chatPath, strings.Replace(body, "tenant-gemini", "tenant-gpt", 1), "chat-video-gpt", false)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "Phân tích bằng khung hình") {
		t.Fatalf("expected help choosing the right input mode, got %d %s", bad.Code, bad.Body)
	}

	textOnly := `{"messages":[{"role":"user","content":"` + strings.Repeat("x", 1_000_001) + `"}]}`
	bad = call("/v1/tenant/models/tenant-gemini/text/generate", textOnly, "chat-text-limit", false)
	if bad.Code != http.StatusRequestEntityTooLarge || !strings.Contains(bad.Body.String(), "1 MB") {
		t.Fatalf("expected text-only size error, got %d %s", bad.Code, bad.Body)
	}
	oversized := strings.Repeat(" ", 20_000_001)
	for _, chunked := range []bool{false, true} {
		bad = call(chatPath, oversized, "chat-media-limit", chunked)
		if bad.Code != http.StatusRequestEntityTooLarge || !strings.Contains(bad.Body.String(), "20 MB") {
			t.Fatalf("expected media size error with chunked=%v, got %d %s", chunked, bad.Code, bad.Body)
		}
	}
	if store.Usage(user.ID, key.ID) != 0 || upstreamCalls.Load() != 0 {
		t.Fatal("invalid requests should never be sent or charged")
	}
	rec := call(chatPath, body, "chat-valid-gemini", false)
	if rec.Code != http.StatusOK || ojson.GetBytesNoCopy(rec.Body.Bytes(), "choices.0.message.content").String() != "Kịch bản mẫu" {
		t.Fatalf("expected a text response, got %d %s", rec.Code, rec.Body)
	}
	jobID := rec.Header().Get("X-Tenant-Job-Id")
	replay := call(chatPath, body, "chat-valid-gemini", false)
	if replay.Code != http.StatusOK || replay.Header().Get("X-Tenant-Job-Id") != jobID || upstreamCalls.Load() != 1 {
		t.Fatal("replaying the request should reuse the original completion")
	}
	if store.Usage(user.ID, key.ID) != 1 {
		t.Fatal("the successful request must be charged once")
	}
	job, err := store.GetJob("", jobID)
	if err != nil || job.InputBlobBytes <= 1_000_000 || !strings.Contains(string(job.Input), videoData) {
		t.Fatal("the large attachment input must be available in the admin task detail")
	}
	usage, err := store.TaskStorage()
	if err != nil || usage.Bytes < job.InputBlobBytes {
		t.Fatal("the large attachment must count towards task storage")
	}
	if err := store.PruneTasks(time.Now().Add(tenantcli.TaskRetention+time.Hour), tenantcli.TaskStorageLimit); err != nil {
		t.Fatal(err)
	}
	pruned, err := store.GetJob("", jobID)
	if err != nil || !pruned.ArchiveExpired || pruned.InputBlobBytes != 0 {
		t.Fatal("expired task attachments must be removed")
	}
}
