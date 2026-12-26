package agent_configuration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	api "github.com/smotra-monitoring/server/internal/api/v1"
	"github.com/smotra-monitoring/server/internal/database/queries"
	"github.com/smotra-monitoring/server/internal/logger"
	"github.com/smotra-monitoring/server/internal/middleware"
	"github.com/smotra-monitoring/server/internal/testutil"
)

// testServerImpl wraps Handler and implements the full StrictServerInterface
type testServerImpl struct {
	*Handler
}

// RegisterAgentSelf delegates to agent register handler
func (t *testServerImpl) RegisterAgentSelf(ctx context.Context, request api.RegisterAgentSelfRequestObject) (api.RegisterAgentSelfResponseObject, error) {
	return nil, nil
}

// GetAgentClaimStatus delegates to agent claim status handler
func (t *testServerImpl) GetAgentClaimStatus(ctx context.Context, request api.GetAgentClaimStatusRequestObject) (api.GetAgentClaimStatusResponseObject, error) {
	return nil, nil
}

// ClaimAgent delegates to agent claim handler
func (t *testServerImpl) PostClaimAgent(ctx context.Context, request api.PostClaimAgentRequestObject) (api.PostClaimAgentResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) Logout(ctx context.Context, request api.LogoutRequestObject) (api.LogoutResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) ListSessions(ctx context.Context, req api.ListSessionsRequestObject) (api.ListSessionsResponseObject, error) {
	return nil, nil
}
func (t *testServerImpl) PurgeSessions(ctx context.Context, req api.PurgeSessionsRequestObject) (api.PurgeSessionsResponseObject, error) {
	return nil, nil
}
func (t *testServerImpl) PurgeSession(ctx context.Context, req api.PurgeSessionRequestObject) (api.PurgeSessionResponseObject, error) {
	return nil, nil
}
func (t *testServerImpl) AuthRefresh(ctx context.Context, req api.AuthRefreshRequestObject) (api.AuthRefreshResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) Oauth2Authorize(ctx context.Context, request api.Oauth2AuthorizeRequestObject) (api.Oauth2AuthorizeResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) Oauth2Callback(ctx context.Context, request api.Oauth2CallbackRequestObject) (api.Oauth2CallbackResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) Oauth2Revoke(ctx context.Context, request api.Oauth2RevokeRequestObject) (api.Oauth2RevokeResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) Oauth2Token(ctx context.Context, request api.Oauth2TokenRequestObject) (api.Oauth2TokenResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) GetUserInfo(ctx context.Context, request api.GetUserInfoRequestObject) (api.GetUserInfoResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) SubmitAgentResults(ctx context.Context, request api.SubmitAgentResultsRequestObject) (api.SubmitAgentResultsResponseObject, error) {
	return nil, nil
}

func (t *testServerImpl) SendAgentHeartbeat(ctx context.Context, request api.SendAgentHeartbeatRequestObject) (api.SendAgentHeartbeatResponseObject, error) {
	return nil, nil
}
func (t *testServerImpl) ListAgents(ctx context.Context, request api.ListAgentsRequestObject) (api.ListAgentsResponseObject, error) {
	return nil, nil
}
func (t *testServerImpl) DeleteAgent(ctx context.Context, request api.DeleteAgentRequestObject) (api.DeleteAgentResponseObject, error) {
	return nil, nil
}
func (t *testServerImpl) GetAgent(ctx context.Context, request api.GetAgentRequestObject) (api.GetAgentResponseObject, error) {
	return nil, nil
}

func setupTestRouter(handler *Handler) *chi.Mux {
	return setupTestRouterWithAuth(handler, &middleware.AuthInfo{AuthType: "agent_api_key", Authenticated: true})
}

// setupTestRouterWithAuth injects the AuthInfo that AuthenticatedHandler would normally guarantee.
func setupTestRouterWithAuth(handler *Handler, info *middleware.AuthInfo) *chi.Mux {
	testImpl := &testServerImpl{Handler: handler}
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), middleware.AuthContextKey, info)))
		})
	})
	strictHandler := api.NewStrictHandler(testImpl, nil)
	api.HandlerFromMux(strictHandler, r)
	return r
}

