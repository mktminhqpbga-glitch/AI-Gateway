package antigravity

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestGatewayPKCEMissingRuntimeOAuthClient(t *testing.T) {
	for _, tc := range []struct{ name, id, secret string }{
		{"missing both", "", ""},
		{"missing client ID", "", "fixture-secret"},
		{"missing secret", "fixture-client", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_ID", tc.id)
			t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_SECRET", tc.secret)
			called := false
			client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				called = true
				return nil, errors.New("unexpected outbound request")
			})}
			auth := NewAntigravityAuth(nil, client)
			if u, err := auth.BuildAuthURLWithPKCEChecked("state", "", "challenge"); u != "" || !errors.Is(err, ErrOAuthClientNotConfigured) {
				t.Fatalf("PKCE URL must fail without runtime credentials: %q %v", u, err)
			}
			if u := auth.BuildAuthURLWithPKCE("state", "", "challenge"); u != "" {
				t.Fatal("unchecked compatibility wrapper returned a URL without credentials")
			}
			if _, err := auth.ExchangeCodeForTokensWithPKCE(context.Background(), "code", "", "verifier"); !errors.Is(err, ErrOAuthClientNotConfigured) {
				t.Fatalf("exchange must fail without runtime credentials: %v", err)
			}
			if called {
				t.Fatal("exchange attempted network without runtime credentials")
			}
		})
	}
}
