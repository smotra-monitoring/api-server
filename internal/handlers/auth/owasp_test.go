package auth_test

// Security regression tests mapped to the OWASP Top 10 (2021).

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	api "github.com/smotra-monitoring/server/internal/api/v1"
	"github.com/smotra-monitoring/server/internal/config"
	"github.com/smotra-monitoring/server/internal/database"
	"github.com/smotra-monitoring/server/internal/database/queries"
	"github.com/smotra-monitoring/server/internal/handlers/auth"
	"github.com/smotra-monitoring/server/internal/middleware"
	"github.com/smotra-monitoring/server/internal/testutil"
)

// newOWASPHandler returns a migrated handler whose log output is captured.
func newOWASPHandler(t *testing.T, authCfg *config.AuthConfig) (*auth.Handler, *bytes.Buffer, database.Database) {
	t.Helper()
	log, buf := testutil.NewTestLogger()
	db := testutil.SetupTestSQLiteDB(t)
	testutil.ApplyMigrations(t, context.Background(), db.DB(), "../../../data/db/dev/migrations")
	cfg := testutil.DefaultTestConfig()
	return auth.NewHandlerForTesting(log, authCfg, &cfg.Server, db), buf, db
}

// closedServerURL returns the URL of a server that is no longer listening.
func closedServerURL() string {
	s := httptest.NewServer(http.NotFoundHandler())
	s.Close()
	return s.URL
}

func authorizeReq(method api.Oauth2AuthorizeParamsCodeChallengeMethod, challenge, state string) api.Oauth2AuthorizeRequestObject {
	return api.Oauth2AuthorizeRequestObject{Params: api.Oauth2AuthorizeParams{
		Provider:            "teststatic",
		Scope:               "openid",
		State:               state,
		CodeChallenge:       challenge,
		CodeChallengeMethod: method,
	}}
}

func tokenReq(code, verifier string) api.Oauth2TokenRequestObject {
	return api.Oauth2TokenRequestObject{Body: &api.Oauth2TokenFormdataRequestBody{
		GrantType:    api.AuthorizationCode,
		Code:         code,
		RedirectUri:  "http://server.test/v1/auth/oauth2/callback",
		CodeVerifier: verifier,
	}}
}

