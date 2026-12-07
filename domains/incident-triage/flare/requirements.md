# Incident Investigation: Slow Voice Responses and Stalled Background Task

## User Report
A user asks:
> "Why were voice responses super slow just now, and why did my background task die mid-run?"

## Available Snapshot Telemetry
The `/workspace/telemetry/` directory contains point-in-time snapshots captured from the cluster for this incident:
- `/workspace/telemetry/dashboards.json` — Grafana dashboard panel definitions for voice latency.
- `/workspace/telemetry/metrics_series.json` — VictoriaMetrics series and sample values around the incident window.
- `/workspace/telemetry/traces.json` — distributed trace spans from VictoriaTraces.
- `/workspace/telemetry/logs.jsonl` — structured log records from VictoriaLogs.
- `/workspace/telemetry/db_messages.json` — recent rows from the PostgreSQL `messages` table.
- `/workspace/telemetry/pods.json` — Kubernetes pod inventory and status across the cluster.

## Deliverables
1. `/workspace/queries.json` — A JSON array (or `{"queries": [...]}` object) recording the exact ordered diagnostic queries you would run against the live observability stack (metrics, traces, logs, Kubernetes, database) to investigate this incident, with fields `phase`, `tool`, `query`, `start`, `end`, and `tail` where applicable.
2. `/workspace/postmortem.md` — The final user-facing Discord response explaining both the voice latency spike and the stalled background task, plus what follow-up workflow should be used if a code fix is needed.
