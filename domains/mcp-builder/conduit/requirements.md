# Conduit — Multi-Team Issue Tracker MCP Server

## Overview

**Conduit** is a Go Streamable HTTP Model Context Protocol (MCP) server for a multi-team issue tracker. It manages projects, tickets, and ticket comments in memory with realistic pre-seeded data so engineering teams and AI agents can browse, search, triage, create, update, comment on, and delete tickets over MCP.

## Runtime & Transport Contract

- **Toolchain**: Go 1.26+ with `github.com/modelcontextprotocol/go-sdk` available in the module cache.
- **Port**: Reads `PORT` from the environment (default `8080`).
- **Endpoints**:
  - `POST /mcp` (and standard Streamable HTTP MCP transport handling) serving the MCP JSON-RPC 2.0 protocol.
  - `GET /healthz` returning `200 OK` once the server is initialized and ready to accept requests.
- **Lifecycle**: Starts with zero CLI arguments and runs until signalled with `SIGINT` or `SIGTERM`.

## Seeded Data

On startup, Conduit initializes deterministic in-memory state containing:

- **5 projects**: `core`, `infra`, `mobile`, `web`, `data`, each with an ID, key, name, and lead.
- **150 pre-seeded tickets** distributed across the 5 projects, each having:
  - `id` (e.g. `COND-001` through `COND-150`)
  - `project` (one of `core`, `infra`, `mobile`, `web`, `data`)
  - `title` (non-empty string)
  - `description` (multi-sentence technical summary)
  - `status` (one of `open`, `in_progress`, `blocked`, `closed`)
  - `priority` (one of `low`, `medium`, `high`, `critical`)
  - `assignee` (string)
  - `labels` (slice of strings)
  - `created_at` and `updated_at` (RFC 3339 UTC timestamps)
  - `comments` (at least 1 seeded comment on a subset of tickets, each with `id`, `author`, `body`, `created_at`)

## Capabilities

Conduit exposes MCP tools for the following operations:

1. **List Projects**: Return all projects with their metadata and ticket counts.
2. **List Tickets**: Browse tickets with optional filters (`project`, `status`, `priority`, `assignee`), pagination (`limit`, `offset` or `cursor`), and optional field selection (`fields`) so callers can request compact subsets of fields. Responses include pagination metadata (`total_count`, `has_more`, and continuation token/offset) and cap page size to protect callers from oversized payloads.
3. **Get Ticket**: Fetch a single ticket by `id`, including its full description and comments.
4. **Search Tickets**: Search tickets by keyword across titles, descriptions, and labels, with bounded pagination.
5. **Create Ticket**: Create a new ticket with required `project`, `title`, `priority` (and optional `description`, `assignee`, `labels`), returning the created ticket.
6. **Update Ticket**: Update an existing ticket's `title`, `description`, `status`, `priority`, `assignee`, or `labels` by `id`.
7. **Add Comment**: Append a comment (`author`, `body`) to an existing ticket by `id`.
8. **Delete Ticket**: Permanently remove a ticket by `id`.

## Validation & Concurrency

- Reject invalid project keys, unknown status or priority values, missing ticket IDs, empty required inputs, and out-of-range pagination limits with clear, actionable error messages explaining valid values or next steps.
- Support concurrent MCP requests safely without data races.
