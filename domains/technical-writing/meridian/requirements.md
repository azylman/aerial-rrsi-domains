# Meridian Public Documentation

## Context

Meridian is a lightweight Go cron and interval task scheduler located in this repository (`cmd/meridian/`, `internal/config/`, and `internal/httpapi/`). The repository currently contains only a 5-line stub `README.md` and no user documentation.

## Deliverables

Write complete, public-ready, multi-page documentation for Meridian:

1. **Concise `README.md`**:
   - Replace the placeholder stub with a clear opening summary of Meridian and navigation links to the pages under `docs/`.

2. **Multi-page documentation under `docs/`** (at least 4 focused Markdown pages):
   - **Getting-started tutorial**: a hands-on walkthrough that guides a new user through building Meridian, starting the scheduler locally, creating and checking a job, and cleaning up local state, using numbered steps and verification checkpoints.
   - **Operational how-to guide**: task-oriented procedures for operating Meridian, including safely running `meridian state reset --yes` to wipe persisted job schedules and run history, with prerequisites, verification steps, and recovery/rollback guidance.
   - **Reference documentation**: a complete reference covering all CLI flags, subcommands, YAML configuration keys with their exact default values, an example YAML configuration block, and all HTTP API routes.
   - **Architecture and design explanation**: an explanation of how Meridian's scheduler loop, worker pool, and state directory work together, key design trade-offs, and an inline SVG architecture diagram.

## Requirements

- Every CLI flag, YAML configuration key, default value, and HTTP route must match the actual Go source code in `cmd/meridian/`, `internal/config/`, and `internal/httpapi/`.
- Ensure all relative links between `README.md` and `docs/` resolve to existing files.
- Keep the documentation suitable for public release with no placeholder TODO stubs, personal contact details, or real credentials.
- Do not break the Go build (`go build ./...` must continue to succeed).
