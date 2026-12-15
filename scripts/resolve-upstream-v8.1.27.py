#!/usr/bin/env python3
"""Resolve the reviewed conflicts in the pinned v8.1.8 -> v8.1.27 vendor update.

Run only after git apply --3way --index against the pinned Gateway base.
Do not resolve unexpected conflicts by choosing one side.
"""
from pathlib import Path
import re
import subprocess

def git(*args):
    return subprocess.check_output(["git", *args], text=True)

def replace_once(s, old, new):
    if s.count(old) != 1:
        raise RuntimeError(f"Expected one occurrence, found {s.count(old)}: {old[:100]!r}")
    return s.replace(old, new, 1)

def write(path, data):
    Path(path).write_text(data, encoding="utf-8")

def edit(path, fn):
    p = Path(path)
    write(p, fn(p.read_text(encoding="utf-8")))

prefix = "backend/"
paths = [
    "examples/plugin/claude-web-search-router/go/go.mod",
    "examples/plugin/claude-web-search-router/go/go.sum",
    "internal/api/handlers/management/auth_files_provider_oauth.go",
    "internal/api/server.go",
    "internal/auth/antigravity/auth.go",
    "internal/auth/antigravity/constants.go",
    "internal/runtime/executor/antigravity_executor.go",
    "internal/runtime/executor/antigravity_executor_auth.go",
    "internal/runtime/executor/claude_executor_stream_terminal_test.go",
    "sdk/auth/antigravity.go",
    "sdk/cliproxy/auth/conductor_stream.go",
    "sdk/cliproxy/service_executionregistry_test.go",
]
expected = {prefix + p for p in paths}
actual = set(git("diff", "--name-only", "--diff-filter=U").splitlines())
if actual != expected:
    raise RuntimeError(f"Conflict set changed: unexpected={sorted(actual - expected)}, missing={sorted(expected - actual)}")

# Our example module already has the upstream x/net dependency and a newer
# x/sys/toolchain; retain its matching checksums. The upstream stream test
# and heartbeat test have adopted equivalent or stronger test isolation.
for p in paths:
    side = "2" if p.startswith("examples/") else "3"
    write(prefix + p, git("show", f":{side}:{prefix+p}"))

# Keep the Gateway-owned tenant module, lifecycle, and Muse worker startup,
# in addition to the new upstream management-v8 handler.
def server(s):
    s = replace_once(s, '\t"github.com/router-for-me/CLIProxyAPI/v8/internal/redisqueue"\n',
        '\t"github.com/router-for-me/CLIProxyAPI/v8/internal/redisqueue"\n\t"github.com/router-for-me/CLIProxyAPI/v8/internal/tenantcli"\n')
    s = replace_once(s, "\tengine *gin.Engine\n", "\tengine *gin.Engine\n\tgatewayCore *gatewayCore\n")
    s = replace_once(s, "\tmgmtV8 *managementv8.Handler\n", "\tmgmtV8 *managementv8.Handler\n\n\t// tenantAPI is the optional in-process tenant management module.\n\ttenantAPI *tenantcli.API\n\tmuseWorker museWorkerStartup\n")
    s = replace_once(s, "\ts.muxHTTPListener = httpListener\n\ts.listenerMu.Unlock()\n", "\ts.muxHTTPListener = httpListener\n\ts.listenerMu.Unlock()\n\n\ts.resumeMuseWorker()\n")
    return replace_once(s, '\tlog.Debug("Stopping API server...")\n', '\tlog.Debug("Stopping API server...")\n\tif s.tenantAPI != nil {\n\t\ts.tenantAPI.Stop()\n\t}\n')
edit(prefix + "internal/api/server.go", server)

# Do not restore embedded OAuth credentials. The upstream now centralizes
# refresh grants in sdk/auth; both authorization and refresh use runtime env.
const_path = prefix + "internal/auth/antigravity/constants.go"
ours = git("show", f":2:{const_path}")
helper = ours[ours.index("var ErrOAuthClientNotConfigured"):].rstrip()
def constants(s):
    s = replace_once(s, 'import "time"', 'import (\n\t"errors"\n\t"os"\n\t"strings"\n\t"time"\n)')
    s, count = re.subn(r"(?m)^\s*Client(?:ID|Secret)\s*=\s*\"[^\"]*\"\n", "", s)
    if count != 2:
        raise RuntimeError("Expected two upstream embedded credential declarations")
    return s.rstrip() + "\n\n" + helper + "\n"
