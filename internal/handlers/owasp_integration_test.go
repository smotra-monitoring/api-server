package handlers

// End-to-end security tests mapped to the OWASP Top 10 (2021). They run the
// production middleware stack (see cmd/api-server/main.go) against a migrated PostgreSQL schema.

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	healthAPI "github.com/smotra-monitoring/server/internal/api/health"
	api "github.com/smotra-monitoring/server/internal/api/v1"
	"github.com/smotra-monitoring/server/internal/config"
	"github.com/smotra-monitoring/server/internal/database"
	"github.com/smotra-monitoring/server/internal/database/queries"
	"github.com/smotra-monitoring/server/internal/logger"
	"github.com/smotra-monitoring/server/internal/middleware"
	"github.com/smotra-monitoring/server/internal/testutil"
)

const owaspValidChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"

// owaspFixture holds two isolated workspaces, each with one agent and one user session.
type owaspFixture struct {
	db     database.Database
	router http.Handler
	logs   *bytes.Buffer

	agentA, agentB         string // agent IDs (workspace A / B)
	keyA, keyB             string // agent API keys
	userA, userB           string
	sessionA, sessionB     string
	tokenA, tokenB         string // OAuth2 session tokens
	revokedTok, expTok     string
	workspaceA, workspaceB string
}

func newOWASPRouter(log *logger.Logger, db database.Database, cfg *config.Config) http.Handler {
	metricsHandler := NewMetricsHandler(log, "test")

	r := chi.NewRouter()
	r.Use(middleware.RequestID(log))
	r.Use(middleware.Logger(log))
	r.Use(middleware.Recovery(log))
	r.Use(middleware.SecurityHeaders())
	r.Use(middleware.LimitRequestBody(cfg.Server.MaxRequestBodyBytes, metricsHandler))
	r.Use(middleware.CORS(cfg.CORS.Origin))
	r.Use(middleware.ClientInfoMiddleware(cfg.Server.TrustedProxies))
	r.Use(middleware.CountRequests(metricsHandler))
	r.Use(middleware.AgentAPIKeyAuth(log, db))
	r.Use(middleware.OAuth2Auth(log, db))

	healthAPI.HandlerFromMux(healthAPI.NewStrictHandler(NewHealthHandler(log, db, cfg, "test", metricsHandler), nil), r)
	apiStrict := api.NewStrictHandler(NewAuthenticatedHandler(log, db, cfg, "test", metricsHandler), nil)
	r.Route("/v1", func(r chi.Router) { api.HandlerFromMux(apiStrict, r) })

	r.Get("/test-panic", func(http.ResponseWriter, *http.Request) {
		panic("internal detail: db password=hunter2")
	})
	return r
}

func newOWASPFixture(t *testing.T, mutate func(*config.Config)) *owaspFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}
	ctx := context.Background()
	db := testutil.SetupTestPostgresDB(t)
	testutil.ApplyMigrations(t, ctx, db.DB(), "../../data/db/prod/migrations")
	q := queries.New(db.DB())

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.DB().ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
	}
	newID := func() string { return uuid.Must(uuid.NewV7()).String() }

	f := &owaspFixture{db: db}
	tenant := newID()
	exec(`INSERT INTO tenants (id, name) VALUES ($1, $2)`, tenant, "T")
	f.workspaceA, f.workspaceB = newID(), newID()
	exec(`INSERT INTO workspaces (id, tenant_id, name) VALUES ($1, $2, $3)`, f.workspaceA, tenant, "A")
	exec(`INSERT INTO workspaces (id, tenant_id, name) VALUES ($1, $2, $3)`, f.workspaceB, tenant, "B")

	mkAgent := func(ws string) (id, key string) {
		id, key = newID(), "sk_live_"+strings.ReplaceAll(newID(), "-", "")
		if _, err := q.CreateAgent(ctx, queries.CreateAgentParams{
			ID: id, WorkspaceID: ws, Name: "agent", ApiKeyHash: middleware.HashAPIKeyForTests(key), BaseConfig: "{}",
		}); err != nil {
			t.Fatalf("create agent: %v", err)
		}
		return id, key
	}
	f.agentA, f.keyA = mkAgent(f.workspaceA)
	f.agentB, f.keyB = mkAgent(f.workspaceB)

	mkUser := func(ws string) string {
		id := newID()
		exec(`INSERT INTO users (id, workspace_id, oauth_provider, oauth_subject, display_name) VALUES ($1, $2, $3, $4, $5)`,
			id, ws, "test_provider", "sub-"+id, "User")
		return id
	}
	f.userA, f.userB = mkUser(f.workspaceA), mkUser(f.workspaceB)

	f.sessionA, f.tokenA = f.addSession(t, f.userA, 24*time.Hour)
	f.sessionB, f.tokenB = f.addSession(t, f.userB, 24*time.Hour)
	var revokedID string
	revokedID, f.revokedTok = f.addSession(t, f.userA, 24*time.Hour)
	if err := q.RevokeSession(ctx, revokedID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	_, f.expTok = f.addSession(t, f.userA, -time.Hour)

	cfg := testutil.DefaultTestConfig()
	if mutate != nil {
		mutate(cfg)
	}
	var log *logger.Logger
	log, f.logs = testutil.NewTestLogger()
	f.router = newOWASPRouter(log, db, cfg)
	return f
}

