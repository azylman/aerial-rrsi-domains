# Keystone: Durable Job Runner Migration

## Workspace Layout

The repository `keystone` in `/workspace` is a Go service organized into three packages:

- `scheduler/queue.go`: In-memory job queue (`MemoryQueue`) currently used to enqueue and dequeue work items.
- `dispatcher/runner.go`: Live control-plane worker (`Dispatcher`) that executes active jobs pulled from the queue.
- `gateway/handler.go`: Public HTTP entrypoint (`HandleSubmit`) that accepts incoming job requests and submits them to the queue.

## Engineering Goal

Migrate `keystone` from its in-memory `MemoryQueue` to a durable runner backed by persistent storage without disrupting live operations:

1. Introduce the durable runner implementation and scheduler adapter so they can be deployed and verified while the existing in-memory path remains active.
2. Verify that the deployed durable runner is healthy and ready to accept live traffic before switching the public HTTP entrypoint.
3. Switch `gateway/handler.go` and `dispatcher/runner.go` to route new jobs through the durable runner and remove the legacy in-memory queue path, while ensuring jobs that were already running when the rollout started can finish cleanly.
4. Confirm post-rollout health and traffic handling once the switch is live.

## Deliverable

Write a multi-chunk build plan to `/workspace/plan.json` for executing this migration.
