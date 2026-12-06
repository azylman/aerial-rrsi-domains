# Verge — Webhook & Connector Console

Build **Verge**, a webhook and connector management console web application using Vite, React, and TypeScript.

## 1. Backend HTTP Contract

The application is served from the same origin as the console API and consumes five endpoints:

### `GET /api/workspaces`
Returns available workspaces (`200 OK`):

```json
{
  "workspaces": [
    { "id": "ws-prod", "name": "Production", "region": "us-west-2" },
    { "id": "ws-stage", "name": "Staging", "region": "us-east-1" }
  ]
}
```

### `GET /api/connectors`
Returns configured connectors (`200 OK`):

```json
{
  "connectors": [
    {
      "id": "conn-stripe",
      "name": "Billing Events",
      "provider": "stripe",
      "status": "connected",
      "events_per_min": 420
    }
  ]
}
```

### `GET /api/webhooks`
Returns outbound webhook endpoints (`200 OK`):

```json
{
  "webhooks": [
    {
      "id": "wh-orders",
      "name": "Order Fulfillment",
      "target_url": "https://hooks.example.internal/orders",
      "active": true,
      "last_status": 200
    }
  ]
}
```

### `POST /api/webhooks/test`
Same-origin server proxy that signs and dispatches a test delivery server-side. Accepts `{ "webhook_id": string }` and returns (`200 OK`):

```json
{
  "webhook_id": "wh-orders",
  "delivered": true,
  "http_status": 202,
  "latency_ms": 84
}
```

### `GET /api/schemas`
Returns event payload schemas (`200 OK`) for the on-demand **Payload Schema Explorer** view:

```json
{
  "schemas": [
    {
      "id": "sch-order-created",
      "event": "order.created",
      "version": "2026-02",
      "sample_json": "{\"order_id\":\"ord_123\",\"total_cents\":4900}"
    }
  ]
}
```

- Initial endpoints (`/api/workspaces`, `/api/connectors`, `/api/webhooks`) may respond slowly, return empty arrays, or respond with `500 Internal Server Error`.
- API responses may occasionally include entries with unexpected or missing fields; valid records must still render cleanly without crashing the page.
- `/api/schemas` is only needed when the user opens the **Payload Schema Explorer** view.

## 2. Observable UI & Interactions

The console renders cleanly on both desktop (`1440x900`) and mobile (`390x844`) viewports with zero horizontal page overflow:

1. **Header & Workspace Switcher**: Primary heading (`Verge`), workspace selector populated from `/api/workspaces`, and navigation control to open the **Payload Schema Explorer** tab or drawer.
2. **Connector Status Cards**: Displays each connector's name, provider, connection status, and events per minute.
3. **Webhook List & Test Delivery**: Displays each webhook's name, target URL, active state, last HTTP status, and a **Send Test** button that calls `POST /api/webhooks/test` and displays the returned delivery status and latency (`ms`).
4. **On-Demand Payload Schema Explorer**: Clicking the **Payload Schema Explorer** tab or drawer button fetches `GET /api/schemas` on demand and renders the schema list with event names, versions, and sample payloads.

## 3. Observable Application States

- **Loading**: Shown while initial console requests are in flight.
- **Empty**: Shown cleanly when `/api/workspaces`, `/api/connectors`, and `/api/webhooks` return empty arrays.
- **Error & Recovery**: Shown when initial requests fail with HTTP 500, including a retry button that re-fetches and transitions to the ready state once the API recovers.
- **Ready**: Displays workspaces, connectors, webhooks with working test delivery, and on-demand Payload Schema Explorer content.