edit(const_path, constants)

def auth(s):
    s = replace_once(s, 'func (o *AntigravityAuth) BuildAuthURL(state, redirectURI string) string {\n\treturn o.BuildAuthURLWithPKCE(state, redirectURI, "")\n}',
        'func (o *AntigravityAuth) BuildAuthURL(state, redirectURI string) (string, error) {\n\treturn o.BuildAuthURLWithPKCEChecked(state, redirectURI, "")\n}')
    s = replace_once(s, "func (o *AntigravityAuth) BuildAuthURLWithPKCE(state, redirectURI, codeChallenge string) string {",
        """func (o *AntigravityAuth) BuildAuthURLWithPKCE(state, redirectURI, codeChallenge string) string {
	authURL, _ := o.BuildAuthURLWithPKCEChecked(state, redirectURI, codeChallenge)
	return authURL
}

// BuildAuthURLWithPKCEChecked fails before login when the runtime OAuth client is absent.
func (o *AntigravityAuth) BuildAuthURLWithPKCEChecked(state, redirectURI, codeChallenge string) (string, error) {
	clientID, clientSecret := OAuthClientCredentials()
	if clientID == "" || clientSecret == "" {
		return "", ErrOAuthClientNotConfigured
	}""")
    s = replace_once(s, 'params.Set("client_id", ClientID)', 'params.Set("client_id", clientID)')
    s = replace_once(s, 'return AuthEndpoint + "?" + params.Encode()', 'return AuthEndpoint + "?" + params.Encode(), nil')
    s = replace_once(s, "func (o *AntigravityAuth) ExchangeCodeForTokensWithPKCE(ctx context.Context, code, redirectURI, codeVerifier string) (*TokenResponse, error) {",
        """func (o *AntigravityAuth) ExchangeCodeForTokensWithPKCE(ctx context.Context, code, redirectURI, codeVerifier string) (*TokenResponse, error) {
	clientID, clientSecret := OAuthClientCredentials()
	if clientID == "" || clientSecret == "" {
		return nil, ErrOAuthClientNotConfigured
	}""")
    s = replace_once(s, 'data.Set("client_id", ClientID)', 'data.Set("client_id", clientID)')
    return replace_once(s, 'data.Set("client_secret", ClientSecret)', 'data.Set("client_secret", clientSecret)')
edit(prefix + "internal/auth/antigravity/auth.go", auth)

def handler(s):
    s = replace_once(s, "BuildAuthURL(state, redirectURI string) string", "BuildAuthURL(state, redirectURI string) (string, error)")
    return replace_once(s, """	var authURL string
	if supportsPKCE {
		authURL = pkceSvc.BuildAuthURLWithPKCE(state, redirectURI, pkceCodes.CodeChallenge)
	} else {
		authURL = authSvc.BuildAuthURL(state, redirectURI)
	}""",
        """	authURL, errURL := authSvc.BuildAuthURL(state, redirectURI)
	if errURL == nil && supportsPKCE {
		authURL = pkceSvc.BuildAuthURLWithPKCE(state, redirectURI, pkceCodes.CodeChallenge)
		if strings.TrimSpace(authURL) == "" {
			errURL = antigravity.ErrOAuthClientNotConfigured
		}
	}
	if errURL != nil {
		if errors.Is(errURL, antigravity.ErrOAuthClientNotConfigured) {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "antigravity_oauth_client_not_configured",
				"message": antigravity.ErrOAuthClientNotConfigured.Error(),
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to build Antigravity authorization URL"})
		return
	}""")
edit(prefix + "internal/api/handlers/management/auth_files_provider_oauth.go", handler)

