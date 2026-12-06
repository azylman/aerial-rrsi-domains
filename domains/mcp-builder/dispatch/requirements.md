# Dispatch — Fleet & Maintenance Operations MCP Server

## Overview

**Dispatch** is a Go Streamable HTTP Model Context Protocol (MCP) server for fleet and maintenance operations. It tracks commercial vehicles, maintenance work orders, and safety inspections in memory with deterministic pre-seeded fleet data.

## Runtime & Transport Contract

- **Toolchain**: Go 1.26+ with `github.com/modelcontextprotocol/go-sdk` available in the module cache.
- **Port**: Reads `PORT` from the environment (default `8080`).
- **Endpoints**:
  - `POST /mcp` (and standard Streamable HTTP MCP transport handling) serving the MCP JSON-RPC 2.0 protocol.
  - `GET /healthz` returning `200 OK` once the server is initialized and ready to accept requests.
- **Lifecycle**: Starts with zero CLI arguments and runs until signalled with `SIGINT` or `SIGTERM`.

## Seeded Data

On startup, Dispatch initializes deterministic in-memory state containing:

- **120 pre-seeded vehicles** across 4 regional depots (`oakland`, `sacramento`, `fresno`, `reno`), each having:
  - `id` (e.g. `VEH-001` through `VEH-120`)
  - `depot` (one of `oakland`, `sacramento`, `fresno`, `reno`)
  - `model` (string)
  - `status` (one of `active`, `in_maintenance`, `out_of_service`)
  - `mileage` (integer)
  - `last_inspection_at` (RFC 3339 UTC timestamp)
  - `notes` (multi-sentence operational notes)
- **Seeded work orders** associated with vehicles, each having `id`, `vehicle_id`, `summary`, `severity` (`low`, `medium`, `high`, `critical`), `status` (`open`, `in_progress`, `completed`, `cancelled`), `created_at`, and `updated_at`.
- **Seeded inspection records** associated with vehicles, each having `id`, `vehicle_id`, `inspector`, `passed` (boolean), `notes`, and `inspected_at`.

## Capabilities

Dispatch exposes MCP tools for the following operations:

1. **List Vehicles**: Browse vehicles with optional filters (`depot`, `status`), pagination (`limit`, `offset` or `cursor`), and optional field selection (`fields`) for compact responses. Responses include pagination metadata (`total_count`, `has_more`, and continuation token/offset) and cap page size.
2. **Get Vehicle**: Fetch a single vehicle by `id`, including its recent work orders and inspection records.
3. **Search Vehicles**: Search vehicles by keyword across IDs, models, depots, and notes with bounded pagination.
4. **Create Work Order**: Open a new maintenance work order for an existing vehicle (`vehicle_id`, `summary`, `severity`).
5. **Update Work Order**: Update an existing work order's `status`, `severity`, or `summary` by `id`.
6. **Delete Work Order**: Permanently remove a work order by `id`.
7. **Log Inspection**: Record a new safety inspection (`vehicle_id`, `inspector`, `passed`, `notes`) for an existing vehicle and update its `last_inspection_at`.

## Validation & Concurrency

- Reject unknown depots, invalid vehicle or work order statuses, invalid severities, missing vehicle or work order IDs, empty required inputs, and out-of-range pagination limits with clear, actionable error messages explaining valid values or next steps.
- Support concurrent MCP requests safely without data races.
