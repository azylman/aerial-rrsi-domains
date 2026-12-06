# Atlas — Dual-Theme Analytics Workbench

Build **Atlas**, a multi-panel analytics workbench web application using Vite, React, and TypeScript.

## 1. Backend HTTP Contract

The application is served from the same origin as the analytics API and consumes one endpoint:

### `GET /api/analytics`
Returns the analytics snapshot as JSON (`200 OK`):

```json
{
  "updated_at": "2026-01-15T12:00:00Z",
  "kpis": [
    { "id": "arr", "label": "Annual Recurring Revenue", "value": 4820000, "unit": "$", "delta": "+14.2%", "trend": "up" },
    { "id": "nrr", "label": "Net Revenue Retention", "value": 118.4, "unit": "%", "delta": "+2.1%", "trend": "up" },
    { "id": "cac_payback", "label": "CAC Payback", "value": 11.2, "unit": "mo", "delta": "-0.8 mo", "trend": "down" },
    { "id": "active_orgs", "label": "Active Organizations", "value": 1420, "unit": "", "delta": "+64", "trend": "up" }
  ],
  "revenue_series": [
    { "date": "2025-08", "revenue": 345000, "target": 340000 },
    { "date": "2025-09", "revenue": 368000, "target": 360000 },
    { "date": "2025-10", "revenue": 392000, "target": 385000 },
    { "date": "2025-11", "revenue": 410000, "target": 405000 },
    { "date": "2025-12", "revenue": 445000, "target": 430000 },
    { "date": "2026-01", "revenue": 472000, "target": 455000 }
  ],
  "category_breakdown": [
    { "category": "Enterprise", "value": 2150000, "share_pct": 44.6 },
    { "category": "Mid-Market", "value": 1540000, "share_pct": 32.0 },
    { "category": "Self-Serve", "value": 810000, "share_pct": 16.8 },
    { "category": "Services", "value": 320000, "share_pct": 6.6 }
  ],
  "channel_composition": [
    { "period": "Q1", "direct": 48, "organic": 34, "partner": 18 },
    { "period": "Q2", "direct": 45, "organic": 36, "partner": 19 },
    { "period": "Q3", "direct": 42, "organic": 38, "partner": 20 },
    { "period": "Q4", "direct": 40, "organic": 39, "partner": 21 }
  ]
}
```

- `GET /api/analytics` may be slow on initial load, may return empty arrays for `kpis`, `revenue_series`, `category_breakdown`, and `channel_composition`, or may respond with `500 Internal Server Error`.

## 2. Visualizations & Workbench Features

The workbench displays a primary page heading (`Atlas`) and four question-driven analytical panels in a responsive layout that works cleanly on both desktop (`1440x900`) and mobile (`390x844`) viewports without horizontal page overflow:

1. **KPI Stat Cards**: Displays each KPI's label, formatted value, unit, and delta.
2. **Revenue Trend (Time-Series Line / Area Chart)**: Renders an inline SVG chart comparing actual `revenue` against `target` over `date`.
3. **Revenue by Segment (Category Bar Chart)**: Renders an inline SVG bar chart showing each `category` value and share percentage.
4. **Acquisition Mix (Stacked Composition Chart)**: Renders an inline SVG stacked chart showing `direct`, `organic`, and `partner` composition across each `period` with a clear legend.

### Interactive Tooltips
- Hovering with a pointer or moving keyboard focus onto data points or bars in the charts displays a tooltip showing the exact underlying label and numeric values.

### Dual-Theme Toggle & Persistence
- Provide an accessible theme toggle control that switches the entire workbench between **Dark** and **Light** modes.
- Persist the active theme in a browser cookie named `theme` with value `dark` or `light` so reloading the page restores the selected theme.
- Both Dark and Light modes must maintain clear visual hierarchy and legible contrast across text and chart elements.

## 3. Observable Application States

- **Loading**: Displayed while the initial `GET /api/analytics` request is in flight.
- **Empty**: Displayed cleanly when the API returns empty data arrays.
- **Error & Recovery**: Displayed when `GET /api/analytics` returns an error response, including a retry action that re-fetches `/api/analytics` and transitions to the ready state once the API succeeds.
- **Ready**: Displays all four analytical panels hydrated with live data from `/api/analytics`.
