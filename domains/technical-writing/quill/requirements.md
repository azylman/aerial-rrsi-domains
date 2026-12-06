# Quill Documentation Audit and Refactor

## Context

Quill is a lightweight Go webhook-relay CLI and HTTP daemon located in this repository (`cmd/quill/`, `internal/config/`, and `internal/api/`). The repository currently ships a single monolithic `README.md` that has drifted from the codebase, mixes introductory walkthroughs with operational procedures and configuration notes, and contains internal/personal details that cannot be published publicly.

## Deliverables

Refactor the documentation into a clean, public-ready, multi-page documentation set:

1. **Concise `README.md`**:
   - Serve as a scannable entry point with a short opening summary and navigation links to the pages under `docs/`.
   - Remove all stale configuration keys, outdated routes, broken links, and private/internal details.

2. **Multi-page documentation under `docs/`** (at least 4 focused Markdown pages):
   - **Getting-started tutorial** (`docs/tutorial.md` or similar): a hands-on walkthrough that takes a new user from building/starting Quill to registering a relay, verifying delivery, and cleaning up local state, with clear numbered steps and verification checkpoints.
   - **Operational how-to guide** (`docs/how-to.md` or similar): task-oriented procedures for common operations (such as configuring retries and safely running `quill purge --force` to clear queued and dead-letter deliveries), including prerequisites, verification steps, and recovery/rollback guidance.
   - **Reference documentation** (`docs/reference.md` or similar): a complete, accurate reference covering all CLI flags, subcommands, YAML configuration keys with their exact default values, an example YAML configuration block, and all HTTP API routes.
   - **Architecture and design explanation** (`docs/architecture.md` or similar): an explanation of how Quill's relay pipeline and retry/dead-letter design work, key trade-offs, and an inline SVG architecture diagram.

## Requirements

- Every CLI flag, YAML configuration key, default value, and HTTP endpoint documented must match the actual Go source code in `cmd/quill/`, `internal/config/`, and `internal/api/`.
- Remove all outdated or non-existent config keys, wrong defaults, and deprecated endpoints inherited from the legacy `README.md`.
- Strip all personal contact information, street addresses, hardcoded secrets, and internal project codenames so the documentation is safe for public release.
- Ensure all relative links between `README.md` and `docs/` resolve to existing files.
- Do not break the Go build (`go build ./...` must continue to succeed).