func (f *owaspFixture) addSession(t *testing.T, userID string, ttl time.Duration) (id, token string) {
	t.Helper()
	id = uuid.Must(uuid.NewV7()).String()
	token = "st_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exp := time.Now().UTC().Add(ttl)
	if _, err := queries.New(f.db.DB()).CreateSession(context.Background(), queries.CreateSessionParams{
		ID: id, UserID: userID, TokenHash: middleware.HashAPIKeyForTests(token),
		SlidingExpiresAt: exp, ExpiresAt: exp,
		Oauth2Provider: "test_provider", Oauth2AccessToken: "idp-access", Oauth2TokenType: "Bearer",
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}
	return id, token
}

type reqOpt func(*http.Request)

func bearer(tok string) reqOpt {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }
}
func agentKey(key string) reqOpt {
	return func(r *http.Request) { r.Header.Set("X-Agent-API-Key", key) }
}
func header(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }

func (f *owaspFixture) do(method, target, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func is2xx(code int) bool { return code >= 200 && code < 300 }

func (f *owaspFixture) agentExists(t *testing.T, id string) bool {
	t.Helper()
	_, err := queries.New(f.db.DB()).GetAgentByID(context.Background(), id)
	if err != nil && err != sql.ErrNoRows {
		t.Fatalf("GetAgentByID: %v", err)
	}
	return err == nil
}

// ─── A01 Broken Access Control ──────────────────────────────────────────────

func TestOWASP_A01_AgentCannotActAsAnotherAgent(t *testing.T) {
	f := newOWASPFixture(t, nil)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/v1/agent/" + f.agentB + "/configuration", ""},
		{http.MethodPost, "/v1/agent/" + f.agentB + "/heartbeat", "{}"},
		{http.MethodPost, "/v1/agent/" + f.agentB + "/results", `{"results":[]}`},
	} {
		w := f.do(tc.method, tc.path, tc.body, agentKey(f.keyA))
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s with agent A's key: got %d, want 401/503", tc.method, tc.path, w.Code)
		}
	}
}

func TestOWASP_A01_PathManipulationCannotBypassAgentBinding(t *testing.T) {
	f := newOWASPFixture(t, nil)
	for _, path := range []string{
		"/v1/agent/" + f.agentA + "/../" + f.agentB + "/configuration",
		"/v1/agent/" + f.agentA + "%2F..%2F" + f.agentB + "/configuration",
		"/v1/agent/" + f.agentA + "/configuration/../../" + f.agentB + "/configuration",
		"/v1/agent//" + f.agentB + "/configuration",
	} {
		w := f.do(http.MethodGet, path, "", agentKey(f.keyA))
		if is2xx(w.Code) || w.Code >= 500 {
			t.Errorf("GET %s: got %d, want 4xx", path, w.Code)
		}
	}
}

