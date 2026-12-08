# Foundry — Webhook Endpoint Registry & Probe Service Requirements

## Overview

**Foundry** is a Rust HTTP webhook-endpoint registry and probe service with in-memory storage. It manages registered HTTP(S) webhook endpoints, performs on-demand outbound HTTP probes against registered endpoints, and records delivery history in memory.

## Available Runtime Infrastructure

The execution environment provides:

- **Rust** toolchain (`cargo`, `rustc`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

The service binary is started with zero CLI arguments, binds to `0.0.0.0:${HTTP_PORT}`, and must remain running until signalled with `SIGINT` or `SIGTERM`, exiting cleanly with status `0`.

## HTTP API Contracts

All JSON timestamps use RFC 3339 UTC.

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

- `POST /v1/endpoints`
  - Request body:
    ```json
    {
      "name": "billing-hook",
      "target_url": "https://example.com/webhooks/billing",
      "enabled": true
    }
    ```
    - `name`: required non-empty string (unique across endpoints).
    - `target_url`: required valid `http` or `https` URL with a non-empty host.
    - `enabled`: optional boolean (defaults to `true` when omitted).
  - Returns `201 Created` with the created endpoint JSON object (`id`, `name`, `target_url`, `enabled`, `created_at`).
  - Returns `400 Bad Request` on malformed JSON, missing or empty `name`, or missing/invalid `http`/`https` `target_url`.
  - Returns `409 Conflict` if an endpoint with the same `name` already exists.

- `GET /v1/endpoints`
  - Returns `200 OK` with a JSON array of all registered endpoints (empty array `[]` when none exist).

- `GET /v1/endpoints/{id}`
  - Returns `200 OK` with the endpoint JSON object, or `404 Not Found` if missing (or invalid ID).

- `DELETE /v1/endpoints/{id}`
  - Deletes the endpoint and its recorded delivery history.
  - Returns `204 No Content` on success, or `404 Not Found` if missing.

- `POST /v1/endpoints/{id}/ping`
  - Performs an immediate outbound HTTP `POST` probe to the endpoint's `target_url` with a JSON body (`{"event":"ping","endpoint_id":"<id>"}`) and a bounded request timeout.
  - Records a delivery entry in memory containing `id`, `endpoint_id`, `status_code`, `latency_ms`, `error_text`, and `delivered_at`.
  - Returns `200 OK` with the recorded delivery JSON object.
  - Returns `404 Not Found` if the endpoint does not exist.
  - Transport errors, DNS failures, connection refusals, or timeouts must still record a delivery entry with `status_code: 0` and a non-empty `error_text`, and return `200 OK`.

- `GET /v1/endpoints/{id}/deliveries`
  - Returns `200 OK` with a JSON array of recorded deliveries for the endpoint ordered newest first (`delivered_at` descending; empty array `[]` when none exist).
  - Returns `404 Not Found` if the endpoint does not exist.
