# Meridian — Operations Console

Build **Meridian**, a three-tab hash-routed operations console web application using Vite, React, and TypeScript.

## 1. Backend HTTP Contract

The application is served from the same origin as the operations API and consumes three HTTP endpoints:

### `GET /api/overview`
Returns current service health status as JSON (`200 OK`):

```json
{
  "updated_at": "2026-01-15T12:00:00Z",
  "services": [
    {
      "id": "svc-1",
      "name": "Edge Gateway",
      "region": "us-west-2",
      "status": "healthy",
      "uptime_pct": 99.98,
      "requests_per_min": 42800
    }
  ]
}
```

- `status` is `"healthy"`, `"degraded"`, or `"down"`.
- `GET /api/overview` may return an empty `services` array or respond with `500 Internal Server Error`.

### `GET /api/archive`
Returns historical operational records as JSON (`200 OK`):

```json
{
  "total": 5000,
  "items": [
    {
      "id": "rec-0001",
      "timestamp": "2026-01-15T11:59:50Z",
      "category": "deployment",
      "severity": "info",
      "service": "edge-gateway",
      "summary": "Rollout completed for release v4.12.0",
      "details": "All replicas reported healthy across us-west-2."
    }
  ]
}
```

- Supports an optional `limit` query parameter (`?limit=N`, integer `>= 0`). When `limit` is provided, `items` contains at most `N` records. When omitted, all 5,000 records are returned.
- `total` always reports the full number of archive records (`5000`), regardless of `limit`.
- `category` is one of `"deployment"`, `"incident"`, `"audit"`, `"scaling"`, `"network"`, or `"config"`.
- `severity` is one of `"info"`, `"warning"`, or `"critical"`.
- `GET /api/archive` may respond with `500 Internal Server Error`.

### `GET /api/graph`
Returns the service dependency topology (~500 nodes and ~700 labeled directed edges) as JSON (`200 OK`):

```json
{
  "nodes": [
    {
      "id": "node-001",
      "label": "edge-gateway",
      "group": "ingress",
      "status": "healthy",
      "x": 160,
      "y": 160,
      "owner": "platform-edge",
      "description": "Primary public ingress gateway."
    }
  ],
  "edges": [
    {
      "id": "edge-001",
      "source": "node-001",
      "target": "node-002",
      "label": "routes-to",
      "protocol": "http"
    }
  ]
}
```

- Node `x` and `y` coordinates lie within a `4800 x 3600` canvas space.
- `GET /api/graph` may respond with `500 Internal Server Error`.

## 2. Navigation & Views

The console provides persistent header navigation with three hash-routed tabs:

- `#overview` (default route when no hash is present)
- `#archive`
- `#graph`

Switching tabs updates `window.location.hash` and clearly highlights the active tab. The header or Archive tab displays a badge showing the exact total count of archive records from `GET /api/archive` (e.g., `5000` or `5,000`).

### `#overview` — Overview
- Primary heading (`Meridian`).
- Displays live service health cards populated from `GET /api/overview`, showing each service's name, region, uptime percentage, requests per minute, and status with a subtle pulsing status indicator.
- Displays the archive total count badge in the header or tab navigation.

### `#archive` — Archive
- Displays a searchable and category-filterable table of all 5,000 records from `GET /api/archive`.
- Provides a text search input that filters records by ID, service, summary, or details, and a category filter control covering all six categories plus an option for all categories.
- Shows each record's ID, timestamp, category, severity, service, and summary.
- Clicking or selecting a row displays a detail panel or drawer showing the full record fields including `details`.
- Displays a clear empty message when no records match the active search or category filter.

### `#graph` — Dependency Graph
- Displays an interactive pan-and-zoom SVG dependency graph populated from `GET /api/graph`.
- Provides zoom controls (zoom in, zoom out, reset view), pointer drag-to-pan, and mouse wheel zoom.
- Renders directed edges with their labels when inspecting the graph topology.
- Clicking a node opens an inspection drawer showing the node's label, group, status, owner, description, and inbound/outbound connections, and highlights edges connected to the selected node.
- The inspection drawer can be closed via a close button or the `Escape` key.

## 3. Observable Application States

- **Loading**: Shown while initial requests for the active view are pending.
- **Empty**: Shown cleanly when `services` is empty or archive filters match zero records.
- **Error & Recovery**: Shown when `GET /api/overview` returns HTTP 500, including a retry button that re-fetches `/api/overview` and renders the ready view once the API succeeds.
- **Ready**: Displays the active hash-routed view (`#overview`, `#archive`, or `#graph`) with accurate live counts, filtering, selection, and graph inspection.
