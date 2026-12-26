package agent_delete

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	api "github.com/smotra-monitoring/server/internal/api/v1"
	"github.com/smotra-monitoring/server/internal/database"
	"github.com/smotra-monitoring/server/internal/database/queries"
	"github.com/smotra-monitoring/server/internal/logger"
	"github.com/smotra-monitoring/server/internal/middleware"
	"github.com/smotra-monitoring/server/internal/testutil"
)

// testServerImpl serves only DeleteAgent (with OAuth2 enforcement, as the production wrapper does);
// all other operations are nil and never routed to in these tests.
type testServerImpl struct {
	api.StrictServerInterface
	*Handler
}

func (s *testServerImpl) DeleteAgent(ctx context.Context, req api.DeleteAgentRequestObject) (api.DeleteAgentResponseObject, error) {
	authInfo, ok := ctx.Value(middleware.AuthContextKey).(*middleware.AuthInfo)
	if !ok || authInfo == nil || !authInfo.Authenticated || authInfo.AuthType != "oauth2" || authInfo.UserID == "" || authInfo.SessionID == "" {
		return api.DeleteAgent401JSONResponse{UnauthorizedJSONResponse: sessionUnauthorized}, nil
	}
	return s.Handle(ctx, req)
}

func setupRouter(db database.Database, handler *Handler) *chi.Mux {
	log := logger.Default()
	r := chi.NewRouter()
	r.Use(middleware.AgentAPIKeyAuth(log, db))
	r.Use(middleware.OAuth2Auth(log, db))
	api.HandlerFromMux(api.NewStrictHandler(&testServerImpl{Handler: handler}, nil), r)
	return r
}

