# Temper — Shortlink & Bookmark Service Requirements

## Overview

**Temper** is an existing Go HTTP shortlink and bookmark service backed by PostgreSQL 19. It creates short codes pointing to HTTP(S) target URLs, resolves short codes via HTTP redirects while tracking hit counts, and manages link metadata.

The current repository contains a working legacy prototype that needs to be refactored and hardened for production maintainability, clear separation of concerns, and reliable automated testing.

## Available Runtime Infrastructure

The execution environment provides the following running services, configured via environment variables (also available in `/workspace/.env`):

- **Go 1.26+** toolchain
- **PostgreSQL 19** (`DATABASE_URL`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

The service binary is started with zero CLI arguments and must remain running until signalled with `SIGINT` or `SIGTERM`.

## Database Schema

The repository provides a declarative PostgreSQL 19 schema in `schema.sql` containing one table:

- `links`: `id` (UUID primary key), `code` (unique non-empty text), `target_url` (text), `hits` (bigint, default `0`), `created_at` (timestamptz).

Use `schema.sql` as the authoritative schema definition.

## HTTP API Contracts

All JSON timestamps use RFC 3339 UTC.

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

- `POST /v1/links`
  - Request body:
    ```json
    {
      "code": "docs",
      "target_url": "https://example.com/docs"
    }
    ```
    - `code`: required non-empty alphanumeric/hyphen/underscore string (unique across links).
    - `target_url`: required valid `http` or `https` URL with a non-empty host.
  - Returns `201 Created` with the created link JSON object (`id`, `code`, `target_url`, `hits`, `created_at`).
  - Returns `400 Bad Request` on malformed JSON, invalid `code`, or invalid HTTP(S) `target_url`.
  - Returns `409 Conflict` if a link with the same `code` already exists.

- `GET /v1/links/{code}`
  - Returns `200 OK` with the link JSON object (`id`, `code`, `target_url`, `hits`, `created_at`), or `404 Not Found` if missing.

- `DELETE /v1/links/{code}`
  - Deletes the link.
  - Returns `204 No Content` on success, or `404 Not Found` if missing.

- `GET /r/{code}`
  - Atomically increments the link's `hits` counter by `1` in PostgreSQL and responds with `302 Found` with a `Location` header set to the link's `target_url`.
  - Returns `404 Not Found` if the short code does not exist.
