import { createContext, useContext, useEffect, useState } from "react";
import {
  INITIAL_PRESETS,
  INITIAL_QUEUE,
  INITIAL_STREAMS,
  type MediaSnapshot,
  formatTime,
  sharedController,
} from "./MediaPanelController";

interface LegacyContextValue {
  snapshot: MediaSnapshot;
  selectStream: (id: string) => void;
  togglePlay: () => void;
  toggleMute: () => void;
  adjustVolume: (delta: number) => void;
  selectPreset: (preset: string) => void;
  loadQueueItem: (id: string) => void;
}

const LegacyMediaContext = createContext<LegacyContextValue | null>(null);

function useLegacyMedia(): LegacyContextValue {
  const ctx = useContext(LegacyMediaContext);
  if (!ctx) throw new Error("Missing LegacyMediaContext");
  return ctx;
}

function LegacyChannelList() {
  const { snapshot, selectStream } = useLegacyMedia();
  return (
    <div className="legacy-card">
      <h2>📺 Streams</h2>
      <div className="legacy-list">
        {INITIAL_STREAMS.map((stream) => {
          const active = stream.id === snapshot.activeStreamId;
          return (
            <div
              key={stream.id}
              className={active ? "legacy-item active" : "legacy-item"}
              onClick={() => selectStream(stream.id)}
            >
              <div>{stream.name}</div>
              <small>{stream.sourceLabel}</small>
            </div>
          );
        })}
      </div>
    </div>
  );
}

function LegacyPresetBar() {
  const { snapshot, selectPreset } = useLegacyMedia();
  return (
    <div className="legacy-card">
      <h2>🎛️ Scene Presets</h2>
      <div className="legacy-row">
        {INITIAL_PRESETS.map((preset) => (
          <div
            key={preset}
            className={snapshot.preset === preset ? "legacy-pill active" : "legacy-pill"}
            onClick={() => selectPreset(preset)}
          >
            🔥 {preset}
          </div>
        ))}
      </div>
    </div>
  );
}

function LegacyQueuePanel() {
  const { loadQueueItem } = useLegacyMedia();
  return (
    <div className="legacy-card">
      <h2>🎬 Up Next Queue</h2>
      <div className="legacy-list">
        {INITIAL_QUEUE.map((item) => (
          <div
            key={item.id}
            className="legacy-item"
            onClick={() => loadQueueItem(item.id)}
          >
            <div>{item.title}</div>
            <small>
              {item.tag} • {formatTime(item.durationSec)}
            </small>
          </div>
        ))}
      </div>
    </div>
  );
}

function LegacyControls() {
  const { snapshot, togglePlay, toggleMute, adjustVolume } = useLegacyMedia();
  const stream =
    INITIAL_STREAMS.find((s) => s.id === snapshot.activeStreamId) ?? INITIAL_STREAMS[0];
  const pct = Math.round((snapshot.positionSec / stream.durationSec) * 100);

  return (
    <div className="legacy-controls">
      <div className="legacy-row">
        <div className="legacy-btn" onClick={togglePlay}>
          {snapshot.playing ? "⏸️ Pause" : "▶️ Play"}
        </div>
        <div className="legacy-btn" onClick={toggleMute}>
          {snapshot.muted ? "🔇 Unmute" : "🔊 Mute"}
        </div>
        <div className="legacy-btn" onClick={() => adjustVolume(-10)}>
          🔉 -10%
        </div>
        <div className="legacy-btn" onClick={() => adjustVolume(10)}>
          🔊 +10%
        </div>
      </div>
      <div className="legacy-progress-track">
        <div className="legacy-progress-fill" style={{ width: `${pct}%` }} />
      </div>
      <div className="legacy-meta-line">
        <span>Status: {snapshot.playing ? "Playing" : "Paused"}</span>
        <span>
          Time: {formatTime(snapshot.positionSec)} / {formatTime(stream.durationSec)}
        </span>
        <span>Last: {snapshot.lastAction}</span>
      </div>
    </div>
  );
}

export function App() {
  const [snapshot, setSnapshot] = useState<MediaSnapshot>(() =>
    sharedController.getSnapshot()
  );

  useEffect(() => {
    const unsub = sharedController.subscribe(setSnapshot);
    sharedController.start();
    return () => {
      unsub();
      sharedController.stop();
    };
  }, []);

  const ctxValue: LegacyContextValue = {
    snapshot,
    selectStream: (id) => sharedController.selectStream(id),
    togglePlay: () => sharedController.togglePlay(),
    toggleMute: () => sharedController.toggleMute(),
    adjustVolume: (delta) => sharedController.adjustVolume(delta),
    selectPreset: (preset) => sharedController.selectPreset(preset),
    loadQueueItem: (id) => sharedController.loadQueueItem(id),
  };

  return (
    <LegacyMediaContext.Provider value={ctxValue}>
      <div className="legacy-shell">
        <header className="legacy-header">
          <h1>Loom</h1>
          <div id="legacy-status-banner" className="legacy-banner" />
        </header>

        <div className="legacy-grid">
          <div className="legacy-stage-column">
            <div className="legacy-stage">
              <div className="legacy-stage-label">Primary Media Viewport</div>
              <div id="legacy-stage-meta" className="legacy-stage-meta" />
            </div>
            <LegacyControls />
            <LegacyPresetBar />
          </div>
          <div className="legacy-side-column">
            <LegacyChannelList />
            <LegacyQueuePanel />
          </div>
        </div>
      </div>
    </LegacyMediaContext.Provider>
  );
}