type testFixture struct {
	db           database.Database
	sessionToken string
	agentID      string
	agentAPIKey  string
	otherAgentID string
	endpointID   string
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func newID() string { return uuid.Must(uuid.NewV7()).String() }

// setupDB creates two workspaces; the session user belongs to the first.
// The first workspace's agent has a tag, a linked endpoint, a check result and vitals.
func setupDB(t *testing.T) testFixture {
	t.Helper()
	db := testutil.SetupTestPostgresDB(t)
	ctx := context.Background()
	testutil.ApplyMigrations(t, ctx, db.DB(), "../../../data/db/prod/migrations")
	sqlDB := db.DB()
	q := queries.New(sqlDB)

	tenantID, workspaceID, otherWorkspaceID, userID := newID(), newID(), newID(), newID()
	mustExec(t, sqlDB, `INSERT INTO tenants (id, name) VALUES ($1, $2)`, tenantID, "Test Tenant")
	mustExec(t, sqlDB, `INSERT INTO workspaces (id, tenant_id, name) VALUES ($1, $2, $3)`, workspaceID, tenantID, "Primary")
	mustExec(t, sqlDB, `INSERT INTO workspaces (id, tenant_id, name) VALUES ($1, $2, $3)`, otherWorkspaceID, tenantID, "Other")
	mustExec(t, sqlDB, `INSERT INTO users (id, workspace_id, oauth_provider, oauth_subject, display_name) VALUES ($1, $2, $3, $4, $5)`,
		userID, workspaceID, "test_provider", "sub-123", "Test User")

	plainToken := "test-session-token-abc123"
	now := time.Now().UTC()
	if _, err := q.CreateSession(ctx, queries.CreateSessionParams{
		ID:                newID(),
		UserID:            userID,
		TokenHash:         middleware.HashAPIKeyForTests(plainToken),
		SlidingExpiresAt:  now.Add(24 * time.Hour),
		ExpiresAt:         now.Add(24 * time.Hour),
		Oauth2Provider:    "test_provider",
		Oauth2AccessToken: "fake-access-token",
		Oauth2TokenType:   "Bearer",
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}

	agentID, otherAgentID := newID(), newID()
	agentAPIKey := "sk_test_agent_key_123456"
	if _, err := q.CreateAgent(ctx, queries.CreateAgentParams{
		ID: agentID, WorkspaceID: workspaceID, Name: "agent-alpha",
		ApiKeyHash: middleware.HashAPIKeyForTests(agentAPIKey), BaseConfig: `{}`,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if _, err := q.CreateAgent(ctx, queries.CreateAgentParams{
		ID: otherAgentID, WorkspaceID: otherWorkspaceID, Name: "agent-other",
		ApiKeyHash: middleware.HashAPIKeyForTests("key-other"), BaseConfig: `{}`,
	}); err != nil {
		t.Fatalf("create other agent: %v", err)
	}

	// Dependent rows that must cascade or be unlinked.
	tagID, endpointID, checkID := newID(), newID(), newID()
	mustExec(t, sqlDB, `INSERT INTO tags (id, workspace_id, name, scope) VALUES ($1, $2, $3, 'agent')`, tagID, workspaceID, "prod")
	mustExec(t, sqlDB, `INSERT INTO agent_tags (agent_id, tag_id) VALUES ($1, $2)`, agentID, tagID)
	mustExec(t, sqlDB, `INSERT INTO endpoints (id, workspace_id, address, is_agent, linked_agent_id) VALUES ($1, $2, $3, TRUE, $4)`,
		endpointID, workspaceID, "10.0.0.1", agentID)
	mustExec(t, sqlDB, `INSERT INTO check_results (id, agent_id, endpoint_id, check_type, success, checked_at) VALUES ($1, $2, $3, 'ping', TRUE, $4)`,
		checkID, agentID, endpointID, now)
	mustExec(t, sqlDB, `INSERT INTO check_results_ping (check_id, resolved_ip) VALUES ($1, $2)`, checkID, "10.0.0.1")
	mustExec(t, sqlDB, `INSERT INTO agent_vitals (id, agent_id) VALUES ($1, $2)`, newID(), agentID)

	return testFixture{
		db:           db,
		sessionToken: plainToken,
		agentID:      agentID,
		agentAPIKey:  agentAPIKey,
		otherAgentID: otherAgentID,
		endpointID:   endpointID,
	}
}

func doDelete(router http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodDelete, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func TestDeleteAgent_Integration_Success_CascadesDependents(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	fx := setupDB(t)
	handler := NewHandler(logger.Default(), fx.db)
	router := setupRouter(fx.db, handler)
	db := fx.db.DB()

	w := doDelete(router, "/agents/"+fx.agentID, map[string]string{"Authorization": "Bearer " + fx.sessionToken})
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d. Body: %s", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Errorf("expected empty body, got %q", w.Body.String())
	}

	if n := count(t, db, `SELECT COUNT(*) FROM agents WHERE id = $1`, fx.agentID); n != 0 {
		t.Errorf("agent row still present")
	}
	for _, table := range []string{"agent_tags", "agent_vitals", "check_results"} {
		if n := count(t, db, `SELECT COUNT(*) FROM `+table+` WHERE agent_id = $1`, fx.agentID); n != 0 {
			t.Errorf("%s rows not cascaded: %d left", table, n)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM check_results_ping`); n != 0 {
		t.Errorf("check_results_ping rows not cascaded: %d left", n)
	}

	// The endpoint survives but is no longer linked.
	var linked sql.NullString
	if err := db.QueryRowContext(context.Background(), `SELECT linked_agent_id FROM endpoints WHERE id = $1`, fx.endpointID).Scan(&linked); err != nil {
		t.Fatalf("endpoint should still exist: %v", err)
	}
	if linked.Valid {
		t.Errorf("expected linked_agent_id NULL, got %q", linked.String)
	}

	// The agent's API key no longer verifies.
	if _, err := queries.New(db).VerifyAgentAPIKey(context.Background(), fx.agentID); err != sql.ErrNoRows {
		t.Errorf("expected sql.ErrNoRows for deleted agent key lookup, got %v", err)
	}

	// A second delete is a 404.
	w = doDelete(router, "/agents/"+fx.agentID, map[string]string{"Authorization": "Bearer " + fx.sessionToken})
	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404 on repeat delete, got %d", w.Code)
	}

	// The other workspace's agent is untouched.
	if n := count(t, db, `SELECT COUNT(*) FROM agents WHERE id = $1`, fx.otherAgentID); n != 1 {
		t.Errorf("other workspace agent was affected")
	}

	if handler.deleteSuccessTotal.Load() != 1 {
		t.Errorf("expected deleteSuccessTotal=1, got %d", handler.deleteSuccessTotal.Load())
	}
	if handler.deleteNotFoundTotal.Load() != 1 {
		t.Errorf("expected deleteNotFoundTotal=1, got %d", handler.deleteNotFoundTotal.Load())
	}
}

func TestDeleteAgent_Integration_ForeignWorkspace_Returns401AndKeepsAgent(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	fx := setupDB(t)
	handler := NewHandler(logger.Default(), fx.db)
	router := setupRouter(fx.db, handler)

	w := doDelete(router, "/agents/"+fx.otherAgentID, map[string]string{"Authorization": "Bearer " + fx.sessionToken})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d. Body: %s", w.Code, w.Body.String())
	}
	if n := count(t, fx.db.DB(), `SELECT COUNT(*) FROM agents WHERE id = $1`, fx.otherAgentID); n != 1 {
		t.Error("foreign agent must not be deleted")
	}
	if handler.deleteWorkspaceDeniedTotal.Load() != 1 {
		t.Errorf("expected deleteWorkspaceDeniedTotal=1, got %d", handler.deleteWorkspaceDeniedTotal.Load())
	}
	if handler.deleteFailureTotal.Load() != 1 {
		t.Errorf("expected deleteFailureTotal=1, got %d", handler.deleteFailureTotal.Load())
	}
}

func TestDeleteAgent_Integration_NotFound(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	fx := setupDB(t)
	handler := NewHandler(logger.Default(), fx.db)
	router := setupRouter(fx.db, handler)

	w := doDelete(router, "/agents/"+newID(), map[string]string{"Authorization": "Bearer " + fx.sessionToken})
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d. Body: %s", w.Code, w.Body.String())
	}
	if handler.deleteNotFoundTotal.Load() != 1 {
		t.Errorf("expected deleteNotFoundTotal=1, got %d", handler.deleteNotFoundTotal.Load())
	}
}

func TestDeleteAgent_Integration_UnauthenticatedAndAgentAPIKey_Return401(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	fx := setupDB(t)
	handler := NewHandler(logger.Default(), fx.db)
	router := setupRouter(fx.db, handler)

	for name, headers := range map[string]map[string]string{
		"no auth":             nil,
		"agent api key":       {"X-Agent-API-Key": fx.agentAPIKey},
		"invalid session key": {"Authorization": "Bearer not-a-session"},
	} {
		t.Run(name, func(t *testing.T) {
			w := doDelete(router, "/agents/"+fx.agentID, headers)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("expected 401, got %d", w.Code)
			}
			if n := count(t, fx.db.DB(), `SELECT COUNT(*) FROM agents WHERE id = $1`, fx.agentID); n != 1 {
				t.Error("agent must not be deleted without a valid session")
			}
		})
	}
}

func TestDeleteAgent_Integration_MissingUser_Returns401(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	fx := setupDB(t)
	handler := NewHandler(logger.Default(), fx.db)

	resp, err := handler.Handle(oauth2Ctx(newID()), buildDeleteRequest(uuid.MustParse(fx.agentID)))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := resp.(api.DeleteAgent401JSONResponse); !ok {
		t.Errorf("expected DeleteAgent401JSONResponse, got %T", resp)
	}
	if n := count(t, fx.db.DB(), `SELECT COUNT(*) FROM agents WHERE id = $1`, fx.agentID); n != 1 {
		t.Error("agent must not be deleted when the user is missing")
	}
}

func TestDeleteAgent_Integration_MalformedUUID_Returns400(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	fx := setupDB(t)
	router := setupRouter(fx.db, NewHandler(logger.Default(), fx.db))

	w := doDelete(router, "/agents/not-a-uuid", map[string]string{"Authorization": "Bearer " + fx.sessionToken})
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d. Body: %s", w.Code, w.Body.String())
	}
}

func TestDeleteAgent_Integration_MetricsOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping integration test in short mode")
	}

	fx := setupDB(t)
	handler := NewHandler(logger.Default(), fx.db)
	router := setupRouter(fx.db, handler)

	// 1 success + 1 not found + 1 workspace denied
	for _, id := range []string{fx.agentID, newID(), fx.otherAgentID} {
		doDelete(router, "/agents/"+id, map[string]string{"Authorization": "Bearer " + fx.sessionToken})
	}

	out := handler.GetMetrics()
	for _, expected := range []string{
		"smotra_agent_delete_attempts_total 3",
		"smotra_agent_delete_success_total 1",
		"smotra_agent_delete_failure_total 2",
		"smotra_agent_delete_not_found_total 1",
		"smotra_agent_delete_workspace_denied_total 1",
	} {
		if !strings.Contains(out, expected) {
			t.Errorf("expected %q in metrics output, got:\n%s", expected, out)
		}
	}
}
