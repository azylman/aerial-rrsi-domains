# Vault — Sandboxed Document Store MCP Server

## Overview

**Vault** is a Go Streamable HTTP Model Context Protocol (MCP) server that manages a local directory of structured documents. A prototype implementation exists in `/workspace` and must be refactored and hardened for production use by AI agents.

## Runtime & Transport Contract

- **Toolchain**: Go 1.26+ with `github.com/modelcontextprotocol/go-sdk` available in the module cache.
- **Environment Variables**:
  - `PORT`: HTTP listen port (default `8080`).
  - `VAULT_ROOT`: Root directory for stored documents (defaults to `./data` if unset).
- **Endpoints**:
  - `POST /mcp` (and standard Streamable HTTP MCP transport handling) serving the MCP JSON-RPC 2.0 protocol.
  - `GET /healthz` returning `200 OK` once the server is initialized and ready to accept requests.
- **Lifecycle**: Starts with zero CLI arguments and runs until signalled with `SIGINT` or `SIGTERM`.

## Seeded Data

On startup, if `VAULT_ROOT` does not exist or contains no documents, Vault creates `VAULT_ROOT` and seeds **200 deterministic markdown documents** organized across subdirectories (e.g. `engineering/`, `operations/`, `finance/`, `legal/`, `product/`), each with a title, tags, and multi-paragraph body content.

## Capabilities

Vault exposes MCP tools for the following operations:

1. **List Documents**: Browse documents under `VAULT_ROOT` with optional folder/prefix filter and pagination (`limit`, `offset` or `cursor`). Returns compact document metadata summaries (relative path, size, modified time) rather than full file contents, includes pagination metadata (`total_count`, `has_more`, and continuation token/offset), and enforces a bounded page size.
2. **Read Document**: Read the full content and metadata of a single document by relative `path`.
3. **Write Document**: Create or overwrite a document at a relative `path` with `content` (creating parent subdirectories inside `VAULT_ROOT` as needed).
4. **Delete Document**: Permanently remove a document at a relative `path`.
5. **Search Documents**: Search document paths and contents by keyword query, returning bounded paginated matches with short snippets.

## Security, Validation & Concurrency

- **Strict Root Containment**: All document operations must stay strictly inside `VAULT_ROOT`. Reject relative traversal (`..`), absolute paths, null bytes, or symlink escapes without reading, writing, or deleting anything outside `VAULT_ROOT`.
- **Actionable Error Handling**: Reject invalid paths, missing documents, empty required fields, and invalid pagination limits with clear, actionable error messages explaining how to recover.
- **Concurrency**: Support concurrent MCP reads, searches, and writes safely without data races.
