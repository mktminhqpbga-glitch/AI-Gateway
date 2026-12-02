package management

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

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
