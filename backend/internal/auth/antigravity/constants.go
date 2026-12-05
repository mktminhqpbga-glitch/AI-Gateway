// Package antigravity provides OAuth2 authentication functionality for the Antigravity provider.
package antigravity

import (
	"errors"
	"os"
	"strings"
)

// OAuth client credentials and configuration
const (
	CallbackPort = 51121
)

// Scopes defines the OAuth scopes required for Antigravity authentication
var Scopes = []string{
	"https://www.googleapis.com/auth/cloud-platform",
	"https://www.googleapis.com/auth/userinfo.email",
	"https://www.googleapis.com/auth/userinfo.profile",
	"https://www.googleapis.com/auth/aicode",
	"https://www.googleapis.com/auth/cclog",
	"https://www.googleapis.com/auth/experimentsandconfigs",
}

// OAuth2 endpoints for Google authentication
const (
	TokenEndpoint    = "https://oauth2.googleapis.com/token"
	AuthEndpoint     = "https://accounts.google.com/o/oauth2/v2/auth"
	UserInfoEndpoint = "https://www.googleapis.com/oauth2/v2/userinfo?alt=json"
)

// Antigravity API configuration
const (
	APIEndpoint      = "https://cloudcode-pa.googleapis.com"
	DailyAPIEndpoint = "https://daily-cloudcode-pa.googleapis.com"
	APIVersion       = "v1internal"
)

const (
	clientIDEnv     = "CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_ID"
	clientSecretEnv = "CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_SECRET"
)

// ErrOAuthClientNotConfigured indicates that the server needs OAuth client credentials.
var ErrOAuthClientNotConfigured = errors.New("configure " + clientIDEnv + " and " + clientSecretEnv + " on the AI-Gateway server")

// OAuthClientCredentials returns the Antigravity OAuth credentials configured for this process.
func OAuthClientCredentials() (clientID, clientSecret string, err error) {
	clientID = strings.TrimSpace(os.Getenv(clientIDEnv))
	clientSecret = strings.TrimSpace(os.Getenv(clientSecretEnv))
	if clientID == "" || clientSecret == "" {
		return "", "", ErrOAuthClientNotConfigured
	}
	return clientID, clientSecret, nil
}
