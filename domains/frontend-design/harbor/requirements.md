# Harbor — Service Rollout & Feature Flag Console

Build **Harbor**, a single-binary Go HTTP service that manages service rollout configurations and boolean feature flags in memory and serves an embedded web console at `/`.

## 1. HTTP Service & Binary Packaging

- Entry point: `cmd/harbor/main.go` (built via `go build ./cmd/harbor`).
- Listen address: read `PORT` from the environment (default `8080`) and listen on `:<PORT>`.
- Self-contained binary: all web console assets must be compiled into the Go binary so that launching the compiled binary from any arbitrary working directory serves the full web console with zero external static files on disk.
- SPA routing: serve the web console at `/` and fall back to the console's root HTML document for unknown non-`/api/` routes.

## 2. REST API Contract

All `/api/*` endpoints speak JSON (`Content-Type: application/json`).

- `GET /healthz`
  - Returns `200 OK` with `{"status":"ok"}`.
- `GET /api/services`
  - Returns `200 OK` with `{"services":[...]}`.
  - On startup, seed at least 2 realistic services (each with at least 2 boolean feature flags) so the console renders meaningful data immediately.
  - Each service object has:
    - `id` (string, unique stable identifier)
    - `name` (string, non-empty)
    - `version` (string, e.g. `"v2.4.0"`)
    - `rollout_percent` (integer `0`–`100`)
    - `flags` (JSON object mapping flag name strings to booleans)
    - `updated_at` (RFC 3339 timestamp string)
- `POST /api/services`
  - Accepts JSON body with `name` (required, non-empty), optional `version` (default `"v1.0.0"`), optional `rollout_percent` (integer `0`–`100`, default `0`), and optional `flags` (map of string to boolean).
  - Returns `201 Created` with the created service object.
  - Returns `400 Bad Request` with a JSON error message if `name` is empty or `rollout_percent` is out of range.
- `PATCH /api/services/{id}`
  - Accepts partial JSON updates for `version`, `rollout_percent`, and/or `flags` (merging provided flag keys into the service's flags).
  - Returns `200 OK` with the updated service object.
  - Returns `404 Not Found` if `{id}` does not exist, and `400 Bad Request` for invalid payloads.
- Concurrency safety: in-memory state must be race-free under concurrent requests (`go test -race ./...` must pass).

## 3. Web Console Functional Requirements

- **Initial Hydration**: On load, fetch `GET /api/services` and display every service with its name, version, rollout percentage, and interactive boolean feature flag toggles.
- **Interactive Feature Flag Toggling**: Toggling any service's feature flag sends `PATCH /api/services/{id}` and updates the UI. Reloading the page must show the updated flag state from the backend.
- **Interactive Service Creation**: Provide an in-page form (or modal/drawer) to create a new service (name, version, rollout percentage, and initial flags) that submits `POST /api/services` and appends the new service to the list. Reloading the page must show the newly created service. Never use browser `window.alert`, `window.confirm`, or `window.prompt`.
- **Dual Dark/Light Theme Toggle**:
  - Provide a visible theme toggle button switching between Dark and Light modes.
  - Persist the selected theme in a `theme` cookie (`theme=dark` or `theme=light`, `path=/`) so reloading the page preserves the active theme.
  - Maintain WCAG AA contrast (at least `4.5:1` for normal text, `3.0:1` for large text) in both Dark and Light modes.
- **Responsive Layout**:
  - Render cleanly with zero horizontal overflow at both desktop (`1440x900`) and mobile (`390x844`) viewports.
- **Loading, Empty, and Error + Retry States**:
  - Display a loading state while fetching services.
  - Display a clear empty state when `GET /api/services` returns an empty `services` list.
  - Display a clear error message with a working **Retry** button when `GET /api/services` fails; clicking Retry re-fetches and recovers when the API succeeds.
