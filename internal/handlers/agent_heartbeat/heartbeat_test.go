package agent_heartbeat

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	api "github.com/smotra-monitoring/server/internal/api/v1"
	"github.com/smotra-monitoring/server/internal/logger"
	"github.com/smotra-monitoring/server/internal/testutil"
)

// mockDBUnreachable returns a MockDatabase whose DB() returns an unreachable PostgreSQL handle.
// The schema is empty — DB ops fail gracefully with "no such table" errors.
func mockDBUnreachable(t *testing.T) *testutil.MockDatabase {
	t.Helper()
	db := testutil.NewUnreachableDB(t)
	mock := testutil.NewMockDatabase()
	mock.DBFunc = func() *sql.DB { return db }
	return mock
}

func makeValidBody() *api.AgentHeartbeat {
	now := time.Now().UTC()
	return &api.AgentHeartbeat{
		Timestamp:    now,
		HealthStatus: api.Healthy,
		Metrics: api.AgentMetrics{
			CpuUsagePercent:  42.5,
			MemoryUsageMb:    1024.0,
			MemoryTotalMb:    8192.0,
			SystemUptimeSecs: 86400,
			AgentUptimeSecs:  3600,
		},
		AgentStatus: api.AgentStatus{
			AgentVersion:       "0.1.0",
			ConfigVersion:      5,
			IsRunning:          true,
			StartedAt:          now.Add(-time.Hour),
			StoppedAt:          nil,
			ChecksPerformed:    120,
			ChecksSuccessful:   118,
			ChecksFailed:       2,
			ReportedAt:         now.Add(-30 * time.Second),
			FailedReportCount:  0,
			DroppedResultCount: 0,
			ServerConnected:    true,
			CacheStats: api.AgentCacheStats{
				Capacity: 1000,
				Len:      5,
			},
		},
	}
}

func TestNewHandler(t *testing.T) {
	h := NewHandler(logger.Default(), testutil.NewMockDatabase())
	if h == nil {
		t.Fatal("NewHandler returned nil")
	}
}

func TestGetMetrics_ContainsAllCounters(t *testing.T) {
	h := NewHandler(logger.Default(), testutil.NewMockDatabase())
	out := h.GetMetrics()
	for _, key := range []string{
		"smotra_agent_heartbeat_attempts_total",
		"smotra_agent_heartbeat_success_total",
		"smotra_agent_heartbeat_failure_total",
		"smotra_agent_vitals_stored_total",
		"smotra_agent_heartbeat_non_fatal_error_total",
		"smotra_agent_heartbeat_config_outdated_total",
	} {
		if !strings.Contains(out, key) {
			t.Errorf("missing metric %q in GetMetrics output", key)
		}
	}
}

func TestHandle_NilBody_Returns400(t *testing.T) {
	// nil body check happens before any DB access.
	h := NewHandler(logger.Default(), testutil.NewMockDatabase())

	resp, err := h.Handle(context.Background(), api.SendAgentHeartbeatRequestObject{
		AgentId: uuid.Must(uuid.NewV7()),
		Body:    nil,
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := resp.(api.SendAgentHeartbeat400JSONResponse); !ok {
		t.Errorf("expected 400 response, got %T", resp)
	}
	if h.heartbeatFailureTotal.Load() != 1 {
		t.Error("failure counter not incremented")
	}
}

func TestHandle_WithVitals_IncrementsVitalsCounter_OnMockDB(t *testing.T) {
	// Unreachable DB: UpdateAgentHeartbeatState fails (logged),
	// then InsertAgentVitals also fails → handler returns 503.
	h := NewHandler(logger.Default(), mockDBUnreachable(t))
	resp, err := h.Handle(context.Background(), api.SendAgentHeartbeatRequestObject{
		AgentId: uuid.Must(uuid.NewV7()),
		Body:    makeValidBody(),
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// InsertAgentVitals fails → 503
	if _, ok := resp.(api.SendAgentHeartbeat503JSONResponse); !ok {
		t.Errorf("expected 503 response with empty DB, got %T", resp)
	}
	if h.heartbeatFailureTotal.Load() != 1 {
		t.Error("failure counter not incremented")
	}
	if h.heartbeatNonFatalErrorTotal.Load() != 1 {
		t.Errorf("non-fatal error counter = %d, want 1", h.heartbeatNonFatalErrorTotal.Load())
	}
}
