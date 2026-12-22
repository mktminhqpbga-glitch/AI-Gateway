package tenantcli

import (
	"errors"
	"fmt"
	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	bolt "go.etcd.io/bbolt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConversationResumeAndScope(t *testing.T) {
	s, i, m := museSetup(t, "muse-http-chat")
	s.museAccounts[1].Daily = 3
	if _, err := s.changeThread(i.Key.ID, "", conversation{Title: "bad", Account: "other"}); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	r, err := s.changeThread(i.Key.ID, "", conversation{Title: "First", Account: "two"})
	if err != nil {
		t.Fatal(err)
	}
	send := func(k string) (Job, error) {
		return s.submitBound(i, m.ID, m.Kind, "generate", k, []byte(`{"prompt":"repeat"}`), "", bindThread(r.ID, "repeat"))
	}
	first, err := send("question-1")
	if err != nil {
		t.Fatal(err)
	}
	if again, e := send("question-1"); e != nil || first.ID != again.ID {
		t.Fatal("duplicate", e)
	}
	if _, e := send("question-2"); !errors.Is(e, ErrConflict) {
		t.Fatal("overlap", e)
	}
	j, e := s.Claim()
	if e != nil || j == nil || j.MuseTurn != 1 || j.UpstreamAuthID != "two" {
		t.Fatal(j, e)
	}
	session := j.UpstreamJobID
	if e := s.Finish(j.ID, "completed", []byte("{}"), 1, session, ""); e != nil {
		t.Fatal(e)
	}
	if _, err = send("question-2"); err != nil {
		t.Fatal(err)
	}
	j, e = s.Claim()
	if e != nil || j == nil || j.MuseTurn != 2 || j.UpstreamAuthID != "two" || j.UpstreamJobID != session || !j.MuseNewTurn {
		t.Fatal(j, e)
	}
	if e = s.RestoreInterrupted(); e != nil {
		t.Fatal(e)
	}
	j, e = s.Claim()
	if e != nil || j == nil || j.MuseTurn != 2 || j.MuseNewTurn || j.UpstreamJobID != session {
		t.Fatal(j, e)
	}
	if e := s.Finish(j.ID, "unknown", nil, 0, "", ""); e != nil {
		t.Fatal(e)
	}
	if _, e = send("question-3"); !errors.Is(e, ErrConflict) {
		t.Fatal("unknown bypass", e)
	}
	if _, e = s.changeThread(i.Key.ID, r.ID, r); !errors.Is(e, ErrConflict) {
		t.Fatal("stale edit", e)
	}
	if e = s.db.View(func(tx *bolt.Tx) error {
		if _, e := threadFor(tx, "other", r.ID); e == nil {
			t.Fatal("cross-key access")
		}
		row, e := threadFor(tx, i.Key.ID, r.ID)
		if len(row.Jobs) != 2 {
			t.Fatal(row)
		}
		return e
	}); e != nil {
		t.Fatal(e)
	}
}
func TestConversationQuotaAndRetention(t *testing.T) {
	s, i, m := museSetup(t, "muse-http-chat")
	r, e := s.changeThread(i.Key.ID, "", conversation{Title: "Auto"})
	if e != nil {
		t.Fatal(e)
	}
	send := func(k string) Job {
		j, err := s.submitBound(i, m.ID, m.Kind, "generate", k, []byte(`{"prompt":"what"}`), "", bindThread(r.ID, "what"))
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	first := send("question-1")
	j, e := s.Claim()
	if e != nil || j == nil || j.UpstreamAuthID != "one" {
		t.Fatal(j, e)
	}
	if e = s.Finish(j.ID, "completed", []byte("{}"), 1, j.UpstreamJobID, ""); e != nil {
		t.Fatal(e)
	}
	if e = s.PruneTasks(time.Now().Add(90*time.Hour), TaskStorageLimit); e != nil {
		t.Fatal(e)
	}
	if old, e := s.GetJob(i.User.ID, first.ID); e != nil || old.Brief != "" {
		t.Fatal("prompt retained", e)
	}
	next := send("question-2")
	if next.UpstreamAuthID != "one" {
		t.Fatal("not pinned")
	}
	if _, e = s.Submit(i, m.ID, m.Kind, "generate", "other-task", []byte(`{"prompt":"other"}`)); e != nil {
		t.Fatal(e)
	}
	other, e := s.Claim()
	if e != nil || other == nil || other.ID == next.ID || other.UpstreamAuthID != "two" {
		t.Fatal(other, e)
	}
	if _, e = s.CancelQueuedForKey(i.User.ID, i.Key.ID, next.ID); e != nil {
		t.Fatal(e)
	}
	if third := send("question-3"); third.MuseTurn != 2 {
		t.Fatal("cancel advanced turn")
	}
}
func TestConversationDocuments(t *testing.T) {
	s, i, m := museSetup(t, "muse-http-chat")
	for _, v := range []string{"test.pdf", "test.exe", "test.json"} {
		if _, e := s.PutDocument(i.User.ID, i.Key.ID, "", v, strings.NewReader("bad")); e == nil {
			t.Fatal(v)
		}
	}
	for n, k := range []string{"foreign", i.Key.ID} {
		doc, e := s.PutDocument(i.User.ID, k, "", "report.csv", strings.NewReader("a,b"))
		if e != nil {
			t.Fatal(e)
		}
		_, e = s.Submit(i, m.ID, m.Kind, "generate", fmt.Sprintf("chat-doc-%d", n), []byte(fmt.Sprintf(`{"prompt":"summary","references":["%s"]}`, doc.ID)))
		if (e == nil) != (k == i.Key.ID) {
			t.Fatal(k, e)
		}
	}
}

func TestConversationHTTP(t *testing.T) {
	s := openTest(t)
	user, identity, secret := seedTest(t, s)
	_, other, e := s.IssueKey(user.ID, 10, 60)
	if e != nil {
		t.Fatal(e)
	}
	s.ReplaceMuseAccounts([]MuseAccount{{ID: "mine", KeyID: identity.Key.ID, Daily: 10}, {ID: "hidden", KeyID: "other", Daily: 3}})
	router := gin.New()
	NewAPI(s, nil).ClientRoutes(router.Group("/v1/tenant"))
	call := func(method, path, token, body string, code int) string {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/v1/tenant/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", "conversation-q1")
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s got %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	var r conversation
	if e := json.Unmarshal([]byte(call("POST", "conversations", secret, `{"title":"Chats"}`, 200)), &r); e != nil || r.ID == "" {
		t.Fatal(e, r)
	}
	path := "conversations/" + r.ID
	call("GET", path, other, "", 404)
	list := call("GET", "conversations", secret, "", 200)
	if strings.Contains(list, "hidden") || !strings.Contains(list, "mine") {
		t.Fatal("account scope")
	}
	send := "models/codex-text/text/generate?conversation=" + r.ID
	for range 2 {
		call("POST", send, secret, `{"prompt":"new","conversation_context":"earlier "}`, 202)
	}
	j, err := s.Claim()
	if err != nil || j == nil || !strings.Contains(string(j.Input), "earlier new") {
		t.Fatal(j, err)
	}
	if err := s.Finish(j.ID, "completed", []byte(`{"ok":true}`), 1, "private-session", ""); err != nil {
		t.Fatal(err)
	}
	body := call("GET", path, secret, "", 200)
	if strings.Contains(body, "earlier") || strings.Contains(body, "private-session") || strings.Count(body, `"prompt":"new"`) != 1 {
		t.Fatal(body)
	}
	call("PUT", path, secret, `{"version":2,"title":"Renamed","trash":true}`, 200)
	call("PUT", path, secret, `{"version":3,"title":"Renamed","trash":false,"pinned":true}`, 200)
}
