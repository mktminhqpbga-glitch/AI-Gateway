package tenantcli

import (
	"errors"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeamScopeAndBudget(t *testing.T) {
	s := openTest(t)
	_, i, _ := seedTest(t, s)
	_, other, _ := seedTest(t, s)
	team := Team{Knowledge: "brand", Members: []Employee{{ID: "writer", Model: "codex-text", Identity: "Mai", Budget: 2, Skills: "write", Memory: "blue", Soul: "plain", Project: "Film"}}}
	if err := s.saveTeam(i, team); err != nil {
		t.Fatal(err)
	}
	if err := s.saveTeam(i, team); !errors.Is(err, ErrConflict) {
		t.Fatal("stale profile", err)
	}
	run := func(who *Identity, k string) (Job, error) {
		return s.submitFor(who, "codex-text", "text", "generate", k, []byte(`{"prompt":"hello"}`), "writer")
	}
	if _, err := run(other, "unique-01"); !errors.Is(err, ErrForbidden) {
		t.Fatal("cross tenant", err)
	}
	j, err := run(i, "unique-01")
	if err != nil || j.EmployeeID != "writer" || !strings.Contains(string(j.Input), "brand") || !strings.Contains(string(j.Input), "blue") {
		t.Fatal(err, j)
	}
	if r, err := run(i, "unique-01"); err != nil || r.ID != j.ID {
		t.Fatal("duplicate", err)
	}
	if _, err := run(i, "unique-02"); !errors.Is(err, ErrQuota) {
		t.Fatal("budget", err)
	}
}

func TestTeamAPI(t *testing.T) {
	s := openTest(t)
	_, _, token := seedTest(t, s)
	_, _, other := seedTest(t, s)
	r := gin.New()
	a := NewAPI(s, nil)
	a.ClientRoutes(r.Group("/v1/tenant"))
	call := func(method, path, auth, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/v1/tenant/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+auth)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "team-test-1")
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	call("GET", "team", "bad", "", 401)
	profile := `{"version":0,"members":[{"id":"emp-writer","identity":"Mai","model":"codex-text","budget":3,"project":"film"}]}`
	call("PUT", "team", token, profile, 200)
	call("PUT", "team", token, profile, 409)
	if !strings.Contains(call("GET", "team", token, "", 200), "Mai") || strings.Contains(call("GET", "team", other, "", 200), "Mai") {
		t.Fatal("scope")
	}
	call("POST", "models/codex-text/text/generate?employee=emp-writer", token, `{"prompt":"draft"}`, 202)
	if !strings.Contains(call("GET", "jobs", token, "", 200), "emp-writer") {
		t.Fatal("team task not listed")
	}
}
