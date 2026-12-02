package tenantcli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/httptransport"
)

type traceTestTransport struct{ body string }

func (t *traceTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	t.body = string(raw)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
}

func TestDispatchCaptureLeavesRequestIntactAndRedactsSecrets(t *testing.T) {
	s := openTest(t)
	_, identity, _ := seedTest(t, s)
	job, err := s.Submit(identity, "codex-text", "text", "generate", "trace-request", []byte(`{"prompt":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	transport := &traceTestTransport{}
	client := httptransport.Decorate(s.TraceContext(context.Background(), job.ID), &http.Client{Transport: transport})
	body := `{"prompt":"hello","api_key":"secret-value"}`
	req, _ := http.NewRequest(http.MethodPost, "https://user:password@example.com/v1/chat/completions?token=secret", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if transport.body != body {
		t.Fatal("observer changed the forwarded body")
	}
	got, err := s.GetJob("", job.ID)
	if err != nil || len(got.Dispatches) != 1 {
		t.Fatal("HTTP attempt missing")
	}
	trace := got.Dispatches[0]
	if trace.URL != "https://example.com/v1/chat/completions" || trace.Status != 200 || strings.Contains(string(trace.Body), "secret-value") || !strings.Contains(string(trace.Body), "hello") {
		t.Fatal("unexpected trace content or secret exposure")
	}
}
