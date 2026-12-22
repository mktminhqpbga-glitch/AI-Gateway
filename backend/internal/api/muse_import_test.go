package api

import (
	"encoding/json"
	"fmt"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/musedirect"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMuseBatchLifecycle(t *testing.T) {
	t.Setenv("MANAGEMENT_PASSWORD", "test-local")
	path := filepath.Join(t.TempDir(), "accounts.json")
	t.Setenv("MUSE_HTTP_ACCOUNTS_FILE", path)
	server := newTestServer(t)
	server.tenantAPI.Stop()
	store := server.tenantAPI.Store
	const base = "/v8/management/tenants/"
	call := func(method, route, body, addr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, base+route, strings.NewReader(body))
		req.RemoteAddr = addr + ":1234"
		req.Header.Set("Authorization", "Bearer test-local")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.engine.ServeHTTP(rec, req)
		return rec
	}
	const local = "127.0.0.1"
	if rec := call("GET", "catalog?include_muse=true", "", local); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"muse-http-video"`) {
		t.Fatal("missing initial catalog", rec.Code)
	}
	rec := call("POST", "accounts", `{"name":"Muse studio","monthly_limit":200,"requests_per_minute":100,"models":[{"kind":"video","upstream_model":"muse-http-video","price_credits":1}]}`, local)
	if rec.Code != 201 {
		t.Fatal(rec.Code)
	}
	var created tenantcli.AccountCreated
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	ident, err := store.Authenticate(created.APIKey)
	if err != nil {
		t.Fatal("failed to create test customer")
	}
	model, err := store.DefaultModelForKey(ident.Key, "video")
	if err != nil || model.MaxConcurrent != 3 {
		t.Fatal(err, model)
	}
	const accounts = "muse-http/accounts"
	route := accounts + "/import/" + ident.Key.ID
	batch := func(start, count int) string {
		var a []string
		for i := start; i < start+count; i++ {
			a = append(a, fmt.Sprintf(`{"id":"clip-%03d","daily_limit":4,"cookie":"session=fixture-%03d","proxy":"http://127.0.0.1:9000"}`, i, i))
		}
		return "[" + strings.Join(a, ",") + "]"
	}
	if r := call("POST", route, batch(1, 1), "192.0.2.80"); r.Code != 403 {
		t.Fatal("remote import", r.Code)
	}
	if r := call("POST", route, batch(1, 257), local); r.Code != 400 {
		t.Fatal("oversize", r.Code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid batch committed")
	}
	if r := call("POST", route, batch(1, 100), local); r.Code != 201 {
		t.Fatal("import", r.Code, r.Body.String())
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("file permissions", err)
	}
	for _, bad := range []string{batch(99, 3), `[{"id":"new","cookie":"session=fixture-001","daily_limit":1}]`, `[{"id":"new","key_id":"other","cookie":"session=private","daily_limit":1}]`, `[{"id":"new","cookie":"session=private","daily_limit":1,"proxy":"http://localhost:65540"}]`} {
		r := call("POST", route, bad, local)
		if r.Code != 400 || strings.Contains(r.Body.String(), "session=") {
			t.Fatal("invalid batch accepted or secret leaked", r.Code)
		}
	}
	if r := call("PUT", accounts+"/clip-001", `{"paused":true,"limit":1}`, local); r.Code != 200 {
		t.Fatal(r.Code)
	}
	for i := 0; i < 5; i++ {
		_, err := store.Submit(ident, model.ID, "video", "generate", fmt.Sprintf("test-job-%d", i), []byte(`{"prompt":"offline"}`))
		if err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	var first *tenantcli.Job
	for i := 0; i < 3; i++ {
		j, err := store.Claim()
		if err != nil || j == nil || seen[j.UpstreamAuthID] || j.UpstreamAuthID == "clip-001" || !j.MuseNewTurn {
			t.Fatal("dispatch", i, err)
		}
		if i == 0 {
			first = j
		}
		seen[j.UpstreamAuthID] = true
	}
	if j, err := store.Claim(); err != nil || j != nil {
		t.Fatal("concurrency cap", err)
	}
	r := call("GET", accounts, "", local)
	if r.Code != 200 || strings.Contains(r.Body.String(), "fixture-") || strings.Contains(r.Body.String(), ":9000") || strings.Count(r.Body.String(), `"running":true`) != 3 {
		t.Fatal("report", r.Code)
	}
	if r := call("POST", route, batch(101, 156), local); r.Code != 201 {
		t.Fatal("second import", r.Code)
	}
	if err := store.Finish(first.ID, "completed", []byte(`{}`), 1, first.UpstreamJobID, ""); err != nil {
		t.Fatal(err)
	}
	if j, e := store.Claim(); e != nil || j == nil || seen[j.UpstreamAuthID] {
		t.Fatal("fair distribution", e)
	}
	var restored tenantcli.Store
	if _, e := musedirect.Load(path, &restored); e != nil || len(restored.MuseSnapshot()) != 256 {
		t.Fatal("reload", e)
	}
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	// A separate client must never overwrite a file changed by the operator.
	c, err := musedirect.Load(path, &restored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[ ]"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Import(store, ident.Key.ID, []byte(batch(257, 1))); err != tenantcli.ErrConflict {
		t.Fatal("stale config written", err)
	}
}
