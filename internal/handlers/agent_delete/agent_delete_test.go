package agent_delete

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/google/uuid"
	_ "github.com/mattn/go-sqlite3"
	api "github.com/smotra-monitoring/server/internal/api/v1"
	"github.com/smotra-monitoring/server/internal/logger"
	"github.com/smotra-monitoring/server/internal/middleware"
	"github.com/smotra-monitoring/server/internal/testutil"
)

// emptyDBMock returns a MockDatabase whose DB() is an open in-memory SQLite with no schema.
// DB operations fail with "no such table", which exercises error paths.
func emptyDBMock(t *testing.T) *testutil.MockDatabase {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("open in-memory sqlite: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	mock := testutil.NewMockDatabase()
	mock.DBFunc = func() *sql.DB { return db }
	return mock
}

func oauth2Ctx(userID string) context.Context {
	return context.WithValue(context.Background(), middleware.AuthContextKey, &middleware.AuthInfo{
		AuthType:      "oauth2",
		Authenticated: true,
		UserID:        userID,
		SessionID:     "test-session",
	})
}

func buildDeleteRequest(agentID uuid.UUID) api.DeleteAgentRequestObject {
	return api.DeleteAgentRequestObject{AgentId: api.UUIDv7(agentID)}
}

func TestNewHandler(t *testing.T) {
	if NewHandler(logger.Default(), testutil.NewMockDatabase()) == nil {
		t.Fatal("NewHandler returned nil")
	}
}

func TestGetMetrics_ContainsAllCountersWithZeroValues(t *testing.T) {
	out := NewHandler(logger.Default(), testutil.NewMockDatabase()).GetMetrics()
	for _, name := range []string{
		"smotra_agent_delete_attempts_total",
		"smotra_agent_delete_success_total",
		"smotra_agent_delete_failure_total",
		"smotra_agent_delete_not_found_total",
		"smotra_agent_delete_workspace_denied_total",
	} {
		if !strings.Contains(out, "# TYPE "+name+" counter") {
			t.Errorf("missing metric %q in GetMetrics output", name)
		}
		if !strings.Contains(out, name+" 0") {
			t.Errorf("expected %q to start at 0, got:\n%s", name, out)
		}
	}
}

func TestHandle_DBError_Returns500(t *testing.T) {
	// No schema -> GetAgentByID fails with "no such table: agents".
	h := NewHandler(logger.Default(), emptyDBMock(t))

	resp, err := h.Handle(oauth2Ctx("user-123"), buildDeleteRequest(uuid.Must(uuid.NewV7())))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := resp.(api.DeleteAgent500JSONResponse); !ok {
		t.Errorf("expected DeleteAgent500JSONResponse, got %T", resp)
	}
	if h.deleteAttemptsTotal.Load() != 1 {
		t.Error("attempts counter not incremented")
	}
	if h.deleteFailureTotal.Load() != 1 {
		t.Error("failure counter not incremented on DB error")
	}
	if h.deleteSuccessTotal.Load() != 0 {
		t.Error("success counter must not be incremented on error")
	}
	if h.deleteNotFoundTotal.Load() != 0 {
		t.Error("not-found counter must not be incremented on DB error")
	}
}

func TestHandle_CountersIncrementOnEveryAttempt(t *testing.T) {
	h := NewHandler(logger.Default(), emptyDBMock(t))

	_, _ = h.Handle(oauth2Ctx("u1"), buildDeleteRequest(uuid.Must(uuid.NewV7())))
	_, _ = h.Handle(oauth2Ctx("u2"), buildDeleteRequest(uuid.Must(uuid.NewV7())))

	if h.deleteAttemptsTotal.Load() != 2 {
		t.Errorf("expected attempts=2, got %d", h.deleteAttemptsTotal.Load())
	}
	if h.deleteFailureTotal.Load() != 2 {
		t.Errorf("expected failures=2, got %d", h.deleteFailureTotal.Load())
	}
}
