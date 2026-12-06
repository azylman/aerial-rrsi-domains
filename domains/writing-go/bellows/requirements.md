# Bellows — Alert-Rule Evaluator Service Requirements

## Overview

**Bellows** is a Go HTTP alert-rule evaluation service backed by PostgreSQL 19. It manages numeric threshold alert rules, evaluates incoming metric events against enabled rules, and persists triggered alert records.

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables (also available in `/workspace/.env`):

- **Go 1.26+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

The service binary is started with zero CLI arguments and must remain running until signalled with `SIGINT` or `SIGTERM`.

## Database Schema

The repository provides a declarative PostgreSQL 19 schema in `schema.sql` containing two tables:

- `alert_rules`: `id` (UUID primary key), `name` (unique non-empty text), `metric` (non-empty text), `operator` (text: `gt`, `gte`, `lt`, `lte`), `threshold` (double precision), `enabled` (boolean, default `true`), `created_at` (timestamptz).
- `alert_events`: `id` (UUID primary key), `rule_id` (UUID foreign key referencing `alert_rules(id) ON DELETE CASCADE`), `metric` (text), `observed_value` (double precision), `threshold` (double precision), `triggered_at` (timestamptz).

Use `schema.sql` as the authoritative schema definition.

## HTTP API Contracts

All JSON timestamps use RFC 3339 UTC.

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

- `POST /v1/rules`
  - Request body:
    ```json
    {
      "name": "high-cpu",
      "metric": "cpu_percent",
      "operator": "gt",
      "threshold": 85.0,
      "enabled": true
    }
    ```
    - `name`: required non-empty string (unique across rules).
    - `metric`: required non-empty string.
    - `operator`: required string, one of `gt`, `gte`, `lt`, `lte`.
    - `threshold`: required finite floating-point number.
    - `enabled`: optional boolean (defaults to `true` when omitted).
  - Returns `201 Created` with the created rule JSON object (`id`, `name`, `metric`, `operator`, `threshold`, `enabled`, `created_at`).
  - Returns `400 Bad Request` on malformed JSON, missing required fields, or invalid `operator`.
  - Returns `409 Conflict` if a rule with the same `name` already exists.

- `GET /v1/rules`
  - Returns `200 OK` with a JSON array of all rules (empty array `[]` when none exist).

- `DELETE /v1/rules/{id}`
  - Deletes the rule (and its associated `alert_events` via cascade).
  - Returns `204 No Content` on success, or `404 Not Found` if missing (or invalid ID).

- `POST /v1/events`
  - Request body:
    ```json
    {
      "metric": "cpu_percent",
      "value": 92.5
    }
    ```
    - `metric`: required non-empty string.
    - `value`: required finite floating-point number.
  - Evaluates all `enabled` rules matching `metric`:
    - `gt`: triggers when `value > threshold`
    - `gte`: triggers when `value >= threshold`
    - `lt`: triggers when `value < threshold`
    - `lte`: triggers when `value <= threshold`
  - Persists an `alert_events` row for each triggered rule.
  - Returns `200 OK` with JSON object:
    ```json
    {
      "evaluated": 1,
      "triggered": [
        {
          "id": "...",
          "rule_id": "...",
          "metric": "cpu_percent",
          "observed_value": 92.5,
          "threshold": 85.0,
          "triggered_at": "..."
        }
      ]
    }
    ```
    (`triggered` is an empty array `[]` when no rules trigger).
  - Returns `400 Bad Request` on malformed JSON or missing `metric`.

- `GET /v1/alerts`
  - Returns `200 OK` with a JSON array of all recorded `alert_events` ordered newest first (`triggered_at DESC`, empty array `[]` when none exist).