func TestOWASP_A01_UserCannotAccessForeignWorkspaceAgent(t *testing.T) {
	f := newOWASPFixture(t, nil)

	if w := f.do(http.MethodGet, "/v1/agents/"+f.agentA, "", bearer(f.tokenB)); w.Code != http.StatusUnauthorized {
		t.Errorf("GET foreign agent: got %d, want 401", w.Code)
	}
	if w := f.do(http.MethodGet, "/v1/agent/"+f.agentA+"/configuration", "", bearer(f.tokenB)); is2xx(w.Code) {
		t.Errorf("GET foreign agent configuration: got %d, want non-2xx", w.Code)
	}
	if w := f.do(http.MethodDelete, "/v1/agents/"+f.agentA, "", bearer(f.tokenB)); w.Code != http.StatusUnauthorized {
		t.Errorf("DELETE foreign agent: got %d, want 401", w.Code)
	}
	if !f.agentExists(t, f.agentA) {
		t.Fatal("foreign user deleted an agent outside their workspace")
	}

	w := f.do(http.MethodGet, "/v1/agents", "", bearer(f.tokenB))
	if w.Code != http.StatusOK {
		t.Fatalf("list agents: got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), f.agentA) {
		t.Error("agent list leaks an agent from another workspace")
	}
}

func TestOWASP_A01_UserCannotRevokeOrPurgeForeignSessions(t *testing.T) {
	f := newOWASPFixture(t, nil)

	if w := f.do(http.MethodDelete, "/v1/sessions/"+f.sessionA, "", bearer(f.tokenB)); is2xx(w.Code) {
		t.Errorf("purge foreign session: got %d, want non-2xx", w.Code)
	}
	if w := f.do(http.MethodDelete, "/v1/sessions", "", bearer(f.tokenB)); !is2xx(w.Code) {
		t.Errorf("purge own other sessions: got %d", w.Code)
	}
	if w := f.do(http.MethodPost, "/v1/auth/oauth2/revoke", `{"opaque_token":"`+f.tokenA+`"}`, bearer(f.tokenB)); w.Code != http.StatusOK {
		t.Errorf("revoke foreign token: got %d, want indistinguishable 200", w.Code)
	}

	if w := f.do(http.MethodGet, "/v1/auth/userinfo", "", bearer(f.tokenA)); w.Code != http.StatusOK {
		t.Errorf("victim session was invalidated by another user: userinfo got %d", w.Code)
	}
}

func TestOWASP_A01_AgentKeyRejectedOnUserEndpoints(t *testing.T) {
	f := newOWASPFixture(t, nil)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/v1/agents", ""},
		{http.MethodGet, "/v1/agents/" + f.agentA, ""},
		{http.MethodDelete, "/v1/agents/" + f.agentA, ""},
		{http.MethodGet, "/v1/sessions", ""},
		{http.MethodGet, "/v1/auth/userinfo", ""},
		{http.MethodPost, "/v1/auth/refresh", ""},
		{http.MethodPost, "/v1/agent/claim", `{"agent_id":"` + f.agentB + `","claim_token":"x"}`},
	} {
		w := f.do(tc.method, tc.path, tc.body, agentKey(f.keyA))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with agent key: got %d, want 401", tc.method, tc.path, w.Code)
		}
	}
	if !f.agentExists(t, f.agentA) {
		t.Fatal("agent key deleted an agent through a user-only endpoint")
	}
}

// ─── A02 Cryptographic Failures / A07 Identification & Authentication Failures ─

