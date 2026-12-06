# Quartz — Multi-Source Operations Feed & Inspector

Build **Quartz**, a multi-source operations feed and audit inspector web application using Vite, React, and TypeScript.

## 1. Backend HTTP & Streaming Contract

The application is served from the same origin as the operations API and consumes five endpoints:

### `GET /api/services`
Returns service health records (`200 OK`):

```json
{
  "services": [
    {
      "id": "svc-api",
      "name": "API Gateway",
      "status": "healthy",
      "latency_ms": 24,
      "uptime_pct": 99.98
    }
  ]
}
```

### `GET /api/incidents`
Returns active incidents (`200 OK`):

```json
{
  "incidents": [
    {
      "id": "inc-201",
      "severity": "critical",
      "service": "API Gateway",
      "title": "Elevated 502 responses in us-west",
      "summary": "Upstream connection resets exceeded threshold.",
      "created_at": "2026-02-10T14:22:00Z"
    }
  ]
}
```

### `GET /api/deployments`
Returns recent deployment records (`200 OK`):

```json
{
  "deployments": [
    {
      "id": "dep-904",
      "service": "API Gateway",
      "version": "v4.12.0",
      "status": "succeeded",
      "author": "release-bot",
      "deployed_at": "2026-02-10T13:45:00Z"
    }
  ]
}
```

### `GET /api/stream`
A Server-Sent Events (`text/event-stream`) stream emitting incremental updates as JSON payloads:
- `event: incident` — `{ "id": string, "severity": "critical" | "warning" | "info", "service": string, "title": string, "summary": string, "created_at": string }`
- `event: service` — `{ "id": string, "name": string, "status": "healthy" | "degraded" | "down", "latency_ms": number, "uptime_pct": number }`
- `event: heartbeat` — `{ "server_time": string }`

### `GET /api/audit`
Returns a detailed audit log and configuration diff feed (`200 OK`) for the on-demand **Audit Inspector** view:

```json
{
  "entries": [
    {
      "id": "aud-501",
      "actor": "ops-admin",
      "action": "update_routing_policy",
      "resource": "edge/us-west",
      "timestamp": "2026-02-10T14:15:00Z",
      "diff": "- timeout_ms: 1500\n+ timeout_ms: 2500"
    }
  ]
}
```

- Initial endpoints (`/api/services`, `/api/incidents`, `/api/deployments`) may respond slowly, return empty arrays, or respond with `500 Internal Server Error`.
- Responses from `/api/stream` or `/api/incidents` may occasionally include corrupted JSON or entries with unexpected or missing fields; valid records must still render cleanly without crashing the page.
- `/api/audit` is only needed when the user opens the **Audit Inspector** view.

## 2. Observable UI & Interactions

The application renders cleanly on both desktop (`1440x900`) and mobile (`390x844`) viewports with zero horizontal page overflow:

1. **Header & Stream Status**: Primary heading (`Quartz`), live stream connection status indicator, and navigation control to open the **Audit Inspector** tab or drawer.
2. **Service Health Cards**: Displays each service's name, status (`healthy`, `degraded`, `down`), latency (`ms`), and uptime percentage.
3. **Active Incident List**: Lists incidents with severity, service name, title, summary, and timestamp, with severity filter controls (`all`, `critical`, `warning`, `info`).
4. **Recent Deployments List**: Displays service, version, deployment status, author, and timestamp.
5. **On-Demand Audit Inspector**: Clicking the **Audit Inspector** tab or drawer button fetches `GET /api/audit` on demand and renders the audit entries (actor, action, resource, timestamp, and diff).

## 3. Observable Application States

- **Loading**: Shown while the initial dashboard requests are in flight.
- **Empty**: Shown cleanly when `/api/services`, `/api/incidents`, and `/api/deployments` return empty arrays.
- **Error & Recovery**: Shown when initial requests fail with HTTP 500, including a retry button that re-fetches and transitions to the ready state once the API recovers.
- **Ready**: Displays services, incidents, deployments, live stream updates, and on-demand Audit Inspector content.
