package musedirect

import (
	"context"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClientIsolation(t *testing.T) {
	if _, err := exec.LookPath("bun"); err != nil {
		t.Skip("Bun unavailable")
	}
	var seen = make(chan bool, 5)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Method == http.MethodConnect && r.Host == "muse.ai:443" && r.Header.Get("Cookie") == ""
		w.WriteHeader(403)
	}))
	defer proxy.Close()
	file := filepath.Join(t.TempDir(), "accounts.json")
	key := strings.Repeat("b", 32)
	if err := os.WriteFile(file, []byte(`[{"id":"test","key_id":"`+key+`","daily_limit":1,"cookie":"test=fixture","proxy":"`+proxy.URL+`"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	var store tenantcli.Store
	c, err := Load(file, &store)
	if err != nil || len(store.MuseAccounts) != 1 {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r, err := c.invoke(ctx, t.TempDir(), request{Cookie: "test=fixture", Proxy: proxy.URL, Fresh: true, Kind: "text", Session: "test", Prompt: "hello"})
	if err != nil || r.State != "not_sent" {
		t.Fatal(err, r)
	}
	select {
	case good := <-seen:
		if !good {
			t.Fatal("cookie leaked")
		}
	default:
		t.Fatal("proxy bypass")
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file, &store); err == nil {
		t.Fatal("insecure config accepted")
	}
}
func TestVideoReferences(t *testing.T) {
	j := tenantcli.Job{Kind: "video", Snapshot: tenantcli.Model{UpstreamModel: "muse-http-video-extend"}, Input: []byte(`{"prompt":"tiếp tục","references":["one","two"],"source_media_id":"three"}`)}
	prompt, refs, err := promptFor(j)
	if err != nil || !strings.Contains(prompt, "Kéo dài") || !strings.Contains(prompt, "Ảnh tham chiếu 2") || strings.Join(refs, ",") != "one,two,three" {
		t.Fatal(err, prompt, refs)
	}
}