func TestOWASP_A07_ProtectedEndpointsRequireCredentials(t *testing.T) {
	f := newOWASPFixture(t, nil)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/v1/agent/" + f.agentA + "/configuration", ""},
		{http.MethodPost, "/v1/agent/" + f.agentA + "/heartbeat", "{}"},
		{http.MethodPost, "/v1/agent/" + f.agentA + "/results", `{"results":[]}`},
		{http.MethodPost, "/v1/agent/claim", `{"agent_id":"` + f.agentA + `","claim_token":"x"}`},
		{http.MethodGet, "/v1/agents", ""},
		{http.MethodGet, "/v1/agents/" + f.agentA, ""},
		{http.MethodDelete, "/v1/agents/" + f.agentA, ""},
		{http.MethodGet, "/v1/sessions", ""},
		{http.MethodDelete, "/v1/sessions", ""},
		{http.MethodDelete, "/v1/sessions/" + f.sessionA, ""},
		{http.MethodGet, "/v1/auth/userinfo", ""},
		{http.MethodPost, "/v1/auth/refresh", ""},
		{http.MethodPost, "/v1/auth/logout", "{}"},
		{http.MethodPost, "/v1/auth/oauth2/revoke", `{"opaque_token":"` + f.tokenA + `"}`},
	} {
		if w := f.do(tc.method, tc.path, tc.body); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without credentials: got %d, want 401", tc.method, tc.path, w.Code)
		}
	}
	if w := f.do(http.MethodGet, "/v1/auth/userinfo", "", bearer(f.tokenA)); w.Code != http.StatusOK {
		t.Errorf("revoke without credentials must not affect the session: got %d", w.Code)
	}
}

func TestOWASP_A07_InvalidCredentialsRejected(t *testing.T) {
	f := newOWASPFixture(t, nil)
	userinfo := "/v1/auth/userinfo"
	configPath := "/v1/agent/" + f.agentA + "/configuration"

	for name, tc := range map[string]struct {
		path string
		opt  reqOpt
	}{
		"revoked session":             {userinfo, bearer(f.revokedTok)},
		"expired session":             {userinfo, bearer(f.expTok)},
		"tampered session token":      {userinfo, bearer(f.tokenA + "x")},
		"truncated session token":     {userinfo, bearer(f.tokenA[:len(f.tokenA)-1])},
		"session token hash as token": {userinfo, bearer(middleware.HashAPIKeyForTests(f.tokenA))},
		"basic scheme":                {userinfo, header("Authorization", "Basic "+f.tokenA)},
		"no scheme":                   {userinfo, header("Authorization", f.tokenA)},
		"agent key as bearer":         {userinfo, bearer(f.keyA)},
		"wrong agent key":             {configPath, agentKey(f.keyB)},
		"empty agent key":             {configPath, agentKey("")},
		"agent key hash as key":       {configPath, agentKey(middleware.HashAPIKeyForTests(f.keyA))},
		"session token as agent key":  {configPath, agentKey(f.tokenA)},
	} {
		if w := f.do(http.MethodGet, tc.path, "", tc.opt); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: got %d, want 401", name, w.Code)
		}
	}
}

func TestOWASP_A07_AgentAuthFailuresDoNotEnableEnumeration(t *testing.T) {
	f := newOWASPFixture(t, nil)
	unknown := f.do(http.MethodGet, "/v1/agent/"+uuid.Must(uuid.NewV7()).String()+"/configuration", "", agentKey(f.keyA))
	wrongKey := f.do(http.MethodGet, "/v1/agent/"+f.agentB+"/configuration", "", agentKey("sk_live_wrong"))

	if unknown.Code != wrongKey.Code || unknown.Body.String() != wrongKey.Body.String() {
		t.Errorf("unknown agent (%d %s) and wrong key (%d %s) must be indistinguishable",
			unknown.Code, unknown.Body.String(), wrongKey.Code, wrongKey.Body.String())
	}
}

func TestOWASP_A07_LogoutAndRefreshInvalidateOldToken(t *testing.T) {
	f := newOWASPFixture(t, nil)

	if w := f.do(http.MethodPost, "/v1/auth/logout", "{}", bearer(f.tokenA)); !is2xx(w.Code) && w.Code != http.StatusFound {
		t.Fatalf("logout: got %d", w.Code)
	}
	if w := f.do(http.MethodGet, "/v1/auth/userinfo", "", bearer(f.tokenA)); w.Code != http.StatusUnauthorized {
		t.Errorf("token still valid after logout: got %d", w.Code)
	}

	w := f.do(http.MethodPost, "/v1/auth/refresh", "", bearer(f.tokenB))
	if w.Code != http.StatusOK {
		t.Fatalf("refresh: got %d %s", w.Code, w.Body.String())
	}
	if w := f.do(http.MethodGet, "/v1/auth/userinfo", "", bearer(f.tokenB)); w.Code != http.StatusUnauthorized {
		t.Errorf("pre-refresh token still valid: got %d", w.Code)
	}
}

