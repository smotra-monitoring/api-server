-- name: CheckResultExists :one
SELECT id FROM check_results WHERE id = $1 LIMIT 1;

-- name: InsertCheckResult :exec
INSERT INTO check_results (
    id,
    agent_id,
    endpoint_id,
    check_type,
    success,
    checked_at
) VALUES ($1, $2, $3, $4, $5, $6);

-- name: InsertPingCheckResult :exec
INSERT INTO check_results_ping (
    check_id,
    resolved_ip,
    successes,
    failures,
    success_latencies_json,
    errors_json
) VALUES ($1, $2, $3, $4, $5, $6);

-- name: InsertHttpGetCheckResult :exec
INSERT INTO check_results_http_get (
    check_id,
    status_code,
    response_time_ms,
    response_size_bytes,
    errors_json
) VALUES ($1, $2, $3, $4, $5);

-- name: InsertTcpConnectCheckResult :exec
INSERT INTO check_results_tcp_connect (
    check_id,
    resolved_ip,
    connected,
    connect_time_ms,
    errors_json
) VALUES ($1, $2, $3, $4, $5);

-- name: InsertUdpConnectCheckResult :exec
INSERT INTO check_results_udp_connect (
    check_id,
    resolved_ip,
    probe_successful,
    response_time_ms,
    errors_json
) VALUES ($1, $2, $3, $4, $5);

-- name: InsertTracerouteCheckResult :exec
INSERT INTO check_results_traceroute (
    check_id,
    target_reached,
    errors_json
) VALUES ($1, $2, $3);

-- name: InsertTracerouteHop :exec
INSERT INTO check_results_traceroute_hops (
    id,
    check_id,
    hop,
    resolved_ip,
    hostname,
    success_latencies_json
) VALUES ($1, $2, $3, $4, $5, $6);

-- name: InsertPluginCheckResult :exec
INSERT INTO check_results_plugin (
    check_id,
    plugin_name,
    plugin_version,
    success,
    response_time_ms,
    errors_json,
    data_json
) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: DeleteCheckResultDetailsByAgent :exec
-- check_results is a hypertable, so per-type detail tables cannot reference it with a
-- foreign key and are not cascaded; remove them explicitly before the agent is deleted.
WITH agent_checks AS (
    SELECT id FROM check_results WHERE agent_id = $1
),
del_ping AS (
    DELETE FROM check_results_ping WHERE check_id IN (SELECT id FROM agent_checks)
),
del_http_get AS (
    DELETE FROM check_results_http_get WHERE check_id IN (SELECT id FROM agent_checks)
),
del_tcp_connect AS (
    DELETE FROM check_results_tcp_connect WHERE check_id IN (SELECT id FROM agent_checks)
),
del_udp_connect AS (
    DELETE FROM check_results_udp_connect WHERE check_id IN (SELECT id FROM agent_checks)
),
del_traceroute AS (
    DELETE FROM check_results_traceroute WHERE check_id IN (SELECT id FROM agent_checks)
),
del_traceroute_hops AS (
    DELETE FROM check_results_traceroute_hops WHERE check_id IN (SELECT id FROM agent_checks)
)
DELETE FROM check_results_plugin WHERE check_id IN (SELECT id FROM agent_checks);
