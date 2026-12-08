# Kiln — Audit-Event & Retention-Policy Registry Requirements

## Overview

**Kiln** is a stateful Rust HTTP audit-event and retention-policy registry service backed by PostgreSQL. It manages named retention policies and records structured audit events associated with those policies, persisting all state across service restarts.

## Available Runtime Infrastructure

The execution environment provides:

- **Rust** toolchain (`cargo`, `rustc`)
- **PostgreSQL** (`DATABASE_URL`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

The service binary is started with zero CLI arguments, binds to `0.0.0.0:${HTTP_PORT}`, and must remain running until signalled with `SIGINT` or `SIGTERM`, exiting cleanly with status `0`. All persisted policies and audit events must survive service restarts.

## HTTP API Contracts

All JSON timestamps use RFC 3339 UTC.

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

- `POST /v1/policies`
  - Request body:
    ```json
    {
      "name": "auth-logs",
      "retention_days": 90
    }
    ```
    - `name`: required non-empty string (unique across policies).
    - `retention_days`: required positive integer (`>= 1`).
  - Returns `201 Created` with the created policy JSON object (`id`, `name`, `retention_days`, `created_at`).
  - Returns `400 Bad Request` on malformed JSON, missing or empty `name`, or missing/non-positive `retention_days`.
  - Returns `409 Conflict` if a policy with the same `name` already exists.

- `GET /v1/policies`
  - Returns `200 OK` with a JSON array of all retention policies (empty array `[]` when none exist).

- `DELETE /v1/policies/{id}`
  - Deletes the policy and its associated audit events.
  - Returns `204 No Content` on success, or `404 Not Found` if missing (or invalid ID).

- `POST /v1/events`
  - Request body:
    ```json
    {
      "policy_id": "550e8400-e29b-41d4-a716-446655440000",
      "actor": "svc-billing",
      "action": "invoice.created",
      "payload": {
        "invoice_id": "inv_123"
      }
    }
    ```
    - `policy_id`: required ID of an existing policy.
    - `actor`: required non-empty string.
    - `action`: required non-empty string.
    - `payload`: optional JSON object (defaults to `{}` when omitted).
  - Returns `201 Created` with the recorded event JSON object (`id`, `policy_id`, `actor`, `action`, `payload`, `recorded_at`).
  - Returns `400 Bad Request` on malformed JSON, missing or empty `actor` or `action`, or invalid `policy_id`.
  - Returns `404 Not Found` if `policy_id` does not reference an existing policy.

- `GET /v1/events`
  - Optional query parameters:
    - `policy_id`: filters returned events to those belonging to the given policy ID.
    - `limit`: positive integer limiting the number of returned events (`400 Bad Request` if non-positive or non-integer).
  - Returns `200 OK` with a JSON array of matching audit events ordered newest first (`recorded_at` descending; empty array `[]` when none exist).
