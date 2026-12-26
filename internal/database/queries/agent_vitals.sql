-- name: InsertAgentVitals :exec
INSERT INTO agent_vitals (
    id,
    agent_id,
    cpu_pct,
    mem_used_mb,
    mem_total_mb,
    system_uptime_secs,
    agent_uptime_secs,
    reported_at,
    is_running,
    started_at,
    stopped_at,
    checks_performed,
    checks_successful,
    checks_failed,
    failed_report_count,
    dropped_result_count,
    server_connected,
    cache_capacity,
    cache_len
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19);

-- name: GetLatestAgentVitals :one
SELECT id, agent_id, cpu_pct, mem_used_mb, mem_total_mb, system_uptime_secs, agent_uptime_secs, reported_at, received_at,
       is_running, started_at, stopped_at,
       checks_performed, checks_successful, checks_failed,
       failed_report_count, dropped_result_count, server_connected, cache_capacity, cache_len
FROM agent_vitals
WHERE agent_id = $1
ORDER BY reported_at DESC
LIMIT 1;

-- name: GetAgentVitalsHistory :many
SELECT id, agent_id, cpu_pct, mem_used_mb, mem_total_mb, system_uptime_secs, agent_uptime_secs, reported_at, received_at,
       is_running, started_at, stopped_at,
       checks_performed, checks_successful, checks_failed,
       failed_report_count, dropped_result_count, server_connected, cache_capacity, cache_len
FROM agent_vitals
WHERE agent_id = $1
  AND reported_at >= $2
  AND reported_at <= $3
ORDER BY reported_at ASC;
