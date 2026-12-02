package tenantcli

import (
	"errors"
	"strings"
	"testing"
)

func TestTenantCredentialsCannotEnterTaskDatabase(t *testing.T) {
	s := openTest(t)
	_, identity, _ := seedTest(t, s)
	unsafe := []byte(`{"prompt":"test","metadata":{"authorization":"Bearer secret-value","api_key":"private-value"}}`)
	if _, err := s.Submit(identity, "codex-text", "text", "generate", "no-secrets-001", unsafe); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted secret-bearing task: %v", err)
	}
	jobs, err := s.Jobs("")
	if err != nil || len(jobs) != 0 {
		t.Fatalf("secret request was stored %+v %v", jobs, err)
	}
	job, err := s.Submit(identity, "codex-text", "text", "generate", "sanitized-output-001", []byte(`{"prompt":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Claim(); err != nil {
		t.Fatal(err)
	}
	output := []byte(`{"choices":[{"message":{"content":"Hello"}}],"metadata":{"refresh_token":"never-store-this","nested":{"cookie":"secret-cookie"}}}`)
	if err := s.Finish(job.ID, "completed", output, 1, "", ""); err != nil {
		t.Fatal(err)
	}
	stored, err := s.GetJob(identity.User.ID, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	text := string(stored.Output)
	if strings.Contains(text, "never-store-this") || strings.Contains(text, "secret-cookie") || !strings.Contains(text, "[REDACTED]") || !strings.Contains(text, "Hello") {
		t.Fatalf("result not safely redacted: %s", text)
	}
}