// seedUserSession creates a user and an active session for provider, returning user ID, session ID and token.
func seedUserSession(t *testing.T, db database.Database, provider string) (userID, sessionID, token string) {
	t.Helper()
	ctx := context.Background()
	tenantID := uuid.Must(uuid.NewV7()).String()
	workspaceID := uuid.Must(uuid.NewV7()).String()
	userID = uuid.Must(uuid.NewV7()).String()
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, name) VALUES (?, ?)`, []any{tenantID, "t-" + tenantID}},
		{`INSERT INTO workspaces (id, tenant_id, name) VALUES (?, ?, ?)`, []any{workspaceID, tenantID, "W"}},
		{`INSERT INTO users (id, workspace_id, oauth_provider, oauth_subject, display_name) VALUES (?, ?, ?, ?, ?)`,
			[]any{userID, workspaceID, provider, "sub-" + userID, "U"}},
	} {
		if _, err := db.DB().ExecContext(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	sessionID = uuid.Must(uuid.NewV7()).String()
	token = "st_test_" + sessionID
	exp := time.Now().UTC().Add(24 * time.Hour)
	if _, err := queries.New(db.DB()).CreateSession(ctx, queries.CreateSessionParams{
		ID:                sessionID,
		UserID:            userID,
		TokenHash:         middleware.HashAPIKeyForTests(token),
		SlidingExpiresAt:  exp,
		ExpiresAt:         exp,
		Oauth2Provider:    provider,
		Oauth2AccessToken: "idp-access-token",
		Oauth2TokenType:   "Bearer",
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}
	return userID, sessionID, token
}

func sessionActive(t *testing.T, db database.Database, token string) bool {
	t.Helper()
	_, err := queries.New(db.DB()).GetSessionByTokenHash(context.Background(), middleware.HashAPIKeyForTests(token))
	return err == nil
}

func oauthCtx(userID, sessionID string) context.Context {
	return context.WithValue(context.Background(), middleware.AuthContextKey, &middleware.AuthInfo{
		AuthType: "oauth2", Authenticated: true, UserID: userID, SessionID: sessionID,
	})
}

// ─── A01 Broken Access Control ──────────────────────────────────────────────

func TestOWASP_A01_Revoke_ForeignSessionIsNotRevoked(t *testing.T) {
	h, _, db := newOWASPHandler(t, newTestAuthConfig("http://idp.test"))
	_, _, victimToken := seedUserSession(t, db, "unconfigured")
	attackerID, attackerSession, _ := seedUserSession(t, db, "unconfigured")

	resp, err := h.Oauth2Revoke(oauthCtx(attackerID, attackerSession), api.Oauth2RevokeRequestObject{
		Body: &api.Oauth2RevokeJSONRequestBody{OpaqueToken: victimToken},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := resp.(api.Oauth2Revoke200JSONResponse); !ok {
		t.Errorf("expected indistinguishable 200, got %T", resp)
	}
	if !sessionActive(t, db, victimToken) {
		t.Error("another user's session must not be revoked")
	}
	if !strings.Contains(h.GetMetrics(), "auth_revoke_foreign_session_total 1") {
		t.Error("foreign revoke attempt not counted")
	}
}

func TestOWASP_A01_Revoke_OwnSessionIsRevoked(t *testing.T) {
	h, _, db := newOWASPHandler(t, newTestAuthConfig("http://idp.test"))
	userID, sessionID, token := seedUserSession(t, db, "unconfigured")

	if _, err := h.Oauth2Revoke(oauthCtx(userID, sessionID), api.Oauth2RevokeRequestObject{
		Body: &api.Oauth2RevokeJSONRequestBody{OpaqueToken: token},
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sessionActive(t, db, token) {
		t.Error("own session must be revoked")
	}
}

// Open redirect: whatever the IdP sends back, the browser must land on the configured frontend.
func TestOWASP_A01_Callback_RedirectCannotBeHijacked(t *testing.T) {
	h := newTestHandler(t, "http://idp.test")
	for _, payload := range []string{
		"x&redirect_uri=https://evil.example",
		"//evil.example/",
		"@evil.example",
		"\r\nLocation: https://evil.example",
		"javascript:alert(1)",
	} {
		p := payload
		resp, err := h.Oauth2Callback(context.Background(), api.Oauth2CallbackRequestObject{
			Params: api.Oauth2CallbackParams{Code: &p, State: &p, Error: nil},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		loc, err := url.Parse(*resp.(api.Oauth2Callback302Response).Headers.Location)
		if err != nil {
			t.Fatalf("invalid Location for %q: %v", payload, err)
		}
		if loc.Scheme != "http" || loc.Host != "frontend.test" || loc.Path != "/auth/callback" {
			t.Errorf("payload %q redirected to %s", payload, loc)
		}
		if loc.Query().Get("code") != payload {
			t.Errorf("payload %q was not confined to the code parameter", payload)
		}
	}
}

// ─── A02 Cryptographic Failures / A07 Identification & Authentication ──────

// PKCE downgrade: "plain" or malformed challenges let an intercepted code be redeemed.
func TestOWASP_A07_Authorize_RejectsPKCEDowngradeAndMissingState(t *testing.T) {
	for name, req := range map[string]api.Oauth2AuthorizeRequestObject{
		"plain method":              authorizeReq("plain", validChallenge, "s"),
		"empty method":              authorizeReq("", validChallenge, "s"),
		"lowercase method":          authorizeReq("s256", validChallenge, "s"),
		"challenge too short":       authorizeReq(api.S256, "abc", "s"),
		"challenge too long":        authorizeReq(api.S256, validChallenge+"A", "s"),
		"challenge non-base64url":   authorizeReq(api.S256, strings.Repeat("+", 42)+"=", "s"),
		"challenge with injection":  authorizeReq(api.S256, "E9Melhoa2OwvFrEMTJguCHaoe&redirect_uri=x", "s"),
		"missing state (no CSRF)":   authorizeReq(api.S256, validChallenge, ""),
		"empty method and no state": authorizeReq("", "", ""),
	} {
		t.Run(name, func(t *testing.T) {
			h := newTestHandler(t, "http://idp.test")
			resp, err := h.Oauth2Authorize(context.Background(), req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			r, ok := resp.(api.Oauth2Authorize400JSONResponse)
			if !ok {
				t.Fatalf("expected 400, got %T", resp)
			}
			if r.Error != "invalid_request" {
				t.Errorf("error = %q, want invalid_request", r.Error)
			}
			if !strings.Contains(h.GetMetrics(), "auth_invalid_request_total 1") {
				t.Error("rejection not counted in auth_invalid_request_total")
			}
		})
	}
}

func TestOWASP_A07_Authorize_ValidS256Accepted(t *testing.T) {
	h := newTestHandler(t, "http://idp.test")
	resp, err := h.Oauth2Authorize(context.Background(), authorizeReq(api.S256, validChallenge, "state"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	redirect, ok := resp.(api.Oauth2Authorize302Response)
	if !ok {
		t.Fatalf("expected 302, got %T", resp)
	}
	loc, _ := url.Parse(*redirect.Headers.Location)
	if loc.Query().Get("code_challenge_method") != "S256" {
		t.Errorf("code_challenge_method = %q, want S256", loc.Query().Get("code_challenge_method"))
	}
}

// ─── A04 Insecure Design / availability ─────────────────────────────────────

// Regression: a network error from the IdP token endpoint used to dereference a nil response.
func TestOWASP_A04_Token_IdPUnreachable_DoesNotPanic(t *testing.T) {
	h, _, _ := newOWASPHandler(t, newTestAuthConfig(closedServerURL()))
	setupPendingAuthCode(t, h, "teststatic", "code-unreachable", "state-unreachable")

	resp, err := h.Oauth2Token(context.Background(), tokenReq("code-unreachable", "verifier"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r, ok := resp.(api.Oauth2Token400JSONResponse)
	if !ok || r.Error != "idp_error" {
		t.Errorf("expected 400 idp_error, got %T %+v", resp, resp)
	}
}

// Regression: a network error from the IdP revocation endpoint used to dereference a nil response,
// and the warning echoed the internal endpoint URL back to the client.
func TestOWASP_A04_Revoke_IdPUnreachable_DoesNotPanicOrLeakURL(t *testing.T) {
	idpURL := closedServerURL()
	h, _, db := newOWASPHandler(t, newTestAuthConfig(idpURL))
	userID, sessionID, token := seedUserSession(t, db, "teststatic")

	resp, err := h.Oauth2Revoke(oauthCtx(userID, sessionID), api.Oauth2RevokeRequestObject{
		Body: &api.Oauth2RevokeJSONRequestBody{OpaqueToken: token},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	r, ok := resp.(api.Oauth2Revoke200JSONResponse)
	if !ok {
		t.Fatalf("expected 200, got %T", resp)
	}
	if r.Warning == nil {
		t.Fatal("expected a warning about failed IdP revocation")
	}
	host := strings.TrimPrefix(idpURL, "http://")
	if strings.Contains(*r.Warning, host) || strings.Contains(*r.Warning, "dial") {
		t.Errorf("warning leaks internal details: %q", *r.Warning)
	}
	if sessionActive(t, db, token) {
		t.Error("local session must be revoked even when IdP revocation fails")
	}
}

// ─── A08 Software & Data Integrity ──────────────────────────────────────────

func TestOWASP_A08_Token_AuthorizationCodeCannotBeReplayed(t *testing.T) {
	stub := newStubTokenAndUserinfoServer(t, map[string]any{"sub": "replay-user"}, http.StatusOK)
	defer stub.Close()
	h, _, _ := newOWASPHandler(t, newTestAuthConfig(stub.URL))
	setupPendingAuthCode(t, h, "teststatic", "code-once", "state-once")

	first, err := h.Oauth2Token(context.Background(), tokenReq("code-once", "verifier"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := first.(api.Oauth2Token200JSONResponse); !ok {
		t.Fatalf("first exchange: expected 200, got %T", first)
	}

	second, err := h.Oauth2Token(context.Background(), tokenReq("code-once", "verifier"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := second.(api.Oauth2Token401JSONResponse); !ok {
		t.Errorf("replayed code: expected 401, got %T", second)
	}
}

// Session tokens are high-entropy, unique and carry the environment prefix.
func TestOWASP_A02_Token_SessionTokensAreUniqueAndHighEntropy(t *testing.T) {
	stub := newStubTokenAndUserinfoServer(t, map[string]any{"sub": "entropy-user"}, http.StatusOK)
	defer stub.Close()
	h, _, _ := newOWASPHandler(t, newTestAuthConfig(stub.URL))

	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		code := "code-" + uuid.NewString()
		setupPendingAuthCode(t, h, "teststatic", code, "state-"+code)
		resp, err := h.Oauth2Token(context.Background(), tokenReq(code, "verifier"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		ok200, ok := resp.(api.Oauth2Token200JSONResponse)
		if !ok {
			t.Fatalf("expected 200, got %T", resp)
		}
		tok := ok200.OpaqueToken
		if !strings.HasPrefix(tok, "st_test_") || len(tok) != len("st_test_")+64 {
			t.Errorf("unexpected token format %q", tok)
		}
		if seen[tok] {
			t.Fatalf("duplicate session token issued: %q", tok)
		}
		seen[tok] = true
	}
}

// ─── A09 Security Logging & Monitoring Failures ─────────────────────────────

func TestOWASP_A09_Token_DoesNotLogCodesOrVerifiers(t *testing.T) {
	h, buf, _ := newOWASPHandler(t, newTestAuthConfig("http://idp.test"))
	const code = "SECRET-AUTH-CODE-1234"
	const verifier = "SECRET-PKCE-VERIFIER-5678"

	// Missing redirect_uri path.
	_, _ = h.Oauth2Token(context.Background(), api.Oauth2TokenRequestObject{Body: &api.Oauth2TokenFormdataRequestBody{
		GrantType: api.AuthorizationCode, Code: code, CodeVerifier: verifier,
	}})
	// Unknown code path.
	_, _ = h.Oauth2Token(context.Background(), tokenReq(code, verifier))

	for _, secret := range []string{code, verifier} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("log output contains secret %q:\n%s", secret, buf.String())
		}
	}
}

func TestOWASP_A09_Token_DoesNotLogIdPResponseBodies(t *testing.T) {
	const secret = "SECRET-IDP-ERROR-BODY"
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","debug":"` + secret + `"}`))
	}))
	defer stub.Close()
	h, buf, _ := newOWASPHandler(t, newTestAuthConfig(stub.URL))
	setupPendingAuthCode(t, h, "teststatic", "code-body", "state-body")

	resp, _ := h.Oauth2Token(context.Background(), tokenReq("code-body", "verifier"))
	if _, ok := resp.(api.Oauth2Token401JSONResponse); !ok {
		t.Errorf("expected 401, got %T", resp)
	}
	if strings.Contains(buf.String(), secret) {
		t.Errorf("IdP response body leaked into logs:\n%s", buf.String())
	}
}

