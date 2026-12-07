package management

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSourceUpdateReportsBlockedBranch(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AI_GATEWAY_UPDATE_DIR", dir)
	status := sourceUpdateStatus{
		Current: strings.Repeat("a", 40), Latest: strings.Repeat("b", 40),
		State: "blocked", Branch: "work", Reason: "non_fast_forward",
	}
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/", (&Handler{}).SourceUpdate)
	router.POST("/", (&Handler{}).SourceUpdate)
	request := func(method, content string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/", strings.NewReader(content))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:4567"
		router.ServeHTTP(recorder, req)
		return recorder
	}
	resp := request(http.MethodGet, "")
	var received sourceUpdateStatus
	if err := json.Unmarshal(resp.Body.Bytes(), &received); err != nil || resp.Code != http.StatusOK ||
		resp.Header().Get("Cache-Control") != "no-store" || received != status {
		t.Fatalf("unexpected update status HTTP %d, body=%s, err=%v", resp.Code, resp.Body.String(), err)
	}
	if resp := request(http.MethodPost, `{"commit":"`+status.Latest+`"}`); resp.Code != http.StatusConflict {
		t.Fatalf("request for a blocked commit returned HTTP %d", resp.Code)
	}
}

func TestSourceUpdateQueuesOnlyTheAdvertisedCommit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AI_GATEWAY_UPDATE_DIR", dir)
	current, latest := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(
		`{"current":"`+current+`","latest":"`+latest+`","state":"idle"}`), 0600); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/", (&Handler{}).SourceUpdate)
	request := func(remote, commit string) int {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"commit":"`+commit+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remote
		router.ServeHTTP(recorder, req)
		return recorder.Code
	}
	for _, test := range []struct {
		remote, commit string
		status         int
	}{
		{"192.0.2.5:4567", latest, http.StatusNotFound},
		{"127.0.0.1:4567", "main", http.StatusBadRequest},
		{"127.0.0.1:4567", current, http.StatusConflict},
		{"127.0.0.1:4567", latest, http.StatusAccepted},
		{"127.0.0.1:4567", latest, http.StatusConflict},
	} {
		if status := request(test.remote, test.commit); status != test.status {
			t.Fatalf("got HTTP %d, want %d", status, test.status)
		}
	}
	pending, err := os.ReadFile(filepath.Join(dir, "request"))
	if err != nil || string(pending) != latest+"\n" {
		t.Fatal("expected exactly the advertised commit in the pending request")
	}
}
