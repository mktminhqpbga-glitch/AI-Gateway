package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
)

func TestGatewayChatWorkspace(t *testing.T) {
	const base = "/v0/management/tenants/workspace"
	var disconnected atomic.Bool
	var calls atomic.Int32
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v8/management/server/server-id" {
			if r.Header.Get("Authorization") != "Bearer admin" {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `{"server_id":"test"}`)
			return
		}
		if r.Header.Get("Authorization") != "Bearer core" {
			t.Error("unexpected credential")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			if disconnected.Load() {
				io.WriteString(w, `{"data":[{"id":"demo-a","owned_by":"gemini"}]}`)
				return
			}
			io.WriteString(w, `{"data":[{"id":"demo-a","owned_by":"gemini"},{"id":"vendor/demo-b","owned_by":"anthropic"},{"id":"gpt-image-2","owned_by":"openai"}]}`)
		case "/v1/chat/completions":
			calls.Add(1)
			data, _ := io.ReadAll(r.Body)
			if ojson.GetBytesNoCopy(data, "model").String() != "vendor/demo-b" {
				t.Error("wrong model")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"OK","role":"assistant"}}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer core.Close()
	g, err := NewGateway(GatewayOptions{CoreAddress: core.URL, CoreKey: "core", StateConfigPath: filepath.Join(t.TempDir(), "config.yaml")})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	req := func(method, path, key, body string, status int) string {
		t.Helper()
		r := gatewayRequest(g.Handler, method, path, key, body, false)
		if r.Code != status {
			t.Fatalf("%s %s: %d want %d: %s", method, path, r.Code, status, r.Body.String())
		}
		return r.Body.String()
	}
	req("POST", base+"/open", "wrong", "", 401)
	if r := gatewayRequest(g.Handler, "POST", base+"/open", "admin", "", true); r.Code != 403 {
		t.Fatal("remote management")
	}
	req("POST", base+"/open", "admin", "", 204)
	models := req("GET", base+"/models?available=true", "admin", "", 200)
	var id string
	for _, m := range ojson.Get(models, "data").Array() {
		if m.Get("label").String() == "vendor/demo-b" {
			id = m.Get("id").String()
		}
	}
	if id == "" || ojson.Get(models, "data.#").Int() != 3 || calls.Load() != 0 {
		t.Fatal(models)
	}
	store := g.server.tenantAPI.Store
	u, err := store.CreateUser("customer", 100)
	if err != nil {
		t.Fatal(err)
	}
	_, secret, err := store.IssueKey(u.ID, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	req("POST", base+"/open", secret, "", 501)
	customer := req("GET", "/v1/tenant/models", secret, "", 200)
	if ojson.Get(customer, "data.#").Int() != 0 {
		t.Fatal("workspace model exposed")
	}
	body := fmt.Sprintf(`{"title":"Chat","model":%q}`, id)
	req("POST", "/v1/tenant/conversations", secret, body, 403)
	room := req("POST", base+"/conversations", "admin", body, 200)
	rid := ojson.Get(room, "id").String()
	req("GET", "/v1/tenant/conversations/"+rid, secret, "", 404)
	req("POST", base+"/models/"+id+"/text/generate?conversation="+rid, "admin", `{"prompt":"hello"}`, 202)
	var result string
	for start := time.Now(); time.Since(start) < 5*time.Second; {
		result = req("GET", base+"/conversations/"+rid, "admin", "", 200)
		if ojson.Get(result, "turns.0.status").String() == "completed" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if ojson.Get(result, "turns.0.status").String() != "completed" || ojson.Get(result, "room.model").String() != id || calls.Load() != 1 {
		t.Fatal(result)
	}
	disconnected.Store(true)
	req("POST", base+"/open", "admin", "", 204)
	req("POST", base+"/conversations", "admin", body, 403)
	if calls.Load() != 1 {
		t.Fatal("unexpected resend")
	}
}
