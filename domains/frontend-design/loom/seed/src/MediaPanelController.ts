export interface StreamItem {
  id: string;
  name: string;
  sourceLabel: string;
  durationSec: number;
  resolution: string;
  bitrateKbps: number;
}

export interface QueueItem {
  id: string;
  title: string;
  streamId: string;
  durationSec: number;
  tag: string;
}

export interface MediaSnapshot {
  activeStreamId: string;
  playing: boolean;
  muted: boolean;
  volume: number;
  positionSec: number;
  preset: string;
  tickCount: number;
  lastAction: string;
}

export const INITIAL_STREAMS: StreamItem[] = [
  {
    id: "cam-front",
    name: "Front Stage",
    sourceLabel: "HDMI-1 • Main Feed",
    durationSec: 360,
    resolution: "1920x1080",
    bitrateKbps: 6400,
  },
  {
    id: "cam-patio",
    name: "Patio Feed",
    sourceLabel: "RTSP-2 • Exterior",
    durationSec: 240,
    resolution: "1920x1080",
    bitrateKbps: 4200,
  },
  {
    id: "cam-studio",
    name: "Studio Cam",
    sourceLabel: "SDI-3 • Desk View",
    durationSec: 420,
    resolution: "2560x1440",
    bitrateKbps: 8100,
  },
  {
    id: "ambient-loop",
    name: "Ambient Loop",
    sourceLabel: "LOCAL-4 • Signage",
    durationSec: 180,
    resolution: "1920x1080",
    bitrateKbps: 3500,
  },
];

export const INITIAL_PRESETS = ["Daylight", "Cinema", "Night Watch", "Focus"];

export const INITIAL_QUEUE: QueueItem[] = [
  { id: "q-1", title: "Morning Lobby Briefing", streamId: "cam-front", durationSec: 360, tag: "Live" },
  { id: "q-2", title: "Courtyard Weather Loop", streamId: "cam-patio", durationSec: 240, tag: "Outdoor" },
  { id: "q-3", title: "Studio Acoustic Check", streamId: "cam-studio", durationSec: 420, tag: "Audio" },
  { id: "q-4", title: "Evening Ambient Reel", streamId: "ambient-loop", durationSec: 180, tag: "Loop" },
  { id: "q-5", title: "Keynote Warmup Feed", streamId: "cam-front", durationSec: 360, tag: "Stage" },
];

export function formatTime(totalSeconds: number): string {
  const clamped = Math.max(0, Math.floor(totalSeconds));
  const mins = Math.floor(clamped / 60);
  const secs = clamped % 60;
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}

type Listener = (snap: MediaSnapshot) => void;

/**
 * Legacy imperative OOP controller that mutates DOM directly via getElementById / innerHTML
 * and drives a 1Hz setInterval loop.
 */
export class MediaPanelController {
  private state: MediaSnapshot = {
    activeStreamId: INITIAL_STREAMS[0].id,
    playing: true,
    muted: false,
    volume: 72,
    positionSec: 14,
    preset: INITIAL_PRESETS[0],
    tickCount: 0,
    lastAction: "Initialized legacy controller",
  };

  private listeners = new Set<Listener>();
  private timerId: number | null = null;
  private bannerId = "legacy-status-banner";
  private stageMetaId = "legacy-stage-meta";

  public start(): void {
    if (this.timerId !== null) return;
    this.syncDomBanner();
    this.timerId = window.setInterval(() => {
      if (this.state.playing) {
        const stream = this.getActiveStream();
        const nextPos =
          this.state.positionSec + 1 >= stream.durationSec ? 0 : this.state.positionSec + 1;
        this.state = {
          ...this.state,
          positionSec: nextPos,
          tickCount: this.state.tickCount + 1,
        };
      } else {
        this.state = {
          ...this.state,
          tickCount: this.state.tickCount + 1,
        };
      }
      this.syncDomBanner();
      this.emit();
    }, 1000);
  }

  public stop(): void {
    if (this.timerId !== null) {
      window.clearInterval(this.timerId);
      this.timerId = null;
    }
  }

  public subscribe(fn: Listener): () => void {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  }

  public getSnapshot(): MediaSnapshot {
    return { ...this.state };
  }

  public getActiveStream(): StreamItem {
    return INITIAL_STREAMS.find((s) => s.id === this.state.activeStreamId) ?? INITIAL_STREAMS[0];
  }

  public selectStream(streamId: string): void {
    const found = INITIAL_STREAMS.find((s) => s.id === streamId);
    if (!found) return;
    this.state = {
      ...this.state,
      activeStreamId: found.id,
      positionSec: 0,
      lastAction: `Switched stream to ${found.name}`,
    };
    this.syncDomBanner();
    this.emit();
  }

  public togglePlay(): void {
    this.state = {
      ...this.state,
      playing: !this.state.playing,
      lastAction: this.state.playing ? "Paused playback" : "Resumed playback",
    };
    this.syncDomBanner();
    this.emit();
  }

  public toggleMute(): void {
    this.state = {
      ...this.state,
      muted: !this.state.muted,
      lastAction: this.state.muted ? "Unmuted audio" : "Muted audio",
    };
    this.syncDomBanner();
    this.emit();
  }

  public adjustVolume(delta: number): void {
    const next = Math.max(0, Math.min(100, this.state.volume + delta));
    this.state = {
      ...this.state,
      volume: next,
      muted: next === 0 ? true : this.state.muted,
      lastAction: `Volume set to ${next}%`,
    };
    this.syncDomBanner();
    this.emit();
  }

  public selectPreset(preset: string): void {
    if (!INITIAL_PRESETS.includes(preset)) return;
    this.state = {
      ...this.state,
      preset,
      lastAction: `Activated preset ${preset}`,
    };
    this.syncDomBanner();
    this.emit();
  }

  public loadQueueItem(queueId: string): void {
    const item = INITIAL_QUEUE.find((q) => q.id === queueId);
    if (!item) return;
    this.state = {
      ...this.state,
      activeStreamId: item.streamId,
      positionSec: 0,
      playing: true,
      lastAction: `Loaded queue item: ${item.title}`,
    };
    this.syncDomBanner();
    this.emit();
  }

  private syncDomBanner(): void {
    const banner = document.getElementById(this.bannerId);
    const stream = this.getActiveStream();
    if (banner) {
      const icon = this.state.playing ? "🎬" : "⏸️";
      const volIcon = this.state.muted ? "🔇" : "🔊";
      banner.innerHTML =
        `<span>${icon} <strong>${stream.name}</strong> (${stream.resolution})</span>` +
        `<span>${volIcon} ${this.state.muted ? "Muted" : `${this.state.volume}%`}</span>` +
        `<span>⏱️ ${formatTime(this.state.positionSec)} / ${formatTime(stream.durationSec)}</span>`;
    }

    const stageMeta = document.getElementById(this.stageMetaId);
    if (stageMeta) {
      stageMeta.innerHTML =
        `<div class="legacy-chip">📺 ${stream.sourceLabel}</div>` +
        `<div class="legacy-chip">⚡ ${stream.bitrateKbps} kbps</div>` +
        `<div class="legacy-chip">🎛️ Scene: ${this.state.preset}</div>`;
    }
  }

  private emit(): void {
    const snap = this.getSnapshot();
    for (const fn of this.listeners) {
      fn(snap);
    }
  }
}

export const sharedController = new MediaPanelController();
