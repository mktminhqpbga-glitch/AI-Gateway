package tenantcli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func projectFixture(t *testing.T) (*API, *Identity, ProjectSpec) {
	t.Helper()
	s := openTest(t)
	_, i, _ := seedTest(t, s)
	team := Team{Members: []Employee{{ID: "editor", Identity: "Mai", Model: "codex-text"}}}
	if e := s.saveTeam(i, team); e != nil {
		t.Fatal(e)
	}
	a := NewAPI(s, func(context.Context, Job) (json.RawMessage, int64, string, error) { panic("unexpected network") })
	return a, i, ProjectSpec{ID: "film", Name: "Test", Knowledge: "brand", Nodes: []FlowNode{
		{ID: "draft", Task: "draft", Employee: "editor"},
		{ID: "review", Task: "review", Employee: "editor", After: []string{"draft"}},
	}}
}

func TestFlowResumeAndScope(t *testing.T) {
	a, i, spec := projectFixture(t)
	s, k := a.Store, i.Key.ID
	_, other, _ := seedTest(t, s)
	now := time.Now().UTC().Truncate(time.Second)
	spec.Next = now.Format(time.RFC3339)
	spec.Every = 60
	p, e := s.saveProject(k, spec)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.saveProject(k, spec); !errors.Is(e, ErrConflict) {
		t.Fatal("stale update", e)
	}
	if _, e = s.projectFrame(other.Key.ID, p.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal("leak", e)
	}
	a.tickProjects(now.Add(-time.Second))
	if j, _ := s.Claim(); j != nil {
		t.Fatal("early")
	}
	a.tickProjects(now)
	a.tickProjects(now)
	jobs, _ := s.JobsForKey(i.User.ID, k)
	if len(jobs) != 1 {
		t.Fatalf("got %v", jobs)
	}
	first, e := s.Claim()
	if e != nil || first == nil || !strings.Contains(string(first.Input), "brand") {
		t.Fatal(first, e)
	}
	if e = s.Finish(first.ID, "completed", []byte(`{"choices":[{"message":{"content":"transfer"}}]}`), 1, "", ""); e != nil {
		t.Fatal(e)
	}
	restarted := NewAPI(s, a.Executor)
	restarted.tickProjects(now)
	second, e := s.Claim()
	if e != nil || second == nil || !strings.Contains(string(second.Input), "transfer") {
		t.Fatal(second, e)
	}
	if e = s.Finish(second.ID, "unknown", nil, 0, "", ""); e != nil {
		t.Fatal(e)
	}
	restarted.tickProjects(now.Add(2 * time.Hour))
	restarted.tickProjects(now.Add(3 * time.Hour))
	frame, e := s.projectFrame(k, p.ID)
	if e != nil || !strings.Contains(string(frame), "unknown") || strings.Contains(string(frame), "transfer") {
		t.Fatal(string(frame), e)
	}
	jobs, _ = s.JobsForKey(i.User.ID, k)
	if len(jobs) != 2 {
		t.Fatal("resent")
	}
}

