# Vesper — Building Operations Console

Build **Vesper**, a tablet building operations console web application designed for a `1280x800` display using Vite, React, and TypeScript.

## 1. Backend HTTP Contract

The application is served from the same origin as the building operations API and consumes three HTTP endpoints:

### `GET /api/floors`
Returns floor-level operational summaries as JSON (`200 OK`):

```json
{
  "updated_at": "2026-01-15T12:00:00Z",
  "floors": [
    {
      "id": "floor-1",
      "name": "Lobby & Atrium",
      "level": 1,
      "zone_count": 4,
      "occupancy_pct": 68,
      "temp_c": 21.8,
      "active_alerts": 0,
      "status": "nominal"
    }
  ]
}
```

- `status` is `"nominal"`, `"attention"`, or `"alert"`.
- `GET /api/floors` may return an empty `floors` array or respond with `500 Internal Server Error`.

### `GET /api/assets`
Returns building asset inventory records as JSON (`200 OK`):

```json
{
  "total": 3000,
  "items": [
    {
      "id": "ast-0001",
      "name": "Air Handler Unit 01",
      "floor_id": "floor-1",
      "zone": "North Wing",
      "category": "hvac",
      "status": "online",
      "last_checked": "2026-01-15T11:55:00Z"
    }
  ]
}
```

- Supports an optional `limit` query parameter (`?limit=N`, integer `>= 0`). When `limit` is provided, `items` contains at most `N` records. When omitted, all 3,000 records are returned.
- `total` always reports the full number of asset records (`3000`), regardless of `limit`.
- `category` is one of `"hvac"`, `"lighting"`, `"access"`, `"electrical"`, `"plumbing"`, or `"fire"`.
- `status` is one of `"online"`, `"maintenance"`, or `"offline"`.
- `GET /api/assets` may respond with `500 Internal Server Error`.

### `GET /api/floorplan`
Returns spatial layout zones and 400 clickable sensors for the interactive building floorplan as JSON (`200 OK`):

```json
{
  "width": 3200,
  "height": 2200,
  "zones": [
    {
      "id": "zone-01",
      "label": "North Atrium",
      "x": 80,
      "y": 80,
      "width": 720,
      "height": 640
    }
  ],
  "sensors": [
    {
      "id": "snr-001",
      "label": "Temp A1",
      "zone_id": "zone-01",
      "type": "temperature",
      "status": "nominal",
      "reading": 21.6,
      "unit": "C",
      "x": 160,
      "y": 140,
      "description": "Primary supply duct temperature probe for North Atrium."
    }
  ]
}
```

- Zone rectangles and sensor `x`/`y` coordinates lie within the `3200 x 2200` floorplan coordinate space.
- `type` is one of `"temperature"`, `"occupancy"`, `"humidity"`, `"air_quality"`, `"lighting"`, or `"power"`.
- `status` is `"nominal"`, `"attention"`, or `"alert"`.
- `GET /api/floorplan` may respond with `500 Internal Server Error`.

## 2. Navigation, Views & Interactions

The console uses a persistent header at `1280x800` containing:
- Primary page heading (`Vesper`).
- View navigation controls to switch between **Floors** (default view) and **Floorplan**, highlighting the active view.
- An **Assets** control with a badge showing the exact total count of asset records from `GET /api/assets` (e.g., `3000` or `3,000`) that opens the slide-over inventory drawer.

### Floors View (Default)
- Displays swipeable/switchable floor summary cards populated from `GET /api/floors`.
- Operators can move across floor cards using horizontal touch/pointer swipe gestures or via accessible previous/next or floor selector buttons that highlight the active floor.
- Each floor summary card displays the floor name, level, zone count, occupancy percentage, temperature (`°C`), active alert count, and a subtle pulsing status indicator.

### Slide-Over Assets Inventory Drawer
- Opened from the header **Assets** button and rendered as a slide-over drawer (`role="dialog"`).
- Can be closed via a close button or the `Escape` key.
- Displays a searchable and status-filterable inventory of all 3,000 assets from `GET /api/assets`.
- Provides a text search input matching asset ID, name, zone, or category, and a status filter control covering all three statuses plus an option for all statuses.
- Shows each asset's ID, name, floor/zone, category, status, and last-checked timestamp.
- Displays a clear empty message when no assets match the active search or status filter.

### Floorplan View
- Displays an interactive pan-and-zoom SVG floorplan populated from `GET /api/floorplan`, rendering zone overlays and all 400 clickable sensors inside the `3200 x 2200` coordinate space.
- Provides zoom controls (zoom in, zoom out, reset view), pointer drag-to-pan, and mouse wheel zoom.
- Clicking a sensor opens a detail popover showing the sensor's label, type, zone, status, current reading with unit, and description.
- The detail popover can be closed via a close button or the `Escape` key.

## 3. Observable Application States

- **Loading**: Shown while the initial `GET /api/floors` request is pending.
- **Empty**: Shown cleanly when `floors` is empty or asset drawer filters match zero records.
- **Error & Recovery**: Shown when `GET /api/floors` returns HTTP 500, including a retry button that re-fetches `/api/floors` and renders the ready view once the API succeeds.
- **Ready**: Displays the swipeable floor summary cards with live status indicators and asset count badge, the slide-over searchable asset inventory drawer, and the interactive pan/zoom SVG floorplan with clickable sensor popovers.