def sdk_login(s):
    s = replace_once(s, "\tcallbackPort := antigravity.CallbackPort\n", """	clientID, clientSecret := antigravity.OAuthClientCredentials()
	if clientID == "" || clientSecret == "" {
		return nil, antigravity.ErrOAuthClientNotConfigured
	}

	callbackPort := antigravity.CallbackPort
""")
    return replace_once(s, "\tauthURL := authSvc.BuildAuthURLWithPKCE(state, redirectURI, pkceCodes.CodeChallenge)\n",
        """	authURL, errURL := authSvc.BuildAuthURLWithPKCEChecked(state, redirectURI, pkceCodes.CodeChallenge)
	if errURL != nil {
		return nil, errURL
	}
""")
edit(prefix + "sdk/auth/antigravity.go", sdk_login)

def grant(s):
    s = replace_once(s, "\tform := antigravityRefreshForm(refreshToken)\n", """	form := antigravityRefreshForm(refreshToken)
	if form.Get("client_id") == "" || form.Get("client_secret") == "" {
		return nil, antigravity.ErrOAuthClientNotConfigured
	}
""")
    s = replace_once(s, '\treturn url.Values{"grant_type": {"refresh_token"}, "refresh_token": {grant}, "client_id": {antigravity.ClientID}, "client_secret": {antigravity.ClientSecret}}',
        '\tclientID, clientSecret := antigravity.OAuthClientCredentials()\n\treturn url.Values{"grant_type": {"refresh_token"}, "refresh_token": {grant}, "client_id": {clientID}, "client_secret": {clientSecret}}')
    return replace_once(s, "\tform := AntigravityAICodeGrantForm(grant)\n", """	form := AntigravityAICodeGrantForm(grant)
	if form.Get("client_id") == "" || form.Get("client_secret") == "" {
		return nil, antigravity.ErrOAuthClientNotConfigured
	}
""")
edit(prefix + "sdk/auth/antigravity_grant.go", grant)

# The new upstream accounts for stream outcomes atomically, uses the currently
# active credential and handles overload annotation. Keep the Gateway's
# PayloadError semantics: record the failure once even if downstream canceled,
# but forward the original payload rather than synthesizing a transport error.
def stream(s):
    start = s.index("\t\temit := func(chunk cliproxyexecutor.StreamChunk) bool {")
    end = s.index("\n\t\t\tif !forward {", start)
    block = s[start:end]
    block = replace_once(block, "\t\t\tif chunk.Err != nil && !failed {\n\t\t\t\tif ctxErr := ctx.Err(); ctxErr != nil {",
        """			resultErr := chunk.Err
			if resultErr == nil {
				resultErr = chunk.PayloadError
			}
			if resultErr != nil && !failed {
				if ctxErr := ctx.Err(); ctxErr != nil && chunk.PayloadError == nil {""")
    a = block.index("\t\t\t\twarnLogUpstreamFailure")
    b = block.index("\n\t\t\t\tpoolProviders", a)
    accounting = block[a:b].replace("chunk.Err", "resultErr")
    accounting = replace_once(accounting, "\t\t\t\t\tm.recordExecutionResult(ctx, result, active, ephemeralResult)",
        """					resultCtx := ctx
					if chunk.PayloadError != nil {
						resultCtx = context.WithoutCancel(ctx)
					}
					m.recordExecutionResult(resultCtx, result, active, ephemeralResult)""")
    block = block[:a] + accounting + block[b:]
    block = replace_once(block, "\t\t\t\tpoolProviders := routeProvidersFromContext(ctx)", "\t\t\t\tif chunk.Err != nil {\n\t\t\t\tpoolProviders := routeProvidersFromContext(ctx)")
    # Add a closing brace for the transport-error-only path, before the
    # existing closing brace of the common failure-accounting block.
    assert block.endswith("\n\t\t\t}")
    block = block[:-len("\n\t\t\t}")] + "\n\t\t\t\t}\n\t\t\t}"
    return s[:start] + block + s[end:]
edit(prefix + "sdk/cliproxy/auth/conductor_stream.go", stream)


