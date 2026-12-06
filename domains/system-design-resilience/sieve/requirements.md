# Sieve — Job Ingestion & Processing Service

## Overview

Build **Sieve**, a job ingestion and processing service that accepts jobs via HTTP and invokes an external Processor API across one or more worker replicas.

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables:

- **Go 1.24+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **NATS 2 with JetStream enabled** (`NATS_URL`)
- **Restate 1.8 runtime** (`RESTATE_INGRESS_URL`, `RESTATE_ADMIN_URL`, `RESTATE_ADVERTISE_URL`, `RESTATE_PORT`)
- **HTTP port** (`HTTP_PORT`, default `8080`)
- **External Processor API** (`PROCESSOR_URL`)

Choose whichever combination of these backing services best fits the problem. Build two Go binaries from a single Go module at the repository root: `cmd/api` (serving the HTTP API and `GET /healthz`) and `cmd/worker` (processing submitted jobs; multiple replicas of `cmd/worker` may run concurrently). Both binaries are invoked with zero CLI arguments and receive `DATABASE_URL`, `NATS_URL`, and the Restate environment variables; `cmd/api` also receives `HTTP_PORT`, and `cmd/worker` also receives `PROCESSOR_URL`.

## Ingestion HTTP API (`cmd/api`)

All JSON responses use `Content-Type: application/json`.

- `GET /healthz`
  - Returns `200 OK` once the API server is ready to serve requests.

- `POST /v1/jobs`
  - Request body:
    ```json
    {
      "job_id": "job-1",
      "payload": {"kind": "resize", "width": 1024}
    }
    ```
  - Validation: returns `400 Bad Request` on invalid JSON or empty `job_id`.
  - Behavior: accepts and deduplicates repeated or concurrent submissions with the same `job_id`, returning `202 Accepted` promptly regardless of processor latency or availability (and `503 Service Unavailable` if unable to enqueue).

## External Processor API (`PROCESSOR_URL`)

- `POST /process`
  - Request header: `Idempotency-Key: <job_id>`
  - Request JSON:
    ```json
    {
      "job_id": "job-1",
      "payload": {"kind": "resize", "width": 1024}
    }
    ```
  - Responses:
    - `2xx`: job succeeded.
    - Terminal `4xx` (for example, `400 Bad Request` or `422 Unprocessable Entity`): non-retryable; fail fast without retrying.
    - Transient `5xx` (for example, `503 Service Unavailable`) or `429 Too Many Requests` (with a `Retry-After` header in seconds): retryable; honors `Retry-After` when present and retries with the same `Idempotency-Key`.
  - The Processor API enforces a concurrency limit of at most 32 concurrent in-flight requests per worker replica.

## Reliability & Shutdown

- If a worker replica terminates unexpectedly while processing a job, another surviving replica must still recover and complete the job within 60 seconds.
- On `SIGTERM`, `cmd/worker` must allow any in-flight processor HTTP call to complete cleanly and exit with status `0` within 5 seconds.