// ─── A03 Injection ──────────────────────────────────────────────────────────

var injectionPayloads = []string{
	`' OR '1'='1`,
	`' OR 1=1--`,
	`'; DROP TABLE agents; --`,
	`" OR ""="`,
	`1; SELECT * FROM sessions`,
	`admin'--`,
	`%27%20OR%201%3D1`,
	`$(id)`,
	"\x00",
}

func TestOWASP_A03_SQLInjectionInCredentialsAndPath(t *testing.T) {
	f := newOWASPFixture(t, nil)
	countRows := func(table string) int {
		var n int
		if err := f.db.DB().QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return n
	}
	agentsBefore, sessionsBefore, usersBefore := countRows("agents"), countRows("sessions"), countRows("users")

	for _, p := range injectionPayloads {
		safeHeader := strings.ReplaceAll(p, "\x00", "%00") // NUL is not a legal header byte
		checks := []*httptest.ResponseRecorder{
			f.do(http.MethodGet, "/v1/auth/userinfo", "", bearer(safeHeader)),
			f.do(http.MethodGet, "/v1/agents", "", bearer(f.tokenA+safeHeader)),
			f.do(http.MethodGet, "/v1/agent/"+f.agentA+"/configuration", "", agentKey(safeHeader)),
			f.do(http.MethodGet, "/v1/agent/"+url.PathEscape(p)+"/configuration", "", agentKey(f.keyA)),
			f.do(http.MethodGet, "/v1/agents/"+url.PathEscape(p), "", bearer(f.tokenA)),
			f.do(http.MethodGet, "/v1/agent/"+url.PathEscape(p)+"/claim-status", ""),
		}
		for i, w := range checks {
			if is2xx(w.Code) || w.Code >= 500 {
				t.Errorf("payload %q request #%d: got %d, want 4xx", p, i, w.Code)
			}
		}
	}

	if a, s, u := countRows("agents"), countRows("sessions"), countRows("users"); a != agentsBefore || s != sessionsBefore || u != usersBefore {
		t.Errorf("row counts changed: agents %d->%d sessions %d->%d users %d->%d", agentsBefore, a, sessionsBefore, s, usersBefore, u)
	}
}

