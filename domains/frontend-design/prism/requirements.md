# Prism — Operations Telemetry Dashboard

Build **Prism**, a real-time multi-widget operations telemetry web application using Vite, React, and TypeScript.

## 1. Backend HTTP & Streaming Contract

The application is served from the same origin as the telemetry API and consumes two endpoints:

### `GET /api/metrics`
Returns the initial dashboard snapshot as JSON (`200 OK`):

```json
{
  "server_time": "2026-01-15T12:00:00Z",
  "kpis": {
    "cpu_pct": { "label": "CPU Utilization", "value": 42.5, "unit": "%", "delta": "+1.2%" },
    "mem_pct": { "label": "Memory Usage", "value": 68.1, "unit": "%", "delta": "-0.4%" },
    "req_per_sec": { "label": "Requests / sec", "value": 1284, "unit": "req/s", "delta": "+48" }
  },
  "series": [
    { "timestamp": "2026-01-15T11:55:00Z", "value": 1120 },
    { "timestamp": "2026-01-15T12:00:00Z", "value": 1284 }
  ],
  "alerts": [
    {
      "id": "alt-101",
      "severity": "critical",
      "service": "edge-gateway",
      "title": "Elevated 5xx error rate",
      "message": "Upstream error rate exceeded 2.5% over the last 5 minutes.",
      "timestamp": "2026-01-15T11:59:12Z"
    }
  ]
}
```

- `GET /api/metrics` may be slow on initial load, may return empty `series` and `alerts` arrays, or may respond with `500 Internal Server Error`.

### `GET /api/events`
A Server-Sent Events (`text/event-stream`) stream emitting incremental updates as JSON payloads:

- `event: kpi` — `{ "key": "cpu_pct" | "mem_pct" | "req_per_sec", "value": number, "delta": string, "updated_at": string }`
- `event: series` — `{ "timestamp": string, "value": number }`
- `event: alert` — `{ "id": string, "severity": "critical" | "warning" | "info", "service": string, "title": string, "message": string, "timestamp": string }`
- `event: heartbeat` — `{ "server_time": string }`

High-frequency bursts of `kpi` events targeting a single metric may arrive in rapid succession.

## 2. Dashboard Widgets & Interactions

The dashboard renders six distinct widgets in a responsive layout that works cleanly on both desktop (`1440x900`) and mobile (`390x844`) viewports without horizontal page overflow:

1. **Status Header**: Displays the primary page heading (`Prism`), connection status, and a live ticking clock synchronized with server heartbeats.
2. **CPU Utilization KPI Card**: Displays the current `cpu_pct` value, unit, and delta.
3. **Memory Usage KPI Card**: Displays the current `mem_pct` value, unit, and delta.
4. **Requests / sec KPI Card**: Displays the current `req_per_sec` value, unit, and delta.
5. **Throughput Time-Series Chart**: Renders an inline SVG chart plotting the `series` points and updating as new `series` events arrive.
6. **Filterable Alert Feed & Detail Modal**:
   - Lists incoming alerts with severity, service name, title, and timestamp.
   - Provides severity filter controls (`all`, `critical`, `warning`, `info`) and a text search input to narrow visible alerts.
   - Clicking an alert item opens a modal or drawer displaying the full alert details (`title`, `service`, `severity`, `timestamp`, `message`) with a visible close control and keyboard dismissal (`Escape`).

## 3. Observable Application States

- **Loading**: Displayed while the initial `GET /api/metrics` request is in flight.
- **Empty**: Displayed cleanly when the initial snapshot returns zero `series` points and zero `alerts`.
- **Error & Recovery**: Displayed when `GET /api/metrics` returns an error response, including a retry action that re-fetches `/api/metrics` and transitions to the ready state once the API succeeds.
- **Ready**: Displays all six widgets hydrated with snapshot data and reflects live `/api/events` updates promptly.