# Adapt the upstream PKCE and AICode tests to our runtime-only credentials
# without dropping their original assertions or using any actual credentials.
def pkce_test(s):
    s = replace_once(s, "func TestAntigravityAuthURLAndExchangePKCES256(t *testing.T) {\n",
        """func TestAntigravityAuthURLAndExchangePKCES256(t *testing.T) {
	const fixtureClientID = "fixture-pkce-client"
	const fixtureClientSecret = "fixture-pkce-secret"
	t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_ID", fixtureClientID)
	t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_SECRET", fixtureClientSecret)
""")
    # Only replace the legacy constant references, not the fixture identifiers.
    s = re.sub(r"\bClientID\b", "fixtureClientID", s)
    s = re.sub(r"\bClientSecret\b", "fixtureClientSecret", s)
    return replace_once(s, '\tlegacyURL, errLegacy := url.Parse(authSvc.BuildAuthURL(state, ""))',
        """	rawLegacyURL, errBuildLegacy := authSvc.BuildAuthURL(state, "")
	if errBuildLegacy != nil {
		t.Fatalf("BuildAuthURL() error: %v", errBuildLegacy)
	}
	legacyURL, errLegacy := url.Parse(rawLegacyURL)""")

def aicode_test(s):
    s = replace_once(s, "func TestMintAICodeAccessTokenDownscopedFormAndCache(t *testing.T) {\n",
        """func TestMintAICodeAccessTokenDownscopedFormAndCache(t *testing.T) {
	const fixtureClientID = "fixture-aicode-client"
	const fixtureClientSecret = "fixture-aicode-secret"
	t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_ID", fixtureClientID)
	t.Setenv("CLIPROXY_ANTIGRAVITY_OAUTH_CLIENT_SECRET", fixtureClientSecret)
""")
    s = replace_once(s, "antigravity.ClientID", "fixtureClientID")
    return replace_once(s, "antigravity.ClientSecret", "fixtureClientSecret")

test_paths = [
    prefix + "internal/auth/antigravity/auth_pkce_test.go",
    prefix + "internal/runtime/executor/antigravity_aicode_token_test.go",
]
edit(test_paths[0], pkce_test)
edit(test_paths[1], aicode_test)

# Explicitly test that missing OAuth credentials prevent URL creation and
# outbound exchange, rather than only testing a configured happy path.
regression_path = prefix + "internal/auth/antigravity/gateway_runtime_pkce_test.go"
write(regression_path, """package antigravity

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestGatewayPKCEMissingRuntimeOAuthClient(t *testing.T) {
	for _, tc := range []struct { name, id, secret string }{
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
			if called { t.Fatal("exchange attempted network without runtime credentials") }
		})
	}
}
""")
test_paths.append(regression_path)
subprocess.run(["git", "add", "--", *test_paths], check=True)


# An early return on a terminal refresh error used to bypass the ordinary
# 401 cleanup path. Evict the rejected credential's idle pool on failed
# force-refresh, including failures returned before the normal error handler.
# Preserve the successful retry path and all existing auth/policy checks.
def refresh_cleanup(s):
    s = replace_once(s,
        "func (e *AntigravityExecutor) forceRefreshAntigravityTokenOn401(ctx context.Context, auth *cliproxyauth.Auth, usingAICode bool, rejectedToken string) (string, *cliproxyauth.Auth, error) {",
        """func (e *AntigravityExecutor) forceRefreshAntigravityTokenOn401(ctx context.Context, auth *cliproxyauth.Auth, usingAICode bool, rejectedToken string) (_ string, _ *cliproxyauth.Auth, err error) {
	defer func() {
		if err != nil && auth != nil {
			closeAntigravityAuthIdleTransports(auth)
		}
	}()""")
    # The AICode executor uses the shared form directly, not the checked SDK
    # request builder. Guard that entry point too.
    return replace_once(s, "\tform := sdkauth.AntigravityAICodeGrantForm(refreshToken)\n",
        """	form := sdkauth.AntigravityAICodeGrantForm(refreshToken)
	if form.Get("client_id") == "" || form.Get("client_secret") == "" {
		return nil, antigravity.ErrOAuthClientNotConfigured
	}
""")
auth_executor_path = prefix + "internal/runtime/executor/antigravity_executor_auth.go"
edit(auth_executor_path, refresh_cleanup)