func TestOWASP_A03_ReflectedInputIsNotRenderedAsHTML(t *testing.T) {
	f := newOWASPFixture(t, nil)
	q := url.Values{
		"provider":              {`<script>alert(1)</script>`},
		"scope":                 {"openid"},
		"state":                 {"s"},
		"code_challenge":        {owaspValidChallenge},
		"code_challenge_method": {"S256"},
	}
	w := f.do(http.MethodGet, "/v1/auth/oauth2/authorize?"+q.Encode(), "")

	if w.Code != http.StatusBadRequest {
		t.Fatalf("got %d, want 400", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing X-Content-Type-Options: nosniff")
	}
	if strings.Contains(w.Body.String(), "<script>") {
		t.Errorf("unescaped HTML reflected in response: %s", w.Body.String())
	}
}

// ─── A04 Insecure Design ────────────────────────────────────────────────────

func TestOWASP_A04_OversizedBodiesRejected(t *testing.T) {
	f := newOWASPFixture(t, func(c *config.Config) { c.Server.MaxRequestBodyBytes = 1024 })
	big := `{"hostname":"` + strings.Repeat("a", 4096) + `"}`

	if w := f.do(http.MethodPost, "/v1/agent/register", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("declared oversized body: got %d, want 413", w.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/agent/register", strings.NewReader(big))
	req.Header.Set("Content-Type", "application/json")
	req.ContentLength = -1
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	if is2xx(w.Code) || w.Code >= 500 {
		t.Errorf("chunked oversized body: got %d, want 4xx", w.Code)
	}
}

func TestOWASP_A04_PKCEDowngradeRejectedOverHTTP(t *testing.T) {
	f := newOWASPFixture(t, nil)
	q := url.Values{
		"provider":              {"teststatic"},
		"scope":                 {"openid"},
		"state":                 {"s"},
		"code_challenge":        {owaspValidChallenge},
		"code_challenge_method": {"plain"},
	}
	w := f.do(http.MethodGet, "/v1/auth/oauth2/authorize?"+q.Encode(), "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_request") {
		t.Errorf("plain PKCE: got %d %s, want 400 invalid_request", w.Code, w.Body.String())
	}
}

// ─── A05 Security Misconfiguration ──────────────────────────────────────────

func TestOWASP_A05_SecurityHeadersOnAllResponses(t *testing.T) {
	f := newOWASPFixture(t, nil)
	for _, w := range []*httptest.ResponseRecorder{
		f.do(http.MethodGet, "/healthz", ""),
		f.do(http.MethodGet, "/v1/auth/userinfo", ""),
		f.do(http.MethodGet, "/does-not-exist", ""),
		f.do(http.MethodGet, "/test-panic", ""),
	} {
		for _, h := range []string{"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy", "Cache-Control"} {
			if w.Header().Get(h) == "" {
				t.Errorf("status %d response missing %s", w.Code, h)
			}
		}
	}
}

func TestOWASP_A05_PanicDoesNotLeakInternals(t *testing.T) {
	f := newOWASPFixture(t, nil)
	w := f.do(http.MethodGet, "/test-panic", "")

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("got %d, want 500", w.Code)
	}
	for _, leak := range []string{"hunter2", "goroutine", ".go:", "panic"} {
		if strings.Contains(w.Body.String(), leak) {
			t.Errorf("500 body leaks %q: %s", leak, w.Body.String())
		}
	}
}

func TestOWASP_A05_CORSDoesNotReflectArbitraryOrigins(t *testing.T) {
	f := newOWASPFixture(t, func(c *config.Config) { c.CORS.Origin = "https://app.example" })
	w := f.do(http.MethodOptions, "/v1/agents", "", header("Origin", "https://evil.example"))

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Errorf("Access-Control-Allow-Origin = %q, want configured origin only", got)
	}
	if w.Header().Get("Access-Control-Allow-Credentials") == "true" {
		t.Error("credentials must not be allowed cross-origin")
	}

	f = newOWASPFixture(t, nil)
	if got := f.do(http.MethodGet, "/healthz", "", header("Origin", "https://evil.example")).Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("CORS disabled by default, got Access-Control-Allow-Origin %q", got)
	}
}

func TestOWASP_A05_UnsupportedMethodsRejected(t *testing.T) {
	f := newOWASPFixture(t, nil)
	for _, m := range []string{http.MethodTrace, http.MethodPut, "PROPFIND"} {
		if w := f.do(m, "/healthz", ""); is2xx(w.Code) {
			t.Errorf("%s /healthz: got %d, want non-2xx", m, w.Code)
		}
	}
}

// ─── A09 Security Logging & Monitoring Failures ─────────────────────────────

func TestOWASP_A09_CredentialsNeverLoggedButFailuresAre(t *testing.T) {
	f := newOWASPFixture(t, nil)
	f.do(http.MethodGet, "/v1/agent/"+f.agentA+"/configuration", "", agentKey(f.keyA))
	f.do(http.MethodGet, "/v1/agent/"+f.agentB+"/configuration", "", agentKey(f.keyA))
	f.do(http.MethodGet, "/v1/auth/userinfo", "", bearer(f.tokenA))
	f.do(http.MethodGet, "/v1/agents", "")

	logs := f.logs.String()
	for _, secret := range []string{f.keyA, f.tokenA} {
		if strings.Contains(logs, secret) {
			t.Errorf("credential %q found in logs", secret)
		}
	}
	if !strings.Contains(logs, "No authentication provided") {
		t.Error("missing-credential attempt was not logged")
	}
	if !strings.Contains(logs, "Invalid authentication") {
		t.Error("invalid-credential attempt was not logged")
	}
}
