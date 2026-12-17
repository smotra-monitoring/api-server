---
applyTo: "deployments/grafana/**"
---

# Grafana Dashboard Guidelines

`deployments/grafana/dashboard.json` is a Grafana v2 dashboard resource (`apiVersion: dashboard.grafana.app/v2`, uid `smotra-overview-v1`). Panels live in `spec.elements` (`panel-N`) and are placed by `spec.layout`. Prefer editing in the Grafana UI and re-exporting; when editing JSON by hand keep panel `id`s and `elements` keys unique and referenced from the layout.

## Conventions

- Datasource: always the `${datasource}` variable (Prometheus), never a hard-coded name or uid.
- Counters: `rate(<metric>[$__rate_interval])`; period totals: `increase(<metric>[$__range])`.
- Ratios: guard divisions with `clamp_min(<denominator>, 1e-9)`.
- Set the unit explicitly (`s`, `ms`, `bytes`, `reqps`, `ops`, `percent` for 0-100, `percentunit` for 0-1).
- Use left and right Y-axes when mixing units; do not stack series unless they sum to a meaningful whole.
- Every panel needs a title and a description (hover documentation).
- Set `legendFormat` (e.g. `{{status}}`, `{{version}}`) instead of leaving raw series names.
- Health gauges use thresholds: `0` red, `1` green.
- Series colors are fixed per series via `byName` overrides (`fieldConfig.overrides`, property `color` = `{"mode": "fixed", "fixedColor": ...}`), matching the `legendFormat` result. Never leave a series on the `palette-classic` auto colors (they may land on green or red).
  - Success / healthy / allowed: `green` (`dark-green` for a second success series in the same panel).
  - Failures / errors / denials / abuse: `red`; use `orange` / `dark-orange` / `dark-red` when several failure series share a panel. Do not use red or orange for non-failure series.
  - Warnings (e.g. outdated config, empty topology): `yellow`.
  - Neutral totals, attempts, gauges, resources: `blue`, `purple`, `light-blue`, `dark-blue` (never green/red/orange).
  - The same meaning keeps the same color across panels.
- Every new metric needs a panel description that explains what it shows and how to read it; the metric itself must also have a `# HELP` line (see `metrics.instructions.md`).
- Do not commit instance-specific fields (`resourceVersion`, `creationTimestamp`, `generation`, `createdBy`/`updatedBy` annotations); keep metadata minimal on export.

## Sections and starter queries

| Section | Panels (metric) |
|---|---|
| 1. Server & Go Runtime | `smotra_info` (stat, `{{version}}`, 1 -> Active), `smotra_uptime_seconds` (s), `smotra_go_goroutines`, `smotra_go_threads`, `smotra_go_memory_alloc_bytes` / `smotra_go_memory_sys_bytes` (bytes IEC), `rate(smotra_go_gc_runs_total[$__rate_interval])` |
| 2. HTTP Traffic & Rate Limiting | `rate(smotra_http_requests_total\|_success_total\|_failure_total[...])`; error % = `sum(rate(smotra_http_requests_failure_total[...])) / clamp_min(sum(rate(smotra_http_requests_total[...])), 1e-9) * 100`; `smotra_ratelimiter_{allowed,whitelisted,fail_open,breaker_skips,errors}_total`; `smotra_ratelimiter_blocked_entries`; `smotra_ratelimiter_blocked_utilization_ratio` (percentunit); avg call duration = `rate(..._call_duration_seconds_sum) / clamp_min(rate(..._call_duration_seconds_count), 1e-9)` |
| 3. Database Health & Pool | `smotra_db_healthy` (stat 0/1), `smotra_db_response_time_ms` (ms), `smotra_db_connections_{open,in_use,idle}`, `rate(smotra_db_wait_connections_count_total[...])`, `rate(smotra_db_wait_connections_duration_ms[...])` |
| 4. Security | workspace denials (`smotra_agent_configuration_get_configuration_workspace_denied_total`, `smotra_agent_{get,delete}_workspace_denied_total`, `smotra_sessions_purge_forbidden_total`, `auth_revoke_foreign_session_total`); credential abuse (`smotra_auth_{no_auth,invalid,agent_id_mismatch}_total`, `smotra_agent_claim_{invalid_token,already_claimed}_total`); `smotra_ratelimiter_denied_total`, `smotra_ratelimiter_cache_hits_total`, `smotra_http_request_body_too_large_total`; OAuth anomalies via `increase(auth_{unknown_provider,invalid_request,idp_error}_total[$__range])` |
| 5. Authentication & Sessions | `smotra_auth_attempts_total` vs `smotra_auth_success_total`; `auth_{authorize,callback,token,refresh,userinfo,userinfo_fallback,logout,revoke}_total`; `smotra_sessions_{list_failure,purge_success,purge_all_success}_total`; `round(sum(increase(smotra_sessions_revoked_total[$__range])))` |
| 6. Agent Lifecycle & Provisioning | `smotra_agents_registered_total` (stat); `smotra_agent_registration_{success,failure}_total`; `smotra_agent_claim_{success,failure}_total`; `smotra_agent_api_key_delivery_total`; `smotra_agent_claim_status_{pending,poll_failed}_total`; `smotra_agent_{list,get,delete}_failure_total` |
| 7. Agent Config, Heartbeats & Telemetry | `smotra_agent_configuration_get_configuration_{success,failure}_total`; `smotra_agent_configuration_topology_resolutions_{,empty_}total`; `smotra_agent_heartbeat_{success,failure}_total`; `smotra_agent_vitals_stored_total`; `smotra_agent_heartbeat_config_outdated_total`; `sum by (status) (rate(smotra_checks_total[...]))`; `smotra_submit_results_{accepted,duplicates,failure}_total` |

`[...]` stands for `[$__rate_interval]`. Metric names must match those emitted by the handlers (see `metrics.instructions.md`) and documented in `docs/TESTING.md`.

## When metrics change

- Adding a metric: add or extend a panel in the matching section above and update this table.
- Renaming or removing a metric: update every panel query that references it and the table.
- Validate that JSON stays well-formed after editing (`python3 -m json.tool deployments/grafana/dashboard.json`).
