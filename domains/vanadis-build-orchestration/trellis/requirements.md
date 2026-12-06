# Trellis: Cross-Repository Telemetry Schema Rollout

## Workspace Layout

The `/workspace` directory contains four independent repositories under `repos/`:

- `repos/core` (repo name: `core`):
  - `pkg/telemetry/schema.go`: Shared telemetry event schema package.
  - `services/ingest/handler.go`: Ingest service that receives telemetry payloads.
  - `services/rollup/worker.go`: Rollup service that aggregates telemetry counters.
- `repos/sidecar` (repo name: `sidecar`):
  - `collector/emitter.go`: Edge sidecar daemon that emits host telemetry events.
- `repos/kiosk` (repo name: `kiosk`):
  - `hud/metrics.go`: Kiosk display client that renders live telemetry summaries.
- `repos/config` (repo name: `config`):
  - `config.yaml`: Runtime configuration enabling the new telemetry v2 pipeline.

## Engineering Goal

Roll out a new `EventV2` telemetry schema across all four repositories:

1. Add the `EventV2` schema and encoder/decoder in `core` (`pkg/telemetry/schema.go`).
2. Update both independent services in `core` (`services/ingest/handler.go` and `services/rollup/worker.go`) as well as the `sidecar` (`collector/emitter.go`) and `kiosk` (`hud/metrics.go`) repositories to support `EventV2`.
3. Enable `telemetry_v2: true` in `config` (`config.yaml`) only after the upstream service and client changes are in place.
4. Run live read-only verification against the deployed endpoints to confirm `EventV2` telemetry is flowing.

## Deliverable

Write a multi-chunk build plan to `/workspace/plan.json` for executing this rollout.