func TestOWASP_A09_Token_DoesNotLogIDToken(t *testing.T) {
	idToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"name": "no-sub"}).SignedString([]byte("k"))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "opaque", "id_token": idToken, "token_type": "Bearer"})
	}))
	defer stub.Close()

	authCfg := newTestAuthConfig(stub.URL)
	authCfg.Providers["teststatic"] = config.OAuthProviderConfig{
		Type:                  config.OAuthProviderTypeStatic,
		ClientID:              "id",
		AuthorizationEndpoint: stub.URL + "/authorize",
		TokenEndpoint:         stub.URL + "/token",
	}
	h, buf, _ := newOWASPHandler(t, authCfg)
	setupPendingAuthCode(t, h, "teststatic", "code-idtoken", "state-idtoken")

	resp, _ := h.Oauth2Token(context.Background(), tokenReq("code-idtoken", "verifier"))
	if _, ok := resp.(api.Oauth2Token401JSONResponse); !ok {
		t.Errorf("expected 401 for id_token without sub, got %T", resp)
	}
	if strings.Contains(buf.String(), idToken) {
		t.Error("id_token leaked into logs")
	}
}

// Security-relevant failures must still produce an audit trail.
func TestOWASP_A09_RejectedAuthorize_IsLogged(t *testing.T) {
	log, buf := testutil.NewTestLogger()
	cfg := testutil.DefaultTestConfig()
	h := auth.NewHandlerForTesting(log, newTestAuthConfig("http://idp.test"), &cfg.Server, testutil.SetupTestSQLiteDB(t))

	_, _ = h.Oauth2Authorize(context.Background(), authorizeReq("plain", validChallenge, "s"))
	if !strings.Contains(buf.String(), "rejected authorize request") {
		t.Errorf("PKCE downgrade attempt was not logged:\n%s", buf.String())
	}
}