func TestGetAgentConfiguration_Integration(t *testing.T) {
	log := logger.Default()

	// Create a test PostgreSQL schema
	db := testutil.SetupTestPostgresDB(t)

	ctx := context.Background()

	// Apply schema manually (read from migration file)
	testutil.ApplyMigrations(t, ctx, db.DB(), "../../../data/db/prod/migrations")

	handler := NewHandler(log, db, "1.0.0")

	// Insert test data
	q := queries.New(db.DB())

	// Create a tenant
	tenantID := uuid.NewString()
	if _, err := db.DB().ExecContext(ctx, "INSERT INTO tenants (id, name) VALUES ($1, $2)", tenantID, "Test Tenant"); err != nil {
		t.Fatalf("Failed to create tenant: %v", err)
	}

	// Create a section
	workspaceID := uuid.NewString()
	if _, err := db.DB().ExecContext(ctx, "INSERT INTO workspaces (id, tenant_id, name) VALUES ($1, $2, $3)", workspaceID, tenantID, "Test Section"); err != nil {
		t.Fatalf("Failed to create section: %v", err)
	}

	// Create an agent with configuration
	agentID := uuid.NewString()
	baseConfig := `{
		"monitoring": {
			"interval_secs": 60,
			"timeout_secs": 5,
			"ping_count": 3,
			"max_concurrent": 10,
			"traceroute_on_failure": false,
			"traceroute_max_hops": 30
		},
		"server": {
			"url": "https://api.smotra.net",
			"api_key": "test-key",
			"heartbeat_interval_secs": 300,
			"verify_tls": true,
			"timeout_secs": 5,
			"retry_attempts": 3,
			"claiming": {"max_registration_retries": 5}
		},
		"storage": {
			"cache_dir": "./cache",
			"max_cached_results": 10000,
			"max_cache_age_secs": 86400,
			"cache_enabled": true,
			"cache_batch_size": 100,
			"cache_report_interval_secs": 60
		}
	}`

	_, err := q.CreateAgent(ctx, queries.CreateAgentParams{
		ID:          agentID,
		WorkspaceID: workspaceID,
		Name:        "Test Agent",
		ApiKeyHash:  "test-hash",
		BaseConfig:  baseConfig,
	})
	if err != nil {
		t.Fatalf("Failed to create agent: %v", err)
	}

	// Create tags for the agent
	agentTag1ID := uuid.NewString()
	if _, err := db.DB().ExecContext(ctx, "INSERT INTO tags (id, workspace_id, name, scope) VALUES ($1, $2, $3, $4)", agentTag1ID, workspaceID, "production", "agent"); err != nil {
		t.Fatalf("Failed to create tag: %v", err)
	}

	if _, err := db.DB().ExecContext(ctx, "INSERT INTO agent_tags (agent_id, tag_id) VALUES ($1, $2)", agentID, agentTag1ID); err != nil {
		t.Fatalf("Failed to link agent tag: %v", err)
	}

	// Create endpoints for the section (not per-agent)
	endpoint1ID := uuid.NewString()
	if _, err = db.DB().ExecContext(ctx, "INSERT INTO endpoints (id, workspace_id, address, enabled) VALUES ($1, $2, $3, $4)", endpoint1ID, workspaceID, "192.168.1.1", true); err != nil {
		t.Fatalf("Failed to create endpoint: %v", err)
	}

	endpoint2ID := uuid.NewString()
	if _, err = db.DB().ExecContext(ctx, "INSERT INTO endpoints (id, workspace_id, address, enabled) VALUES ($1, $2, $3, $4)", endpoint2ID, workspaceID, "8.8.8.8", true); err != nil {
		t.Fatalf("Failed to create endpoint: %v", err)
	}

	// Create endpoint tag
	endpointTag1ID := uuid.NewString()
	if _, err = db.DB().ExecContext(ctx, "INSERT INTO tags (id, workspace_id, name, scope) VALUES ($1, $2, $3, $4)", endpointTag1ID, workspaceID, "critical", "endpoint"); err != nil {
		t.Fatalf("Failed to create endpoint tag: %v", err)
	}

	if _, err = db.DB().ExecContext(ctx, "INSERT INTO endpoint_tags (endpoint_id, tag_id) VALUES ($1, $2)", endpoint1ID, endpointTag1ID); err != nil {
		t.Fatalf("Failed to link endpoint tag: %v", err)
	}

	// Link the same endpoint tag to endpoint2 so both are resolved via topology
	if _, err = db.DB().ExecContext(ctx, "INSERT INTO endpoint_tags (endpoint_id, tag_id) VALUES ($1, $2)", endpoint2ID, endpointTag1ID); err != nil {
		t.Fatalf("Failed to link endpoint2 tag: %v", err)
	}

	// Create a topology: agents tagged 'production' monitor endpoints tagged 'critical'
	topologyID := uuid.NewString()
	if _, err = db.DB().ExecContext(ctx, "INSERT INTO topologies (id, workspace_id, name, type, enabled) VALUES ($1, $2, $3, $4, $5)", topologyID, workspaceID, "Test Topology", "full-mesh", true); err != nil {
		t.Fatalf("Failed to create topology: %v", err)
	}
	if _, err = db.DB().ExecContext(ctx, "INSERT INTO topology_members (topology_id, tag_id, role) VALUES ($1, $2, $3)", topologyID, agentTag1ID, "monitor"); err != nil {
		t.Fatalf("Failed to add agent topology member: %v", err)
	}
	if _, err = db.DB().ExecContext(ctx, "INSERT INTO topology_members (topology_id, tag_id, role) VALUES ($1, $2, $3)", topologyID, endpointTag1ID, "target"); err != nil {
		t.Fatalf("Failed to add endpoint topology member: %v", err)
	}

	// Setup router and server
	router := setupTestRouter(handler)
	server := httptest.NewServer(router)
	defer server.Close()

	t.Run("GetConfiguration_Success", func(t *testing.T) {
		url := fmt.Sprintf("%s/agent/%s/configuration", server.URL, agentID)
		resp, err := http.Get(url)
		if err != nil {
			t.Fatalf("Request failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Errorf("Expected status 200, got %d", resp.StatusCode)
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("Failed to read response: %v", err)
		}

		var config api.AgentConfigPatch
		if err := json.Unmarshal(body, &config); err != nil {
			t.Fatalf("Failed to decode response: %v", err)
		}
		assertTopLevelKeys(t, body)

		// Verify configuration
		if config.Id.String() != agentID {
			t.Errorf("Expected agent ID %s, got %s", agentID, config.Id.String())
		}

		if config.WorkspaceId.String() != workspaceID {
			t.Errorf("Expected workspace ID %s, got %s", workspaceID, config.WorkspaceId.String())
		}

		if config.Name != "Test Agent" {
			t.Errorf("Expected agent name 'Test Agent', got %s", config.Name)
		}

		if want := queryDesiredVersion(t, db, agentID); config.ConfigVersionDesired != want {
			t.Errorf("Expected config_version_desired %d, got %d", want, config.ConfigVersionDesired)
		}

		// Verify tags
		if len(config.Tags) != 1 {
			t.Errorf("Expected 1 tag, got %d", len(config.Tags))
		} else if config.Tags[0] != "production" {
			t.Errorf("Expected tag 'production', got %s", config.Tags[0])
		}

		// Verify endpoints: count, IDs, and the required id field is populated
		if len(config.Endpoints) != 2 {
			t.Errorf("Expected 2 endpoints, got %d", len(config.Endpoints))
		} else {
			// Build a set of expected endpoint IDs for order-independent comparison
			expectedIDs := map[string]bool{
				endpoint1ID: true,
				endpoint2ID: true,
			}
			for _, ep := range config.Endpoints {
				epID := ep.Id.String()
				if epID == (uuid.UUID{}).String() {
					t.Errorf("Endpoint has zero UUID id — required field is empty")
				}
				if !expectedIDs[epID] {
					t.Errorf("Unexpected endpoint ID %q in response", epID)
				}
				delete(expectedIDs, epID)
			}
			for missing := range expectedIDs {
				t.Errorf("Endpoint ID %q not found in response", missing)
			}
		}

		// base_config is returned exactly as stored.
		assertJSONEqual(t, baseConfig, config.BaseConfig)
	})

	t.Run("GetConfiguration_NotFound", func(t *testing.T) {
		nonExistentID := uuid.NewString()
		url := fmt.Sprintf("%s/agent/%s/configuration", server.URL, nonExistentID)
		resp, err := http.Get(url)
		if err != nil {
			t.Fatalf("Request failed: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("Expected status 404, got %d", resp.StatusCode)
		}

		var errorResp api.Error
		if err := json.NewDecoder(resp.Body).Decode(&errorResp); err != nil {
			t.Fatalf("Failed to decode response: %v", err)
		}

		if errorResp.Error != "not_found" {
			t.Errorf("Expected error 'not_found', got %s", errorResp.Error)
		}
	})

	t.Run("GetConfiguration_Metrics", func(t *testing.T) {
		metrics := handler.GetMetrics()

		if !strings.Contains(metrics, "get_configuration_total") {
			t.Errorf("Expected get_configuration_total metric, got %s", metrics)
		}

		if !strings.Contains(metrics, "get_configuration_success") {
			t.Errorf("Expected get_configuration_success metric, got %s", metrics)
		}

		if !strings.Contains(metrics, "get_configuration_failure") {
			t.Errorf("Expected get_configuration_failure metric, got %s", metrics)
		}

		if !strings.Contains(metrics, "topology_resolutions_total") {
			t.Errorf("Expected topology_resolutions_total metric, got %s", metrics)
		}

		if !strings.Contains(metrics, "topology_endpoints_resolved_total") {
			t.Errorf("Expected topology_endpoints_resolved_total metric, got %s", metrics)
		}
	})
}
