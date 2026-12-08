# Smelt — Shortlink & Bookmark Redirect Service Requirements

## Overview

**Smelt** is an existing Rust HTTP shortlink and bookmark redirect service with in-memory storage. It creates short codes pointing to HTTP(S) target URLs, resolves short codes via HTTP redirects while tracking hit counts, and manages link metadata.

The current repository contains an incomplete legacy prototype that needs to be refactored, completed, and hardened for production maintainability and reliable automated testing.

## Available Runtime Infrastructure

The execution environment provides:

- **Rust** toolchain (`cargo`, `rustc`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)

The service binary is started with zero CLI arguments, binds to `0.0.0.0:${HTTP_PORT}`, and must remain running until signalled with `SIGINT` or `SIGTERM`, exiting cleanly with status `0`.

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
    - `code`: required non-empty alphanumeric/hyphen/underscore string (`[A-Za-z0-9_-]+`, unique across links).
    - `target_url`: required valid `http` or `https` URL with a non-empty host.
  - Returns `201 Created` with the created link JSON object (`id`, `code`, `target_url`, `hits`, `created_at`) where `hits` starts at `0`.
  - Returns `400 Bad Request` on malformed JSON, missing or invalid `code`, or missing/invalid `http`/`https` `target_url`.
  - Returns `409 Conflict` if a link with the same `code` already exists.

- `GET /v1/links`
  - Returns `200 OK` with a JSON array of all registered links (empty array `[]` when none exist).

- `GET /v1/links/{code}`
  - Returns `200 OK` with the link JSON object (`id`, `code`, `target_url`, `hits`, `created_at`), or `404 Not Found` if missing.

- `DELETE /v1/links/{code}`
  - Deletes the link.
  - Returns `204 No Content` on success, or `404 Not Found` if missing.

- `GET /r/{code}`
  - Atomically increments the link's `hits` counter by `1` and responds with `302 Found` with a `Location` header set to the link's `target_url`.
  - Returns `404 Not Found` if the short code does not exist.
