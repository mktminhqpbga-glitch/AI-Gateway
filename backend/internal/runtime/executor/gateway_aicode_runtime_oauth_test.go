package executor

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/auth/antigravity"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestGatewayAICodeMissingRuntimeOAuthClient(t *testing.T) {
	t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_ID", "fixture-client")
	t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_SECRET", "")
	called := false
	ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", http.RoundTripper(roundTripperFunc(func(*http.Request) (*http.Response, error) {
		called = true
		return nil, errors.New("unexpected request")
	})))
	exec := NewAntigravityExecutor(&config.Config{})
	auth := &cliproxyauth.Auth{ID: "gateway-missing-oauth"}
	if _, err := exec.exchangeAICodeAccessToken(ctx, auth, "fixture-refresh"); !errors.Is(err, antigravity.ErrOAuthClientNotConfigured) {
		t.Fatalf("expected runtime OAuth configuration error, got %v", err)
	}
	if called {
		t.Fatal("unexpected network call with missing OAuth credentials")
	}
}
