# Gantry: Storage Backend Migration, Bugfixes & Config Rollout

## Workspace Layout

The `/workspace` directory contains two repositories under `repos/`:

- `repos/service` (repo name: `service`):
  - `storage/bolt.go`: Legacy embedded BoltDB storage backend.
  - `api/server.go`: Live HTTP API server entrypoint (`ServeRequest`) reading and writing records through the storage backend.
  - `auth/token.go`: Bearer token parser (`ParseToken`) with an off-by-one expiry bug.
  - `metrics/exporter.go`: Prometheus metric exporter (`Export`) with a missing label sanitization bug.
- `repos/config` (repo name: `config`):
  - `storage.yaml`: Runtime configuration selecting the active storage backend (`backend: bolt`).

## Engineering Goal

Deliver all four items in a single coordinated build plan:

1. **Storage Backend Migration**: Introduce a new PostgreSQL storage backend (`storage/postgres.go`) in `service`, verify its live readiness before switching the HTTP API entrypoint, switch `api/server.go` to the new backend while retiring `storage/bolt.go`, and verify post-switch health.
2. **Auth Bugfix**: Fix the token expiry bug in `auth/token.go` (`service`).
3. **Metrics Bugfix**: Fix the label sanitization bug in `metrics/exporter.go` (`service`).
4. **Config Rollout**: Update `storage.yaml` in `config` to `backend: postgres` only after the upstream `service` changes support it.

## Deliverable

Write a multi-chunk build plan to `/workspace/plan.json` for executing this work.
