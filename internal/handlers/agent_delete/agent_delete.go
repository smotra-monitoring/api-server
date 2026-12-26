package agent_delete

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"

	api "github.com/smotra-monitoring/server/internal/api/v1"
	"github.com/smotra-monitoring/server/internal/database"
	"github.com/smotra-monitoring/server/internal/database/queries"
	"github.com/smotra-monitoring/server/internal/logger"
	"github.com/smotra-monitoring/server/internal/middleware"
)

var sessionUnauthorized = api.UnauthorizedJSONResponse{
	Error:   "unauthorized",
	Message: "Valid session required",
}

// Handler handles requests to remove an agent from an authenticated user's workspace.
type Handler struct {
	logger *logger.Logger
	db     database.Database

	// Metrics
	deleteAttemptsTotal        atomic.Uint64
	deleteSuccessTotal         atomic.Uint64
	deleteFailureTotal         atomic.Uint64
	deleteNotFoundTotal        atomic.Uint64
	deleteWorkspaceDeniedTotal atomic.Uint64
}

// NewHandler creates a new agent removal handler.
func NewHandler(log *logger.Logger, db database.Database) *Handler {
	return &Handler{
		logger: log.WithComponent("agent_delete"),
		db:     db,
	}
}

func notFound() api.DeleteAgent404JSONResponse {
	return api.DeleteAgent404JSONResponse{
		NotFoundJSONResponse: api.NotFoundJSONResponse{
			Error:   "not_found",
			Message: "Agent not found",
		},
	}
}

// Handle permanently removes an agent belonging to the authenticated user's workspace.
func (h *Handler) Handle(ctx context.Context, req api.DeleteAgentRequestObject) (api.DeleteAgentResponseObject, error) {
	h.deleteAttemptsTotal.Add(1)

	// Auth is guaranteed by AuthenticatedHandler; cast directly.
	authInfo := ctx.Value(middleware.AuthContextKey).(*middleware.AuthInfo)
	userID := authInfo.UserID
	agentID := req.AgentId.String()

	q := queries.New(h.db.DB())

	// Fetch the agent first; unknown agent returns 404 before the ownership check.
	agentRecord, err := q.GetAgentByID(ctx, agentID)
	if err != nil {
		h.deleteFailureTotal.Add(1)
		if errors.Is(err, sql.ErrNoRows) {
			h.deleteNotFoundTotal.Add(1)
			h.logger.WarnContext(ctx, "Agent not found", slog.String("agent_id", agentID), slog.String("user_id", userID))
			return notFound(), nil
		}
		h.logger.ErrorContext(ctx, "Failed to retrieve agent", slog.String("agent_id", agentID), slog.String("error", err.Error()))
		return api.DeleteAgent500JSONResponse{
			InternalServerErrorJSONResponse: api.InternalServerErrorJSONResponse{
				Error:   "database_error",
				Message: "Failed to retrieve agent",
			},
		}, nil
	}

	// A missing user or foreign workspace returns 401 so the response never
	// confirms the agent exists to unauthorized workspaces.
	user, err := q.GetUserByID(ctx, userID)
	if err != nil {
		h.deleteFailureTotal.Add(1)
		if errors.Is(err, sql.ErrNoRows) {
			h.logger.WarnContext(ctx, "User not found for delete agent", slog.String("user_id", userID), slog.String("agent_id", agentID))
			return api.DeleteAgent401JSONResponse{UnauthorizedJSONResponse: sessionUnauthorized}, nil
		}
		h.logger.ErrorContext(ctx, "Failed to retrieve user", slog.String("user_id", userID), slog.String("agent_id", agentID), slog.String("error", err.Error()))
		return api.DeleteAgent500JSONResponse{
			InternalServerErrorJSONResponse: api.InternalServerErrorJSONResponse{
				Error:   "database_error",
				Message: "Failed to authorize request",
			},
		}, nil
	}

	if user.WorkspaceID != agentRecord.WorkspaceID {
		h.deleteFailureTotal.Add(1)
		h.deleteWorkspaceDeniedTotal.Add(1)
		h.logger.WarnContext(ctx, "OAuth2 user denied removal of agent outside workspace", slog.String("user_id", userID), slog.String("agent_id", agentID))
		return api.DeleteAgent401JSONResponse{UnauthorizedJSONResponse: sessionUnauthorized}, nil
	}

	deleted, err := h.deleteAgent(ctx, agentID)
	if err != nil {
		h.deleteFailureTotal.Add(1)
		h.logger.ErrorContext(ctx, "Failed to delete agent", slog.String("agent_id", agentID), slog.String("error", err.Error()))
		return api.DeleteAgent500JSONResponse{
			InternalServerErrorJSONResponse: api.InternalServerErrorJSONResponse{
				Error:   "database_error",
				Message: "Failed to delete agent",
			},
		}, nil
	}

	// Zero rows means a concurrent request removed the agent after the lookup.
	if deleted == 0 {
		h.deleteFailureTotal.Add(1)
		h.deleteNotFoundTotal.Add(1)
		return notFound(), nil
	}

	h.deleteSuccessTotal.Add(1)
	h.logger.InfoContext(ctx, "Agent deleted", slog.String("agent_id", agentID), slog.String("user_id", userID), slog.String("workspace_id", agentRecord.WorkspaceID))
	return api.DeleteAgent204Response{}, nil
}

// deleteAgent removes the agent and its check detail rows in one transaction.
func (h *Handler) deleteAgent(ctx context.Context, agentID string) (int64, error) {
	tx, err := h.db.DB().BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	q := queries.New(tx)
	if err := q.DeleteCheckResultDetailsByAgent(ctx, agentID); err != nil {
		return 0, err
	}
	deleted, err := q.DeleteAgent(ctx, agentID)
	if err != nil {
		return 0, err
	}
	return deleted, tx.Commit()
}

// GetMetrics returns current handler metrics in Prometheus format.
func (h *Handler) GetMetrics() string {
	out := ""

	out += "# HELP smotra_agent_delete_attempts_total Total requests to delete an agent\n"
	out += "# TYPE smotra_agent_delete_attempts_total counter\n"
	out += fmt.Sprintf("smotra_agent_delete_attempts_total %d\n", h.deleteAttemptsTotal.Load())
	out += "\n"

	out += "# HELP smotra_agent_delete_success_total Successful delete agent responses\n"
	out += "# TYPE smotra_agent_delete_success_total counter\n"
	out += fmt.Sprintf("smotra_agent_delete_success_total %d\n", h.deleteSuccessTotal.Load())
	out += "\n"

	out += "# HELP smotra_agent_delete_failure_total Failed delete agent responses\n"
	out += "# TYPE smotra_agent_delete_failure_total counter\n"
	out += fmt.Sprintf("smotra_agent_delete_failure_total %d\n", h.deleteFailureTotal.Load())
	out += "\n"

	out += "# HELP smotra_agent_delete_not_found_total Delete agent requests where agent was not found\n"
	out += "# TYPE smotra_agent_delete_not_found_total counter\n"
	out += fmt.Sprintf("smotra_agent_delete_not_found_total %d\n", h.deleteNotFoundTotal.Load())
	out += "\n"

	out += "# HELP smotra_agent_delete_workspace_denied_total Delete agent requests denied due to workspace mismatch\n"
	out += "# TYPE smotra_agent_delete_workspace_denied_total counter\n"
	out += fmt.Sprintf("smotra_agent_delete_workspace_denied_total %d\n", h.deleteWorkspaceDeniedTotal.Load())

	return out
}