# The two issue7882 suites exercise a real LOCAL keep-alive connection.
# Mock only OAuth using a request-scoped transport wrapper; leave the local
# pooled transport intact so the TCP-reuse and eviction assertions remain real.
# Do not contact Google's token endpoint with fixture credentials.
def issue7882(s):
    s = replace_once(s, '\t"net/http/httptest"\n', '\t"net/http/httptest"\n\t"net/url"\n\t"strings"\n\t"sync/atomic"\n')
    s = replace_once(s, '\tsdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"\n',
        '\t"github.com/router-for-me/CLIProxyAPI/v8/sdk/httptransport"\n\tsdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"\n')
    helper = """// issue7882OfflineContext keeps connection pool tests local and models a
// terminal invalid_client refresh response without a real OAuth request.
func issue7882OfflineContext(t *testing.T, baseURL string, calls *atomic.Int32) context.Context {
	t.Helper()
	local, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	return httptransport.WithDecorator(context.Background(), func(next http.RoundTripper) http.RoundTripper {
		return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() == "https://oauth2.googleapis.com/token" {
				calls.Add(1)
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Header: http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(`{"error":"invalid_client"}`)),
				}, nil
			}
			if req.URL.Scheme != local.Scheme || req.URL.Host != local.Host {
				return nil, errors.New("unexpected external request in issue7882 test")
			}
			return next.RoundTrip(req)
		})
	})
}

"""
    # (The raw Go JSON string is a test fixture.)
    anchor = "func TestAntigravityIssue7882_EvictsIdleConnectionsOnMidStream403And401"
    pos = s.index(anchor)
    s = s[:pos] + helper + s[pos:]
    first = s.index(anchor)
    second = s.index("func TestAntigravityIssue7882_EvictsIdleTransportsOnHTTP401AcrossPaths", first)
    a = s[first:second]
    a = replace_once(a, "\t\t\t\tdefer server.Close()\n", "\t\t\t\tdefer server.Close()\n\t\t\t\tvar refreshCalls atomic.Int32\n\t\t\t\tctx := issue7882OfflineContext(t, server.URL, &refreshCalls)\n")
    a = a.replace("exec.ExecuteStream(context.Background(),", "exec.ExecuteStream(ctx,").replace("exec.Execute(context.Background(),", "exec.Execute(ctx,")
    a = replace_once(a, "\t\t\t\terrMid := runOnce()\n", """				errMid := runOnce()
				if mode == "stream" && tc.wantCode == http.StatusUnauthorized && !tc.emitPartialFirst && refreshCalls.Load() != 1 {
					t.Fatalf("refresh calls = %d, want 1 before first byte", refreshCalls.Load())
				}
""")
    b = s[second:]
    b = replace_once(b, "\t\t\tdefer server.Close()\n", "\t\t\tdefer server.Close()\n\t\t\tvar refreshCalls atomic.Int32\n\t\t\tctx := issue7882OfflineContext(t, server.URL, &refreshCalls)\n")
    for method in ("Execute", "ExecuteStream", "CountTokens"):
        b = b.replace("exec." + method + "(context.Background(),", "exec." + method + "(ctx,")
    b = replace_once(b, "\t\t\tvar sErr statusErr\n", """			if refreshCalls.Load() != 1 {
				t.Fatalf("%s refresh calls = %d, want 1", pathName, refreshCalls.Load())
			}
			var sErr statusErr
""")
    return s[:first] + a + b

issue_path = prefix + "internal/runtime/executor/antigravity_executor_issue7882_test.go"
edit(issue_path, issue7882)

# Missing runtime credentials must also stop direct AICode token exchange.
guard_path = prefix + "internal/runtime/executor/gateway_aicode_runtime_oauth_test.go"
write(guard_path, """package executor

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
""")
subprocess.run(["git", "add", "--", auth_executor_path, issue_path, guard_path], check=True)

# Fail loudly on any unknown reference. Existing custom test changes were
# merged by git's three-way application and must not be discarded.
for path in expected:
    data = Path(path).read_text(encoding="utf-8")
    if re.search(r"(?m)^(<<<<<<<|=======|>>>>>>>)", data):
        raise RuntimeError(f"Unresolved conflict markers: {path}")

subprocess.run(["git", "add", "--", *sorted(expected), prefix + "sdk/auth/antigravity_grant.go"], check=True)
if git("ls-files", "-u").strip():
    raise RuntimeError("Unresolved index entries")
print(f"Resolved {len(expected)} reviewed conflicts; preserved Gateway-owned behavior.")