func TestFlowStopsAndRejectsCycles(t *testing.T) {
	a, i, spec := projectFixture(t)
	spec.Nodes[0].After = []string{"review"}
	if _, e := a.Store.saveProject(i.Key.ID, spec); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	spec.Nodes[0].After = nil
	p, e := a.Store.saveProject(i.Key.ID, spec)
	if e != nil {
		t.Fatal(e)
	}
	r, e := a.Store.changeProject(i.Key.ID, p.ID, p.Version, "start", time.Now())
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.Store.changeProject(i.Key.ID, p.ID, p.Version, "start", time.Now()); !errors.Is(e, ErrConflict) {
		t.Fatal("double start")
	}
	if _, e = a.Store.changeProject(i.Key.ID, p.ID, r.Version, "stop", time.Now()); e != nil {
		t.Fatal(e)
	}
	a.advanceProject(i.Key.ID, r)
	if j, _ := a.Store.Claim(); j != nil {
		t.Fatal("dispatched after stop")
	}
}
func TestMCPAllowlist(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	type input struct {
		Text string `json:"text"`
	}
	for _, name := range []string{"echo", "hidden"} {
		mcp.AddTool(server, &mcp.Tool{Name: name}, func(ctx context.Context, req *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: in.Text}}}, nil, nil
		})
	}
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer endpoint.Close()
	target := mcpTarget{ID: "demo", Key: "one", Endpoint: endpoint.URL + "/mcp", Allow: []string{"echo"}}
	f := filepath.Join(t.TempDir(), "tools.json")
	data, _ := json.Marshal([]mcpTarget{target})
	if e := os.WriteFile(f, data, 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("GATEWAY_MCP_FILE", f)
	if x, e := targetsFor("other"); e != nil || len(x) != 0 {
		t.Fatal("leak")
	}
	if x, e := targetsFor("one"); e != nil || len(x) != 1 {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results, e := useMCP(ctx, target, "", nil)
	raw, _ := json.Marshal(results)
	if e != nil || !strings.Contains(string(raw), "echo") || strings.Contains(string(raw), "hidden") {
		t.Fatal(e, string(raw))
	}
	if _, e = useMCP(ctx, target, "hidden", map[string]any{}); !errors.Is(e, ErrForbidden) {
		t.Fatal(e)
	}
	out, e := useMCP(ctx, target, "echo", map[string]any{"text": "mock response"})
	raw, _ = json.Marshal(out)
	if e != nil || !strings.Contains(string(raw), "mock response") {
		t.Fatal(e, string(raw))
	}
}

func TestContinueOnlyNewMessages(t *testing.T) {
	a, i, spec := projectFixture(t)
	spec.Nodes = spec.Nodes[:1]
	k := i.Key.ID
	p, e := a.Store.saveProject(k, spec)
	if e != nil {
		t.Fatal(e)
	}
	p, e = a.Store.changeProject(k, p.ID, p.Version, "start", time.Now())
	if e != nil {
		t.Fatal(e)
	}
	a.tickProjects(time.Now())
	j, e := a.Store.Claim()
	if e != nil || j == nil {
		t.Fatal(e)
	}
	if e = a.Store.Finish(j.ID, "completed", []byte(`{"choices":[{"message":{"content":"first reply"}}]}`), 1, "", ""); e != nil {
		t.Fatal(e)
	}
	a.tickProjects(time.Now())
	p, e = a.Store.continueDiscussion(k, p.ID, p.Version+1, "next turn", []string{"editor"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.Store.continueDiscussion(k, p.ID, p.Version, "repeat", []string{"editor"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	a.tickProjects(time.Now())
	next, e := a.Store.Claim()
	if e != nil || next == nil || !strings.Contains(string(next.Input), "first reply") || !strings.Contains(string(next.Input), "next turn") {
		t.Fatal(next, e)
	}
	jobs, e := a.Store.JobsForKey(i.User.ID, k)
	if e != nil || len(jobs) != 2 {
		t.Fatal(e, jobs)
	}
}

func TestFlowCancelsStaleSchedule(t *testing.T) {
	a, i, spec := projectFixture(t)
	now := time.Now().UTC()
	spec.Next = now.Format(time.RFC3339)
	spec.Every = 60
	p, err := a.Store.saveProject(i.Key.ID, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Store.saveTeam(i, Team{Version: p.TeamVersion, Members: []Employee{{ID: "writer", Identity: "An", Model: "codex-text"}}}); err != nil {
		t.Fatal(err)
	}
	a.tickProjects(now)
	a.tickProjects(now.Add(time.Hour))
	frame, err := a.Store.projectFrame(i.Key.ID, p.ID)
	if err != nil || !strings.Contains(string(frame), `"next":""`) || !strings.Contains(string(frame), `"state":"failed"`) {
		t.Fatal(string(frame), err)
	}
	if j, err := a.Store.Claim(); err != nil || j != nil {
		t.Fatal(j, err)
	}
}
