# Loom — Kiosk & Mobile Media Control Panel

Refactor and extend **Loom**, an existing media and kiosk control panel in `/workspace`, using Vite, React, and TypeScript.

## 1. Existing Capabilities to Preserve

The starter workspace contains a working legacy media control panel. Refactor the application into clean, modular components while preserving all existing user-facing capabilities:

1. **Primary Heading & Status Bar**: Displays the application title (`Loom`), active stream name, live playback status (`Playing` / `Paused`), and elapsed/total playback time (`MM:SS / MM:SS`) advancing once per second while playing.
2. **Stream / Channel Selector**: Allows switching between the available media streams (`Front Stage`, `Patio Feed`, `Studio Cam`, and `Ambient Loop`).
3. **Playback & Audio Controls**:
   - Play / Pause toggle button.
   - Mute / Unmute toggle button.
   - Preset / Scene selector (`Daylight`, `Cinema`, `Night Watch`, `Focus`) that updates the active scene state.
4. **Up-Next Queue**: Displays the media queue items and allows selecting an item to load into the active stream.

## 2. New Features to Add

### A. Live Pointer-Drag Volume & Timeline Scrub Sliders
- Provide an interactive **Volume** slider (`0` to `100%`) and an interactive **Timeline Scrub** slider (`0` to the active stream's duration).
- Both sliders must support smooth pointer dragging across the track as well as keyboard adjustment (`ArrowLeft` / `ArrowRight` or `ArrowUp` / `ArrowDown`), updating the displayed volume percentage or playback timestamp in real time.

### B. Picture-in-Picture (PiP) Primary / Secondary Stream Swap
- Display a **Primary** stream viewport and a **Secondary (PiP)** stream viewport simultaneously on the media stage.
- Provide a **Swap** control (`Swap Streams` / `Swap PiP`) that exchanges which stream occupies the primary stage and which occupies the secondary PiP viewport.
- Swapping must preserve continuous playback state without destroying or recreating the underlying stream elements.

### C. Auto-Fading HUD Toolbar
- Overlay a HUD control toolbar over the media stage containing quick playback, volume, and swap controls.
- After a brief idle period (approximately 2 to 3 seconds with no pointer or keyboard interaction), the HUD toolbar must automatically fade out so the media stage is unobstructed.
- Any pointer movement, click/tap, or keyboard activity must immediately bring the HUD toolbar back to full visibility.

### D. Responsive Kiosk & Mobile Layout
- The application must render cleanly on both widescreen kiosk (`1920x1080`) and mobile (`390x844`) viewports with zero horizontal page overflow and accessible, legible controls.
