# Ingot — Signed-Webhook Ingestion & Outbound Relay Requirements

## Overview

**Ingot** is a Rust HTTP service that ingests HMAC-SHA256 signed webhooks, forwards verified JSON payloads to a configured upstream endpoint, and tracks delivery receipts in memory.

## Available Runtime Infrastructure

The execution environment provides:

- **Rust** toolchain (`cargo`, `rustc`)
- **Service HTTP port** (`HTTP_PORT`, default `8080`)
- **Webhook signing secret** (`SIGNING_SECRET`, required non-empty string)
- **Upstream relay target** (`UPSTREAM_URL`, required `http://` or `https://` URL)

The service binary is started with zero CLI arguments, binds to `0.0.0.0:${HTTP_PORT}`, and must remain running until signalled with `SIGINT` or `SIGTERM`, exiting cleanly with status `0`.

## HTTP API Contracts

All JSON timestamps use RFC 3339 UTC.

- `GET /healthz`
  - Returns `200 OK` once the service is initialized and ready to serve requests.

- `POST /v1/ingest`
  - Requires header `X-Signature-256` with value `sha256=<hex>`, where `<hex>` is the hex-encoded HMAC-SHA256 digest of the exact raw request body computed with `SIGNING_SECRET`.
  - If `X-Signature-256` is missing, malformed, or does not match the raw request body, returns `401 Unauthorized` without forwarding to `UPSTREAM_URL` or recording a receipt.
  - If the signature is valid but the request body is not valid JSON, returns `400 Bad Request` without forwarding to `UPSTREAM_URL`.
  - Forwards valid JSON payloads to `UPSTREAM_URL` via HTTP `POST` with `Content-Type: application/json` using a bounded request timeout.
  - Records a receipt object with fields:
    - `id`: unique receipt identifier string
    - `received_at`: RFC 3339 UTC timestamp string
    - `delivered`: boolean (`true` if upstream returned `2xx`, `false` otherwise)
    - `upstream_status`: integer HTTP status code from upstream (`0` on transport error or timeout)
    - `error`: string describing any delivery failure (empty string `""` on success)
  - Returns `202 Accepted` with the receipt JSON object when upstream responds with a `2xx` status code.
  - Returns `502 Bad Gateway` with the receipt JSON object when upstream responds with a non-`2xx` status code, is unreachable, or times out.

- `GET /v1/receipts`
  - Returns `200 OK` with a JSON array of all recorded receipts ordered newest first (`received_at` descending; empty array `[]` when none exist).

- `GET /v1/receipts/{id}`
  - Returns `200 OK` with the matching receipt JSON object, or `404 Not Found` if no receipt exists with that ID.
