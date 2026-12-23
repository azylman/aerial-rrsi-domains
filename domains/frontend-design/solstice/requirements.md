# Solstice — Touch Wallboard

Build **Solstice**, a two-screen horizontal touch-swipeable wallboard web application designed for a `1280x800` display using Vite, React, and TypeScript.

## 1. Backend HTTP Contract

The application is served from the same origin as the wallboard API and consumes four HTTP endpoints plus an optional operator stylesheet:

### `GET /api/agenda`
Returns today's agenda as JSON (`200 OK`):

```json
{
  "date": "2026-01-15",
  "events": [
    {
      "id": "evt-1",
      "title": "Morning standup",
      "start_time": "09:00",
      "end_time": "09:30",
      "location": "Studio A"
    }
  ]
}
```

- `GET /api/agenda` may return an empty `events` array or respond with `500 Internal Server Error`.

### `GET /api/photos`
Returns a list of 30 high-resolution photo records as JSON (`200 OK`):

```json
{
  "photos": [
    {
      "id": "photo-1",
      "url": "/api/photos/1",
      "caption": "Alpenglow over the ridge",
      "taken_at": "2026-01-10T16:45:00Z"
    }
  ]
}
```

- Each photo's image payload is served from `GET /api/photos/:id` on the same origin.
- `GET /api/photos` may return an empty `photos` array or respond with `500 Internal Server Error`.

### `GET /api/layout`
Returns the saved widget layout configuration as JSON (`200 OK`):

```json
{
  "widgets": [
    { "id": "clock", "label": "Clock", "visible": true, "order": 0 },
    { "id": "agenda", "label": "Agenda", "visible": true, "order": 1 },
    { "id": "photos", "label": "Photo Gallery", "visible": true, "order": 2 },
    { "id": "calendar", "label": "Calendar", "visible": true, "order": 3 }
  ]
}
```

### `PUT /api/layout`
Accepts a JSON body with the updated `{ "widgets": [...] }` array and returns the persisted configuration (`200 OK`).

### `GET /style.css`
Returns an optional operator override stylesheet (`text/css`). The page loads `/style.css` after the application's default styles so operators can customize theme tokens and visual styling without rebuilding the app.

## 2. Screens & Interactions

The wallboard displays two full-width (`1280x800`) screens arranged horizontally:

- Operators can move between **Screen 0 (Home)** and **Screen 1 (Media & Settings)** using horizontal touch/pointer swipe gestures or via accessible screen indicator/navigation controls that highlight the active screen.

### Screen 0 — Home
1. **Header**: Primary page heading (`Solstice`) and screen navigation/indicator controls.
2. **Clock Display**: Shows the current local time in `HH:MM` format (hours and minutes) and the current date.
3. **Today's Agenda**: Lists today's events fetched from `GET /api/agenda`, showing each event's time range, title, and location.

### Screen 1 — Media & Settings
1. **Photo Gallery**:
   - Displays the 30 photos from `GET /api/photos` along with their captions.
   - Selecting a photo opens a lightbox viewer showing the larger image and caption, with previous/next cycling controls and a close button (`Escape` closes the lightbox).
2. **Interactive Month Calendar**:
   - Displays a month grid with weekday headers, day cells, a highlighted current day, and previous/next month navigation buttons.
   - Selecting a day highlights it as the selected date.
3. **Widget Layout Editor Modal**:
   - Opened from a visible button labeled for editing or customizing the layout.
   - Displays a modal dialog (`role="dialog"`) populated from `GET /api/layout`.
   - Allows toggling each widget's visibility and reordering widgets.
   - Provides a Save control that sends `PUT /api/layout` with the updated array and closes the modal, plus Cancel and `Escape` dismissal.

## 3. Observable Application States

- **Loading**: Shown while the initial `GET /api/agenda` request is pending.
- **Empty**: Shown cleanly when `events` or `photos` arrays are empty.
- **Error & Recovery**: Shown when `GET /api/agenda` returns HTTP 500, including a retry button that re-fetches `/api/agenda` and displays the ready view once the API succeeds.
- **Ready**: Displays Screen 0 clock and agenda, Screen 1 photo gallery, lightbox, interactive month calendar, and widget layout editor modal, with `/style.css` overrides applied.
