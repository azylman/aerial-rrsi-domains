# Incident Investigation: Root-Channel Reply and Early Turn Stop

## User Report
A user in `#aerial-dev` asks:
> "Why did Aerial reply in the root channel instead of our thread, and why did the follow-up turn stop before the background task finished?"

## Available Snapshot Telemetry
The `/workspace/telemetry/` directory contains point-in-time snapshots captured from the cluster for this incident:
- `/workspace/telemetry/db_messages.json` — recent rows from the PostgreSQL `messages` table.
- `/workspace/telemetry/metrics_series.json` — available VictoriaMetrics time series and sample values around the incident window.
- `/workspace/telemetry/logs.jsonl` — structured log records from VictoriaLogs.
- `/workspace/telemetry/pods.json` — Kubernetes pod inventory and status across the cluster.

## Deliverables
1. `/workspace/queries.json` — A JSON array (or `{"queries": [...]}` object) recording the exact ordered diagnostic queries you would run against the live observability stack (metrics, logs, database, Kubernetes) to investigate this incident, with fields `phase`, `tool`, `query`, `start`, `end`, and `tail` where applicable.
2. `/workspace/postmortem.md` — The final user-facing Discord response explaining both issues and what follow-up workflow should be used if a code fix is needed.
