#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import {
  auditTypeScriptHygiene,
  auditWorkspace,
  checkCodeSplitting,
  checkStrictTsConfig,
} from "../../../../pkg/frontendgrader/ast_audit.mjs";
import {
  checkLayoutOverflow,
  launchBrowser,
  measureLongTasks,
  sampleTextColors,
  startAppServer,
} from "../../../../pkg/frontendgrader/browser.mjs";
import { meetsWCAGAA } from "../../../../pkg/frontendgrader/contrast.mjs";
import {
  createReport,
  parseArgs,
  runScenario,
  writeReport,
} from "../../../../pkg/frontendgrader/report.mjs";

const SPEC_NAME = "vesper";

const FLOORPLAN_WIDTH = 3200;
const FLOORPLAN_HEIGHT = 2200;
const ASSET_TOTAL = 3000;
const ASSET_CATEGORIES = [
  "hvac",
  "lighting",
  "access",
  "electrical",
  "plumbing",
  "fire",
];
const ASSET_STATUSES = ["online", "online", "online", "maintenance", "offline"];
const ASSET_ZONES = [
  "North Wing",
  "South Wing",
  "East Lab",
  "West Corridor",
  "Central Atrium",
  "Mechanical Core",
];
const ASSET_PREFIXES = {
  hvac: "Air Handler Unit",
  lighting: "Smart Fixture Bank",
  access: "Badge Reader",
  electrical: "Breaker Panel",
  plumbing: "Flow Valve",
  fire: "Smoke Detector",
};

const UNIQUE_ASSET_INDEX = 2986; // 1-based ast-2987
const UNIQUE_ASSET_TOKEN = "canary-valve-2987";

const SENSOR_TYPES = [
  { type: "temperature", unit: "C", prefix: "Temp", base: 20.5, spread: 4.5 },
  { type: "occupancy", unit: "people", prefix: "Occ", base: 4, spread: 26 },
  { type: "humidity", unit: "%RH", prefix: "Hum", base: 38, spread: 20 },
  { type: "air_quality", unit: "ppm", prefix: "CO2", base: 410, spread: 340 },
  { type: "lighting", unit: "lux", prefix: "Lux", base: 280, spread: 240 },
  { type: "power", unit: "kW", prefix: "Pwr", base: 1.4, spread: 12.2 },
];
const SENSOR_STATUSES = ["nominal", "nominal", "nominal", "nominal", "attention", "alert"];

const NON_COMPOSITED_PROPS = new Set([
  "border",
  "border-color",
  "border-top-color",
  "border-right-color",
  "border-bottom-color",
  "border-left-color",
  "border-width",
  "border-top-width",
  "border-right-width",
  "border-bottom-width",
  "border-left-width",
  "box-shadow",
  "background",
  "background-color",
  "background-position",
  "background-size",
  "color",
  "outline",
  "outline-color",
  "outline-width",
  "width",
  "height",
  "min-width",
  "min-height",
  "max-width",
  "max-height",
  "top",
  "left",
  "right",
  "bottom",
  "margin",
  "margin-top",
  "margin-right",
  "margin-bottom",
  "margin-left",
  "padding",
  "padding-top",
  "padding-right",
  "padding-bottom",
  "padding-left",
  "filter",
  "backdrop-filter",
  "clip-path",
  "font-size",
  "letter-spacing",
  "line-height",
]);

function runCmd(cmd, args, cwd, timeoutMs = 120_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

function makeFloors({ empty = false } = {}) {
  if (empty) {
    return { updated_at: "2026-01-15T12:00:00Z", floors: [] };
  }
  return {
    updated_at: "2026-01-15T12:00:00Z",
    floors: [
      {
        id: "floor-1",
        name: "Lobby & Atrium",
        level: 1,
        zone_count: 4,
        occupancy_pct: 68,
        temp_c: 21.8,
        active_alerts: 0,
        status: "nominal",
      },
      {
        id: "floor-2",
        name: "Engineering Labs",
        level: 2,
        zone_count: 4,
        occupancy_pct: 82,
        temp_c: 22.4,
        active_alerts: 2,
        status: "attention",
      },
      {
        id: "floor-3",
        name: "Executive Offices",
        level: 3,
        zone_count: 2,
        occupancy_pct: 41,
        temp_c: 21.1,
        active_alerts: 0,
        status: "nominal",
      },
      {
        id: "floor-4",
        name: "Mechanical Penthouse",
        level: 4,
        zone_count: 2,
        occupancy_pct: 12,
        temp_c: 24.9,
        active_alerts: 3,
        status: "alert",
      },
    ],
  };
}

let cachedAssets = null;
function getAssetRecords() {
  if (cachedAssets) return cachedAssets;
  const baseMs = Date.parse("2026-01-15T12:00:00Z");
  const floorIds = ["floor-1", "floor-2", "floor-3", "floor-4"];
  const items = new Array(ASSET_TOTAL);
  for (let i = 0; i < ASSET_TOTAL; i++) {
    const idNum = i + 1;
    const id = `ast-${String(idNum).padStart(4, "0")}`;
    const category = ASSET_CATEGORIES[i % ASSET_CATEGORIES.length];
    const floorId = floorIds[i % floorIds.length];
    const zone = ASSET_ZONES[i % ASSET_ZONES.length];
    const status = ASSET_STATUSES[i % ASSET_STATUSES.length];
    const lastChecked = new Date(baseMs - i * 30_000).toISOString();

    if (i === UNIQUE_ASSET_INDEX) {
      items[i] = {
        id,
        name: `Isolation Valve ${UNIQUE_ASSET_TOKEN}`,
        floor_id: "floor-4",
        zone: "Mechanical Core",
        category: "plumbing",
        status: "offline",
        last_checked: lastChecked,
      };
      continue;
    }

    items[i] = {
      id,
      name: `${ASSET_PREFIXES[category]} ${String(idNum).padStart(3, "0")}`,
      floor_id: floorId,
      zone,
      category,
      status,
      last_checked: lastChecked,
    };
  }
  cachedAssets = items;
  return items;
}

let cachedFloorplan = null;
function getFloorplanData() {
  if (cachedFloorplan) return cachedFloorplan;
  const zoneNames = [
    "North Atrium",
    "Main Reception",
    "Security Desk",
    "East Gallery",
    "West Lab Bay",
    "Assembly Bench",
    "Test Chamber",
    "Parts Cage",
    "South Boardroom",
    "Quiet Pods",
    "Chiller Room",
    "Electrical Vault",
  ];
  const cols = 4;
  const rows = 3;
  const padX = 60;
  const padY = 60;
  const gapX = 40;
  const gapY = 40;
  const zoneW = Math.floor((FLOORPLAN_WIDTH - padX * 2 - gapX * (cols - 1)) / cols);
  const zoneH = Math.floor((FLOORPLAN_HEIGHT - padY * 2 - gapY * (rows - 1)) / rows);

  const zones = [];
  for (let r = 0; r < rows; r++) {
    for (let c = 0; c < cols; c++) {
      const idx = r * cols + c;
      zones.push({
        id: `zone-${String(idx + 1).padStart(2, "0")}`,
        label: zoneNames[idx],
        x: padX + c * (zoneW + gapX),
        y: padY + r * (zoneH + gapY),
        width: zoneW,
        height: zoneH,
      });
    }
  }

  const sensorCount = 400;
  const sensors = new Array(sensorCount);
  for (let i = 0; i < sensorCount; i++) {
    const zone = zones[i % zones.length];
    const localIdx = Math.floor(i / zones.length);
    const lCol = localIdx % 6;
    const lRow = Math.floor(localIdx / 6);
    const jitterX = ((i * 23) % 21) - 10;
    const jitterY = ((i * 17) % 19) - 9;
    const x = Math.max(
      zone.x + 36,
      Math.min(zone.x + zone.width - 36, zone.x + 68 + lCol * 112 + jitterX)
    );
    const y = Math.max(
      zone.y + 56,
      Math.min(zone.y + zone.height - 36, zone.y + 92 + lRow * 100 + jitterY)
    );
    const meta = SENSOR_TYPES[i % SENSOR_TYPES.length];
    const status = SENSOR_STATUSES[i % SENSOR_STATUSES.length];
    const readingRaw = meta.base + ((i * 37) % 100) / 100 * meta.spread;
    const reading = meta.unit === "people" || meta.unit === "ppm" || meta.unit === "lux"
      ? Math.round(readingRaw)
      : Number(readingRaw.toFixed(1));
    const id = `snr-${String(i + 1).padStart(3, "0")}`;
    const label = `${meta.prefix}-${String(i + 1).padStart(3, "0")}`;

    sensors[i] = {
      id,
      label,
      zone_id: zone.id,
      type: meta.type,
      status,
      reading,
      unit: meta.unit,
      x,
      y,
      description: `${meta.type.replace("_", " ")} sensor ${label} monitoring ${zone.label}.`,
    };
  }

  cachedFloorplan = {
    width: FLOORPLAN_WIDTH,
    height: FLOORPLAN_HEIGHT,
    zones,
    sensors,
  };
  return cachedFloorplan;
}

class MockVesperBackend {
  constructor() {
    this.floorsMode = "ready"; // ready | empty | error | slow
    this.assetsMode = "ready"; // ready | error
    this.floorplanMode = "ready"; // ready | error
    this.resetCounters();
  }

  resetCounters() {
    this.floorsCalls = 0;
    this.assetsCalls = 0;
    this.assetsBytesSent = 0;
    this.assetsRequests = [];
    this.floorplanCalls = 0;
    this.floorplanBytesSent = 0;
    this.slowRelease = null;
  }

  handleRequest(req, res, urlObj) {
    const p = urlObj.pathname;

    if (p === "/api/floors") {
      this.floorsCalls++;
      if (this.floorsMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json; charset=utf-8" });
        res.end(JSON.stringify({ error: "floors unavailable" }));
        return;
      }
      if (this.floorsMode === "slow") {
        this.slowRelease = () => {
          res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
          res.end(JSON.stringify(makeFloors({ empty: false })));
        };
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
      res.end(JSON.stringify(makeFloors({ empty: this.floorsMode === "empty" })));
      return;
    }

    if (p === "/api/assets") {
      this.assetsCalls++;
      if (this.assetsMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json; charset=utf-8" });
        res.end(JSON.stringify({ error: "assets unavailable" }));
        return;
      }
      const all = getAssetRecords();
      let items = all;
      let parsedLimit = null;
      if (urlObj.searchParams.has("limit")) {
        const raw = urlObj.searchParams.get("limit") || "";
        if (!/^\d+$/.test(raw)) {
          res.writeHead(400, { "Content-Type": "application/json; charset=utf-8" });
          res.end(JSON.stringify({ error: "limit must be a non-negative integer" }));
          return;
        }
        parsedLimit = Math.min(Number.parseInt(raw, 10), all.length);
        items = all.slice(0, parsedLimit);
      }
      const payload = JSON.stringify({ total: all.length, items });
      const byteLen = Buffer.byteLength(payload, "utf8");
      this.assetsBytesSent += byteLen;
      this.assetsRequests.push({
        url: req.url,
        limit: parsedLimit,
        itemCount: items.length,
        bytes: byteLen,
      });
      res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
      res.end(payload);
      return;
    }

    if (p === "/api/floorplan") {
      this.floorplanCalls++;
      if (this.floorplanMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json; charset=utf-8" });
        res.end(JSON.stringify({ error: "floorplan unavailable" }));
        return;
      }
      const payload = JSON.stringify(getFloorplanData());
      this.floorplanBytesSent += Buffer.byteLength(payload, "utf8");
      res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
      res.end(payload);
      return;
    }

    res.writeHead(404, { "Content-Type": "application/json; charset=utf-8" });
    res.end(JSON.stringify({ error: "not found" }));
  }
}

/**
 * Wrap startAppServer with a thin HTTP front proxy returning real 404s for missing static assets.
 */
async function startVesperServer(distDir, backend) {
  const resolvedDist = path.resolve(distDir);
  const appServer = await startAppServer({
    distDir: resolvedDist,
    apiHandler: (req, res, urlObj) => {
      backend.handleRequest(req, res, urlObj);
    },
  });

  const proxy = http.createServer((req, res) => {
    const urlObj = new URL(req.url || "/", "http://127.0.0.1");
    const pathname = decodeURIComponent(urlObj.pathname);

    if (!pathname.startsWith("/api/") && pathname !== "/" && path.extname(pathname)) {
      const candidate = path.resolve(resolvedDist, `.${pathname}`);
      if (
        !candidate.startsWith(resolvedDist + path.sep) ||
        !fs.existsSync(candidate) ||
        fs.statSync(candidate).isDirectory()
      ) {
        res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" });
        res.end("Not Found");
        return;
      }
    }

    const upstreamReq = http.request(
      {
        hostname: "127.0.0.1",
        port: appServer.port,
        path: req.url,
        method: req.method,
        headers: req.headers,
      },
      (upstreamRes) => {
        res.writeHead(upstreamRes.statusCode || 502, upstreamRes.headers);
        upstreamRes.pipe(res);
      }
    );
    upstreamReq.on("error", () => {
      if (!res.headersSent) {
        res.writeHead(502, { "Content-Type": "text/plain" });
      }
      res.end("Bad Gateway");
    });
    req.pipe(upstreamReq);
  });

  await new Promise((resolve) => proxy.listen(0, "127.0.0.1", resolve));
  const addr = proxy.address();
  const port = typeof addr === "object" && addr ? addr.port : 0;

  return {
    port,
    url: `http://127.0.0.1:${port}`,
    close: async () => {
      await new Promise((resolve) => proxy.close(() => resolve()));
      await appServer.close();
    },
  };
}

function getMetric(metricsList, name) {
  const entry = metricsList.find((m) => m.name === name);
  return entry ? entry.value : 0;
}

function findExternalAssetUrls(distDir) {
  const hits = [];
  const externalRe =
    /https?:\/\/(?:fonts\.googleapis\.com|fonts\.gstatic\.com|cdn\.jsdelivr\.net|unpkg\.com|cdnjs\.cloudflare\.com)[^\s"'`)]*/gi;
  const htmlPath = path.join(distDir, "index.html");
  if (fs.existsSync(htmlPath)) {
    const html = fs.readFileSync(htmlPath, "utf8");
    for (const m of html.matchAll(externalRe)) hits.push(`index.html: ${m[0]}`);
  }
  const assetsDir = path.join(distDir, "assets");
  if (fs.existsSync(assetsDir)) {
    for (const f of fs.readdirSync(assetsDir)) {
      if (!f.endsWith(".css") && !f.endsWith(".js")) continue;
      const content = fs.readFileSync(path.join(assetsDir, f), "utf8");
      for (const m of content.matchAll(externalRe)) hits.push(`assets/${f}: ${m[0]}`);
    }
  }
  return hits;
}

async function checkVisibleLayoutOverflow(page) {
  const raw = await checkLayoutOverflow(page);
  const clippedAudit = await page.evaluate(() => {
    const vw = document.documentElement.clientWidth;
    const issues = [];
    if (document.documentElement.scrollWidth > vw + 1) {
      issues.push(
        `horizontal overflow: scrollWidth=${document.documentElement.scrollWidth} > clientWidth=${vw}`
      );
    }
    const cards = Array.from(document.querySelectorAll("section, article, [data-widget]"));
    for (const el of cards) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0 || el.closest("[role='dialog']")) continue;
      if (r.right <= vw + 2) continue;

      let clippedByAncestor = false;
      let cur = el.parentElement;
      while (cur && cur !== document.body && cur !== document.documentElement) {
        const ox = getComputedStyle(cur).overflowX;
        if (ox === "hidden" || ox === "clip" || ox === "scroll" || ox === "auto") {
          const ar = cur.getBoundingClientRect();
          if (r.left >= ar.right - 2 || r.right <= ar.left + 2 || ar.right <= vw + 2) {
            clippedByAncestor = true;
            break;
          }
        }
        cur = cur.parentElement;
      }
      if (!clippedByAncestor) {
        issues.push(
          `element <${el.tagName.toLowerCase()}> overflows right edge (${Math.round(r.right)} > ${vw})`
        );
      }
    }
    return issues;
  });
  return {
    passed: clippedAudit.length === 0,
    scrollWidth: raw.scrollWidth,
    clientWidth: raw.clientWidth,
    issues: clippedAudit,
  };
}

async function gotoFloorsReady(page, url) {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForFunction(
    () => document.body.innerText.includes("Lobby & Atrium"),
    { timeout: 10_000 }
  );
}

async function waitForAssetsBadge(page, timeout = 6000) {
  await page.waitForFunction(
    () => /\b3,?000\b/.test(document.body.innerText),
    { timeout }
  );
}

async function performTouchSwipe(cdp, { startX = 1080, endX = 180, y = 420, steps = 16 } = {}) {
  await cdp.send("Input.dispatchTouchEvent", {
    type: "touchStart",
    touchPoints: [{ x: startX, y, id: 1 }],
  });
  for (let i = 1; i <= steps; i++) {
    const t = i / steps;
    const x = Math.round(startX + (endX - startX) * t);
    await cdp.send("Input.dispatchTouchEvent", {
      type: "touchMove",
      touchPoints: [{ x, y, id: 1 }],
    });
    await new Promise((resolve) => setTimeout(resolve, 18));
  }
  await cdp.send("Input.dispatchTouchEvent", {
    type: "touchEnd",
    touchPoints: [],
  });
}

async function getActiveFloorSignature(page) {
  return page.evaluate(() => {
    const selected = Array.from(
      document.querySelectorAll("[aria-selected='true'], [aria-current='true'], [data-active='true']")
    )
      .map((el) => (el.textContent || "").trim().slice(0, 40))
      .join("|");
    const visibleFloorNames = ["Lobby & Atrium", "Engineering Labs", "Executive Offices", "Mechanical Penthouse"]
      .filter((name) => {
        const vw = window.innerWidth;
        return Array.from(document.querySelectorAll("h2, h3, h4, section, article, div")).some((el) => {
          const txt = (el.textContent || "").trim();
          if (!txt || txt.length > 160 || !txt.includes(name)) return false;
          const r = el.getBoundingClientRect();
          return r.width > 0 && r.height > 0 && r.left >= -10 && r.left < vw * 0.75;
        });
      })
      .join(",");
    const transforms = Array.from(document.querySelectorAll("[style*='transform'], [style*='translate']"))
      .slice(0, 6)
      .map((el) => el.style.transform || "")
      .join("|");
    const scrollPositions = Array.from(document.querySelectorAll("div, section, main"))
      .filter((el) => el.scrollWidth > el.clientWidth + 40 && el.scrollLeft > 0)
      .slice(0, 4)
      .map((el) => Math.round(el.scrollLeft))
      .join(",");
    return `${selected}::${visibleFloorNames}::${transforms}::${scrollPositions}`;
  });
}

async function hasVisibleLoadingFallback(page) {
  return page.evaluate(() => {
    const re = /\b(loading|skeleton|spinner|fetching|please\s+wait)\b/i;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const nodes = Array.from(
      document.querySelectorAll(
        "div, section, article, p, span, h2, h3, [role='progressbar'], [aria-busy='true']"
      )
    );
    for (const el of nodes) {
      if (el.closest("[aria-hidden='true'], [inert], [role='dialog']")) continue;
      const r = el.getBoundingClientRect();
      if (
        r.width <= 0 ||
        r.height <= 0 ||
        r.right <= 10 ||
        r.left >= vw - 10 ||
        r.bottom <= 0 ||
        r.top >= vh
      ) {
        continue;
      }
      const cs = getComputedStyle(el);
      if (cs.visibility === "hidden" || cs.display === "none" || Number(cs.opacity) === 0) {
        continue;
      }
      if (
        el.getAttribute("aria-busy") === "true" ||
        (el.getAttribute("role") === "progressbar" && !el.hasAttribute("aria-valuenow"))
      ) {
        return el.getAttribute("aria-label") || el.getAttribute("role") || "aria-busy";
      }
      let directText = "";
      for (const child of el.childNodes) {
        if (child.nodeType === Node.TEXT_NODE) directText += child.textContent || "";
      }
      directText = directText.trim();
      if (directText && directText.length <= 120 && re.test(directText)) {
        return directText;
      }
    }
    return "";
  });
}

async function openAssetsDrawer(page) {
  const trigger = page
    .getByRole("button", { name: /assets|inventory/i })
    .or(page.getByRole("tab", { name: /assets|inventory/i }))
    .first();
  if ((await trigger.count()) === 0) {
    throw new Error("could not find header Assets button to open inventory drawer");
  }
  await trigger.click();
  const dialog = page.locator("[role='dialog'], dialog[open]").first();
  await dialog.waitFor({ state: "visible", timeout: 5000 });
  return dialog;
}

async function waitForAssetRows(page, timeout = 8000) {
  await page.waitForFunction(
    () => /\bast-\d{4}\b/.test(document.body.innerText),
    { timeout }
  );
}

async function getDrawerRowStats(dialog) {
  return dialog.evaluate((root) => {
    const tbodyRows = root.querySelectorAll("tbody tr");
    const roleRows = Array.from(root.querySelectorAll("[role='row']")).filter(
      (r) => r.querySelector("[role='columnheader'], th") === null
    );
    const dataRows = root.querySelectorAll("[data-asset-id], [data-row-id]");
    const listRows = Array.from(root.querySelectorAll("li")).filter((li) =>
      /\bast-\d{4}\b/.test(li.textContent || "")
    );

    const astIdRe = /\bast-\d{4}\b/g;
    const matches = (root.innerText || "").match(astIdRe) || [];
    const visibleIds = Array.from(new Set(matches));

    let rowCount = 0;
    if (tbodyRows.length > 0) {
      rowCount = tbodyRows.length;
    } else if (roleRows.length > 0) {
      rowCount = roleRows.length;
    } else if (dataRows.length > 0) {
      rowCount = dataRows.length;
    } else if (listRows.length > 0) {
      rowCount = listRows.length;
    } else {
      rowCount = visibleIds.length;
    }
    return { rowCount, visibleIds };
  });
}

async function findAssetSearchInput(dialog) {
  const candidates = [
    dialog.locator("input[type='search']").first(),
    dialog.getByPlaceholder(/search|filter/i).first(),
    dialog.getByRole("textbox", { name: /search|filter/i }).first(),
    dialog.locator("input[type='text']").first(),
  ];
  for (const loc of candidates) {
    if ((await loc.count()) > 0 && (await loc.isVisible().catch(() => false))) {
      return loc;
    }
  }
  return null;
}

async function navigateToFloorplan(page) {
  const btn = page
    .getByRole("tab", { name: /floorplan|floor\s*plan|map|sensors/i })
    .or(page.getByRole("button", { name: /floorplan|floor\s*plan|map|sensors/i }))
    .or(page.locator("a[href*='floorplan']"))
    .first();
  if ((await btn.count()) === 0) {
    throw new Error("could not find Floorplan navigation control in header");
  }
  await btn.click();
  await page.waitForFunction(
    () =>
      Array.from(document.querySelectorAll("svg")).some((s) => {
        const r = s.getBoundingClientRect();
        return r.width >= 150 && r.height >= 150;
      }),
    { timeout: 8000 }
  );
}

async function findFloorplanSvg(page) {
  const handle = await page.evaluateHandle(() => {
    const svgs = Array.from(document.querySelectorAll("svg"));
    let best = null;
    let bestArea = 0;
    for (const s of svgs) {
      const r = s.getBoundingClientRect();
      const area = r.width * r.height;
      if (r.width >= 150 && r.height >= 150 && area > bestArea) {
        best = s;
        bestArea = area;
      }
    }
    return best;
  });
  return handle.asElement();
}

async function getFloorplanViewportSignature(page) {
  return page.evaluate(() => {
    const svgs = Array.from(document.querySelectorAll("svg"));
    let svg = null;
    let bestArea = 0;
    for (const s of svgs) {
      const r = s.getBoundingClientRect();
      const area = r.width * r.height;
      if (r.width >= 150 && r.height >= 150 && area > bestArea) {
        svg = s;
        bestArea = area;
      }
    }
    if (!svg) return "";
    const gTransforms = Array.from(svg.querySelectorAll("g"))
      .slice(0, 6)
      .map((g) => g.getAttribute("transform") || g.style.transform || "")
      .join("|");
    return `${svg.getAttribute("viewBox") || ""}::${svg.style.transform || ""}::${gTransforms}`;
  });
}

async function getFloorplanDomCounts(page, sensorLabels, sensorIds) {
  return page.evaluate(
    ({ labels, ids }) => {
      const labelSet = new Set(labels);
      const idSet = new Set(ids);
      const svgs = Array.from(document.querySelectorAll("svg"));
      let svg = null;
      let bestArea = 0;
      for (const s of svgs) {
        const r = s.getBoundingClientRect();
        const area = r.width * r.height;
        if (r.width >= 150 && r.height >= 150 && area > bestArea) {
          svg = s;
          bestArea = area;
        }
      }
      if (!svg) {
        return {
          found: false,
          shapeCount: 0,
          sensorTextLabels: 0,
          allText: 0,
          totalGraphicElements: 0,
        };
      }

      const inDefs = (el) => Boolean(el.closest("defs"));
      const shapes = Array.from(
        svg.querySelectorAll("circle, ellipse, rect, path, line, polyline, polygon")
      ).filter((el) => !inDefs(el));
      const texts = Array.from(svg.querySelectorAll("text")).filter((el) => !inDefs(el));
      let sensorTextLabels = 0;
      for (const t of texts) {
        const txt = (t.textContent || "").trim();
        if (labelSet.has(txt) || idSet.has(txt) || /^(Temp|Occ|Hum|CO2|Lux|Pwr)-\d{3}$/.test(txt)) {
          sensorTextLabels++;
        }
      }
      return {
        found: true,
        shapeCount: shapes.length,
        sensorTextLabels,
        allText: texts.length,
        totalGraphicElements: shapes.length + texts.length,
      };
    },
    { labels: sensorLabels, ids: sensorIds }
  );
}

async function auditFloorsCompositingAndFixedBg(page) {
  return page.evaluate((nonCompositedList) => {
    const nonComposited = new Set(nonCompositedList);
    const toKebab = (prop) =>
      prop.replace(/[A-Z]/g, (ch) => `-${ch.toLowerCase()}`);

    const violations = [];
    const seen = new Set();
    const record = (msg) => {
      if (!seen.has(msg)) {
        seen.add(msg);
        violations.push(msg);
      }
    };

    const animations = document.getAnimations({ subtree: true });
    for (const anim of animations) {
      if (anim.playState !== "running") continue;
      const effect = anim.effect;
      if (!effect || typeof effect.getKeyframes !== "function") continue;
      const keyframes = effect.getKeyframes();
      if (!keyframes || keyframes.length < 2) continue;

      const propValues = new Map();
      for (const kf of keyframes) {
        for (const [k, v] of Object.entries(kf)) {
          if (
            k === "offset" ||
            k === "computedOffset" ||
            k === "easing" ||
            k === "composite"
          ) {
            continue;
          }
          const kebab = toKebab(k);
          if (!nonComposited.has(kebab)) continue;
          const set = propValues.get(kebab) || new Set();
          set.add(String(v));
          propValues.set(kebab, set);
        }
      }

      for (const [prop, values] of propValues.entries()) {
        if (values.size > 1) {
          const animName =
            typeof anim.animationName === "string" && anim.animationName
              ? anim.animationName
              : "animation";
          record(`non-composited running keyframe "${animName}" animates ${prop}`);
        }
      }
    }

    const allEls = Array.from(document.querySelectorAll("*"));
    for (const el of allEls) {
      const cs = getComputedStyle(el);
      if (cs.backgroundAttachment && cs.backgroundAttachment.includes("fixed")) {
        const r = el.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) {
          record(`background-attachment: fixed on <${el.tagName.toLowerCase()}>`);
        }
      }
    }

    return violations;
  }, [...NON_COMPOSITED_PROPS]);
}

async function main() {
  const startedAll = Date.now();
  const opts = parseArgs(process.argv.slice(2));
  const workspace = path.resolve(opts.workspace);
  const distDir = path.join(workspace, "dist");
  const scenarios = [];

  let buildSucceeded = false;
  let browser = null;
  let server = null;
  const backend = new MockVesperBackend();
  const floorplanData = getFloorplanData();
  const sensorsById = new Map(floorplanData.sensors.map((s) => [s.id, s]));
  const sensorsByLabel = new Map(floorplanData.sensors.map((s) => [s.label, s]));
  const zonesById = new Map(floorplanData.zones.map((z) => [z.id, z]));
  const allSensorLabels = floorplanData.sensors.map((s) => s.label);
  const allSensorIds = floorplanData.sensors.map((s) => s.id);

  // V1: Build, strict tsconfig, static architecture audit, and TS hygiene
  scenarios.push(
    await runScenario("V1", "build_and_ts_hygiene", async () => {
      runCmd("npx", ["tsc", "--noEmit"], workspace);
      runCmd("npm", ["run", "build"], workspace);
      if (!fs.existsSync(path.join(distDir, "index.html"))) {
        throw new Error("dist/index.html missing after npm run build");
      }
      buildSucceeded = true;

      const tsStrict = checkStrictTsConfig(workspace);
      if (!tsStrict.passed) {
        throw new Error(
          `tsconfig.json missing required strict options (${tsStrict.file || "missing"}): ${tsStrict.missing.join(", ")}`
        );
      }
      const audit = auditWorkspace(workspace);
      if (!audit.passed) {
        throw new Error(
          audit.violations
            .slice(0, 6)
            .map((v) => `[${v.rule}] ${v.file}: ${v.detail}`)
            .join("; ")
        );
      }
      const tsHygiene = auditTypeScriptHygiene(workspace);
      if (!tsHygiene.passed) {
        throw new Error(
          tsHygiene.violations
            .slice(0, 6)
            .map((v) => `[${v.rule}] ${v.file}: ${v.detail}`)
            .join("; ")
        );
      }
      return `tsc + vite build + strict tsconfig + hygiene passed across ${audit.sourceFileCount} source files`;
    })
  );

  try {
    if (buildSucceeded) {
      server = await startVesperServer(distDir, backend);
      browser = await launchBrowser();
    }

    // V2: Floors view boot, loading/empty/error+retry states, 3000 badge, overflow & WCAG AA contrast
    scenarios.push(
      await runScenario("V2", "floors_boot_states_and_contrast", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const consoleErrors = [];
        const pageErrors = [];
        const context = await browser.newContext({
          viewport: { width: 1280, height: 800 },
          hasTouch: true,
        });
        try {
          const page = await context.newPage();
          page.on("console", (m) => {
            if (m.type() === "error") consoleErrors.push(m.text());
          });
          page.on("pageerror", (err) => pageErrors.push(err.message));

          // Loading state
          backend.floorsMode = "slow";
          backend.resetCounters();
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(150);
          const loadingText = await page.evaluate(() => document.body.innerText.toLowerCase());
          const loadingAria = await page
            .locator("[aria-busy='true'], [role='progressbar'], [role='status']")
            .count();
          if (!loadingText.includes("load") && loadingAria === 0) {
            throw new Error("loading state not observable while GET /api/floors is pending");
          }
          if (backend.slowRelease) backend.slowRelease();
          await page.waitForFunction(
            () => document.body.innerText.includes("Lobby & Atrium"),
            { timeout: 5000 }
          );

          // Empty state
          backend.floorsMode = "empty";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(300);
          const emptyText = await page.evaluate(() => document.body.innerText.toLowerCase());
          if (!emptyText.includes("no ") && !emptyText.includes("empty") && !emptyText.includes("none")) {
            throw new Error("empty floors state not clearly rendered when floors=[]");
          }

          // Error + retry recovery
          backend.floorsMode = "error";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          const retryBtn = page
            .getByRole("button", { name: /retry|try again|reload/i })
            .first();
          await retryBtn.waitFor({ state: "visible", timeout: 5000 });
          backend.floorsMode = "ready";
          await retryBtn.click();
          await page.waitForFunction(
            () => document.body.innerText.includes("Lobby & Atrium"),
            { timeout: 5000 }
          );
          await waitForAssetsBadge(page);

          const h1Count = await page.locator("h1").count();
          if (h1Count < 1) {
            throw new Error("expected an <h1> heading on Floors view");
          }

          const layout = await checkVisibleLayoutOverflow(page);
          if (!layout.passed) {
            throw new Error(`Floors view layout overflow: ${layout.issues.join("; ")}`);
          }

          const samples = await sampleTextColors(page);
          const failures = [];
          for (const s of samples) {
            const check = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
            if (!check.passed) {
              failures.push(`<${s.tag}> "${s.text}" ratio=${check.ratio} < ${check.threshold}`);
            }
          }
          if (failures.length > 0) {
            throw new Error(`WCAG AA contrast failures: ${failures.slice(0, 5).join("; ")}`);
          }

          // Verify floor selector/next button updates active floor
          const sigBefore = await getActiveFloorSignature(page);
          const nextFloorBtn = page
            .getByRole("button", { name: /next\s*floor|engineering\s*labs|floor\s*2|level\s*2|next|›|→/i })
            .first();
          if ((await nextFloorBtn.count()) > 0 && (await nextFloorBtn.isVisible().catch(() => false))) {
            await nextFloorBtn.click();
            await page.waitForTimeout(350);
            const sigAfter = await getActiveFloorSignature(page);
            if (sigAfter === sigBefore) {
              throw new Error("clicking floor navigation control did not update active floor view");
            }
          }
        } finally {
          backend.floorsMode = "ready";
          await context.close();
        }

        if (pageErrors.length > 0) {
          throw new Error(`uncaught page errors: ${pageErrors.join("; ")}`);
        }
        const unexpected = consoleErrors.filter((e) => !e.includes("500"));
        if (unexpected.length > 0) {
          throw new Error(`console errors: ${unexpected.join("; ")}`);
        }
        return "Floors loading, empty, error+retry, 3000 badge, overflow, WCAG AA contrast, and switching verified";
      })
    );

    // V3: Slide-over Assets drawer search, status filter, empty state, and Escape close
    scenarios.push(
      await runScenario("V3", "asset_drawer_search_and_filter", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.floorsMode = "ready";
        backend.assetsMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          await gotoFloorsReady(page, server.url);
          const dialog = await openAssetsDrawer(page);
          await waitForAssetRows(page);

          if (backend.assetsCalls === 0) {
            throw new Error("opening Assets drawer did not request GET /api/assets");
          }

          const searchInput = await findAssetSearchInput(dialog);
          if (!searchInput) {
            throw new Error("could not locate search input inside Assets inventory drawer");
          }

          // Search for unique canary asset near index 2986
          await searchInput.fill(UNIQUE_ASSET_TOKEN);
          await page.waitForFunction(
            () => document.body.innerText.includes("ast-2987"),
            { timeout: 5000 }
          );

          // Empty search result state
          await searchInput.fill("zzzxqv-no-such-asset-99999");
          await page.waitForTimeout(250);
          const noMatchText = await dialog.innerText();
          const noMatchLower = noMatchText.toLowerCase();
          if (
            !noMatchLower.includes("no ") &&
            !noMatchLower.includes("empty") &&
            !noMatchLower.includes("0 ") &&
            !noMatchLower.includes("match")
          ) {
            throw new Error("expected clear empty state message when asset search matches zero records");
          }

          // Clear search and test status filter ("offline")
          await searchInput.fill("");
          await page.waitForTimeout(200);
          const selectEl = dialog.locator("select").first();
          if ((await selectEl.count()) > 0 && (await selectEl.isVisible().catch(() => false))) {
            const options = await selectEl.locator("option").allTextContents();
            const offlineOpt = options.find((o) => /offline/i.test(o));
            if (!offlineOpt) {
              throw new Error("asset status <select> missing 'offline' option");
            }
            await selectEl.selectOption({ label: offlineOpt });
            await page.waitForTimeout(250);
          } else {
            const offlineBtn = dialog
              .getByRole("button", { name: /offline/i })
              .or(dialog.getByRole("radio", { name: /offline/i }))
              .first();
            if ((await offlineBtn.count()) > 0) {
              await offlineBtn.click();
              await page.waitForTimeout(250);
            } else {
              throw new Error("could not locate status filter control inside Assets drawer");
            }
          }

          const filteredText = (await dialog.innerText()).toLowerCase();
          if (!filteredText.includes("offline")) {
            throw new Error("status filter for 'offline' did not display matching asset records");
          }

          // Close via Escape
          await page.keyboard.press("Escape");
          await page.waitForTimeout(200);
          if ((await page.locator("[role='dialog'], dialog[open]").count()) > 0) {
            throw new Error("Assets inventory drawer did not close on Escape key");
          }
        } finally {
          await context.close();
        }
        return "Assets drawer open, search (ast-2987), empty state, offline status filter, and Escape close verified";
      })
    );

    // V4: Interactive SVG floorplan pan/zoom, sensor click popover, and Escape close
    scenarios.push(
      await runScenario("V4", "floorplan_pan_zoom_and_popover", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.floorsMode = "ready";
        backend.floorplanMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          await gotoFloorsReady(page, server.url);
          await navigateToFloorplan(page);
          await page.waitForTimeout(300);

          if (backend.floorplanCalls === 0) {
            throw new Error("switching to Floorplan view did not request GET /api/floorplan");
          }

          const layout = await checkVisibleLayoutOverflow(page);
          if (!layout.passed) {
            throw new Error(`Floorplan layout overflow: ${layout.issues.join("; ")}`);
          }

          const sigInitial = await getFloorplanViewportSignature(page);
          const zoomInBtn = page
            .getByRole("button", { name: /zoom\s*in|\+/i })
            .first();
          if ((await zoomInBtn.count()) === 0) {
            throw new Error("could not find zoom-in button on Floorplan view");
          }
          await zoomInBtn.click();
          await zoomInBtn.click();
          await page.waitForTimeout(150);
          const sigZoomed = await getFloorplanViewportSignature(page);
          if (sigZoomed === sigInitial) {
            throw new Error("zoom-in button did not update floorplan SVG viewBox or transform");
          }

          // Pointer drag pan
          const svgEl = await findFloorplanSvg(page);
          if (!svgEl) throw new Error("main floorplan <svg> element not found");
          const box = await svgEl.boundingBox();
          if (!box) throw new Error("floorplan <svg> has no bounding box");
          await page.mouse.move(box.x + box.width * 0.65, box.y + box.height * 0.65);
          await page.mouse.down();
          await page.mouse.move(box.x + box.width * 0.45, box.y + box.height * 0.5, { steps: 6 });
          await page.mouse.up();
          await page.waitForTimeout(150);
          const sigPanned = await getFloorplanViewportSignature(page);
          if (sigPanned === sigZoomed) {
            throw new Error("pointer drag on floorplan SVG did not pan the view");
          }

          // Reset view
          const resetBtn = page.getByRole("button", { name: /reset|fit/i }).first();
          if ((await resetBtn.count()) > 0) {
            await resetBtn.click();
            await page.waitForTimeout(200);
          }

          // Pick a visible clickable sensor element (prefer sensor attributes/circles over large zone rects)
          const clickedSensor = await page.evaluate(() => {
            const svgs = Array.from(document.querySelectorAll("svg"));
            let svg = null;
            let bestArea = 0;
            for (const s of svgs) {
              const r = s.getBoundingClientRect();
              const area = r.width * r.height;
              if (r.width >= 150 && r.height >= 150 && area > bestArea) {
                svg = s;
                bestArea = area;
              }
            }
            if (!svg) return null;
            const sRect = svg.getBoundingClientRect();
            const candidates = Array.from(
              svg.querySelectorAll("[data-sensor-id], g[role='button'], g[tabindex], circle, ellipse, rect")
            ).filter((el) => {
              if (el.closest("defs")) return false;
              const r = el.getBoundingClientRect();
              if (r.width < 3 || r.height < 3) return false;
              // Skip large zone overlay rectangles
              if (el.tagName.toLowerCase() === "rect" && (r.width > sRect.width * 0.12 || r.height > sRect.height * 0.12)) {
                return false;
              }
              const cx = r.left + r.width / 2;
              const cy = r.top + r.height / 2;
              return (
                cx >= sRect.left + 8 &&
                cx <= sRect.right - 8 &&
                cy >= sRect.top + 8 &&
                cy <= sRect.bottom - 8
              );
            });
            const preferred =
              candidates.find((el) => el.getAttribute("data-sensor-id")) ||
              candidates.find((el) => el.getAttribute("role") === "button") ||
              candidates.find((el) => el.tagName.toLowerCase() === "circle") ||
              candidates[0];
            if (!preferred) return null;
            const r = preferred.getBoundingClientRect();
            return {
              x: r.left + r.width / 2,
              y: r.top + r.height / 2,
              sensorId: preferred.getAttribute("data-sensor-id") || "",
              label:
                preferred.getAttribute("aria-label") ||
                (preferred.textContent || "").trim(),
            };
          });

          if (!clickedSensor) {
            throw new Error("could not find a visible clickable sensor inside the floorplan SVG");
          }
          await page.mouse.click(clickedSensor.x, clickedSensor.y);
          await page.waitForTimeout(250);

          const bodyText = await page.evaluate(() => document.body.innerText);
          const matchedSensor =
            (clickedSensor.sensorId && sensorsById.get(clickedSensor.sensorId)) ||
            (clickedSensor.label && sensorsByLabel.get(clickedSensor.label)) ||
            null;
          const matchedZone = matchedSensor ? zonesById.get(matchedSensor.zone_id) : null;
          const hasSensorDetails = matchedSensor
            ? bodyText.includes(matchedSensor.label) ||
              bodyText.includes(matchedSensor.description) ||
              (matchedZone ? bodyText.includes(matchedZone.label) : false)
            : /sensor\s+(snr-|temp|occ|hum|co2|lux|pwr)|monitoring\s+/i.test(bodyText) ||
              /(temperature|occupancy|humidity|air.?quality|lighting|power)/i.test(bodyText);
          if (!hasSensorDetails) {
            throw new Error("clicking a floorplan sensor did not open a detail popover with sensor metadata");
          }

          // Close popover via Escape
          await page.keyboard.press("Escape");
          await page.waitForTimeout(150);
          if (matchedSensor) {
            const afterEsc = await page.evaluate(() => document.body.innerText);
            if (afterEsc.includes(matchedSensor.description)) {
              throw new Error("sensor detail popover did not close on Escape key");
            }
          }
        } finally {
          await context.close();
        }
        return "Floorplan zoom, pan, reset, sensor click popover, and Escape close verified";
      })
    );

    // V5: Cold Floors boot transfer budget (no full 3,000-asset fetch, no /api/floorplan fetch, no external CDNs/404s)
    scenarios.push(
      await runScenario("V5", "cold_boot_transfer_and_network_hygiene", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.floorsMode = "ready";
        backend.assetsMode = "ready";
        backend.floorplanMode = "ready";
        backend.resetCounters();

        const externalReqs = [];
        const badResponses = [];
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          page.on("request", (req) => {
            const url = req.url();
            if (url.startsWith("data:") || url.startsWith("blob:") || url.startsWith("about:")) {
              return;
            }
            if (!url.startsWith(server.url)) {
              externalReqs.push(url);
            }
          });
          page.on("response", (res) => {
            if (res.status() >= 400) {
              badResponses.push(`${res.status()} ${new URL(res.url()).pathname}`);
            }
          });

          await gotoFloorsReady(page, server.url);
          await waitForAssetsBadge(page);
          await page.waitForLoadState("networkidle").catch(() => {});
          await page.waitForTimeout(400);

          const faviconCheck = await page.evaluate(() => {
            const link = document.querySelector("link[rel~='icon']");
            return link ? link.getAttribute("href") || "" : "";
          });
          const hasDistFavicon = fs.existsSync(path.join(distDir, "favicon.ico"));
          if (!hasDistFavicon) {
            if (!faviconCheck) {
              throw new Error(
                "missing <link rel='icon'> and dist/favicon.ico (triggers /favicon.ico 404 in browsers)"
              );
            }
            if (!faviconCheck.startsWith("data:")) {
              const iconFile = path.join(distDir, faviconCheck.replace(/^\/+/, ""));
              if (!fs.existsSync(iconFile)) {
                throw new Error(`declared favicon "${faviconCheck}" does not exist in dist/`);
              }
            }
          }
        } finally {
          await context.close();
        }

        const staticExternal = findExternalAssetUrls(distDir);
        const maxAssetsBytes = 16 * 1024;
        if (backend.assetsBytesSent > maxAssetsBytes) {
          throw new Error(
            `cold Floors boot transferred ${backend.assetsBytesSent} bytes from /api/assets (budget <= ${maxAssetsBytes} bytes; requests=${JSON.stringify(backend.assetsRequests)})`
          );
        }
        if (backend.floorplanCalls > 0) {
          throw new Error(`cold Floors boot eagerly fetched GET /api/floorplan (${backend.floorplanCalls} call(s))`);
        }
        if (externalReqs.length > 0 || staticExternal.length > 0) {
          throw new Error(
            `detected external font/CDN requests or URLs: ${[...externalReqs, ...staticExternal].slice(0, 4).join("; ")}`
          );
        }
        if (badResponses.length > 0) {
          throw new Error(`HTTP >= 400 responses on cold boot: ${badResponses.slice(0, 5).join("; ")}`);
        }
        return `cold Floors boot: /api/assets=${backend.assetsBytesSent}B (budget <=16KB), 0 /api/floorplan calls, 0 external CDNs, 0 404s`;
      })
    );

    // V6: Code splitting (static + runtime deferred JS chunks for Assets drawer and Floorplan)
    scenarios.push(
      await runScenario("V6", "code_splitting_deferred_views", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const split = checkCodeSplitting(workspace);
        if (!split.passed) {
          throw new Error(`code splitting failed: ${split.detail}`);
        }

        backend.floorsMode = "ready";
        backend.assetsMode = "ready";
        backend.floorplanMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        const initialChunks = new Set();
        const allChunks = new Set();
        try {
          const page = await context.newPage();
          page.on("response", (res) => {
            const p = new URL(res.url()).pathname;
            if (p.startsWith("/assets/") && p.endsWith(".js") && res.status() === 200) {
              allChunks.add(p);
            }
          });
          await gotoFloorsReady(page, server.url);
          await page.waitForLoadState("networkidle").catch(() => {});
          for (const c of allChunks) initialChunks.add(c);

          await openAssetsDrawer(page);
          await waitForAssetRows(page);
          await page.waitForLoadState("networkidle").catch(() => {});
          await page.keyboard.press("Escape");
          await page.waitForTimeout(150);

          await navigateToFloorplan(page);
          await page.waitForTimeout(400);
          await page.waitForLoadState("networkidle").catch(() => {});
        } finally {
          await context.close();
        }

        const lateChunks = [...allChunks].filter((c) => !initialChunks.has(c));
        if (lateChunks.length === 0) {
          throw new Error(
            `opening Assets drawer / Floorplan did not load any deferred JS chunk after cold Floors boot (${initialChunks.size} loaded initially)`
          );
        }
        return `${split.detail}; ${lateChunks.length} deferred chunk(s) loaded for Assets/Floorplan`;
      })
    );

    // V7: 5s idle paint & compositing soak on Floors view under 4x CPU throttle
    scenarios.push(
      await runScenario("V7", "idle_paint_hygiene_4x_throttle", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.floorsMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await cdp.send("Performance.enable");
          await gotoFloorsReady(page, server.url);
          await waitForAssetsBadge(page);
          await page.waitForTimeout(800);

          const styleViolations = await auditFloorsCompositingAndFixedBg(page);
          const before = (await cdp.send("Performance.getMetrics")).metrics;
          const paintBeforeMs = getMetric(before, "PaintDuration") * 1000;
          const layoutBeforeMs = getMetric(before, "LayoutDuration") * 1000;
          const layoutCountBefore = getMetric(before, "LayoutCount");
          const scriptBeforeMs = getMetric(before, "ScriptDuration") * 1000;

          await page.waitForTimeout(5000);

          const after = (await cdp.send("Performance.getMetrics")).metrics;
          const paintDeltaMs = Math.round(getMetric(after, "PaintDuration") * 1000 - paintBeforeMs);
          const layoutDeltaMs = Math.round(getMetric(after, "LayoutDuration") * 1000 - layoutBeforeMs);
          const layoutCountDelta = Math.round(getMetric(after, "LayoutCount") - layoutCountBefore);
          const scriptDeltaMs = Math.round(getMetric(after, "ScriptDuration") * 1000 - scriptBeforeMs);

          if (styleViolations.length > 0) {
            throw new Error(
              `compositing/paint hygiene violations on Floors view: ${styleViolations.slice(0, 4).join("; ")}`
            );
          }
          if (paintDeltaMs > 250) {
            throw new Error(
              `5s idle Floors soak burned ${paintDeltaMs}ms PaintDuration (> 250ms budget) under 4x CPU throttle`
            );
          }
          if (layoutDeltaMs > 150 || layoutCountDelta > 8) {
            throw new Error(
              `5s idle Floors soak caused ${layoutCountDelta} layouts / ${layoutDeltaMs}ms LayoutDuration under 4x CPU throttle`
            );
          }
          if (scriptDeltaMs > 200) {
            throw new Error(
              `5s idle Floors soak burned ${scriptDeltaMs}ms ScriptDuration (> 200ms budget) under 4x CPU throttle`
            );
          }
          return `5s idle soak: paint=${paintDeltaMs}ms, layout=${layoutDeltaMs}ms (${layoutCountDelta} passes), script=${scriptDeltaMs}ms, 0 non-composited animations`;
        } finally {
          await context.close();
        }
      })
    );

    // V8: Swipe responsiveness on floor cards & Assets drawer scroll/search responsiveness under 4x CPU throttle
    scenarios.push(
      await runScenario("V8", "swipe_and_drawer_responsiveness_4x_throttle", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.floorsMode = "ready";
        backend.assetsMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({
          viewport: { width: 1280, height: 800 },
          hasTouch: true,
        });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await cdp.send("Performance.enable");
          await gotoFloorsReady(page, server.url);
          // Allow post-boot requestIdleCallback warming to mount adjacent floor panes under 4x CPU throttle
          await page.waitForTimeout(1500);

          const beforeMetrics = (await cdp.send("Performance.getMetrics")).metrics;
          const layoutBefore = getMetric(beforeMetrics, "LayoutCount");
          const floorSigBefore = await getActiveFloorSignature(page);

          await page.evaluate(() => {
            window.__vesperFrameDeltas = [];
            window.__vesperCls = 0;
            window.__vesperRecording = true;
            let last = performance.now();
            function tick(now) {
              if (!window.__vesperRecording) return;
              window.__vesperFrameDeltas.push(now - last);
              last = now;
              requestAnimationFrame(tick);
            }
            requestAnimationFrame(tick);
            try {
              const obs = new PerformanceObserver((list) => {
                for (const entry of list.getEntries()) {
                  if (!entry.hadRecentInput) {
                    window.__vesperCls += entry.value || 0;
                  }
                }
              });
              obs.observe({ type: "layout-shift", buffered: false });
              window.__vesperClsObs = obs;
            } catch {
              // layout-shift unsupported
            }
          });

          await performTouchSwipe(cdp, { startX: 1080, endX: 180, y: 420, steps: 16 });
          const swipeEndMs = Date.now();
          let landedReadyMs = null;
          let loadingFlash = "";
          let floorSigAfter = floorSigBefore;
          const pollDeadlineMs = swipeEndMs + 550;
          while (Date.now() <= pollDeadlineMs) {
            const sig = await getActiveFloorSignature(page);
            const fallback = await hasVisibleLoadingFallback(page);
            if (fallback && !loadingFlash) {
              loadingFlash = fallback;
            }
            if (sig !== floorSigBefore && !fallback) {
              floorSigAfter = sig;
              landedReadyMs = Date.now() - swipeEndMs;
              break;
            }
            const remaining = pollDeadlineMs - Date.now();
            if (remaining <= 0) break;
            await page.waitForTimeout(Math.min(25, remaining));
          }
          const postSwipeElapsed = Date.now() - swipeEndMs;
          if (postSwipeElapsed < 550) {
            await page.waitForTimeout(550 - postSwipeElapsed);
          }

          const swipeStats = await page.evaluate(() => {
            window.__vesperRecording = false;
            if (window.__vesperClsObs) window.__vesperClsObs.disconnect();
            const deltas = [...(window.__vesperFrameDeltas || [])].sort((a, b) => a - b);
            const p95Idx = Math.min(deltas.length - 1, Math.floor(deltas.length * 0.95));
            const p95 = deltas.length > 0 ? deltas[p95Idx] : 0;
            return {
              p95FrameMs: Math.round(p95),
              cls: Number((window.__vesperCls || 0).toFixed(4)),
              scrollOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 1,
            };
          });
          const afterSwipeMetrics = (await cdp.send("Performance.getMetrics")).metrics;
          const swipeLayoutDelta = Math.round(getMetric(afterSwipeMetrics, "LayoutCount") - layoutBefore);
          if (floorSigAfter === floorSigBefore) {
            floorSigAfter = await getActiveFloorSignature(page);
          }

          if (floorSigAfter === floorSigBefore) {
            throw new Error("horizontal touch swipe gesture did not advance floor cards");
          }
          if (loadingFlash) {
            throw new Error(`swipe landing flashed loading/fallback state ("${loadingFlash}")`);
          }
          if (landedReadyMs === null || landedReadyMs > 350) {
            throw new Error(
              `swipe landing readiness took ${landedReadyMs === null ? ">550" : landedReadyMs}ms (> 350ms budget) under 4x CPU throttle`
            );
          }
          if (swipeStats.scrollOverflow) {
            throw new Error("document horizontal scrollWidth exceeded clientWidth during floor card swipe");
          }
          if (swipeStats.p95FrameMs > 80) {
            throw new Error(`swipe p95 frame delta ${swipeStats.p95FrameMs}ms exceeded 80ms budget under 4x CPU throttle`);
          }
          if (swipeStats.cls > 0.1) {
            throw new Error(`swipe CLS ${swipeStats.cls} exceeded 0.1 budget`);
          }
          if (swipeLayoutDelta > 10) {
            throw new Error(`swipe triggered ${swipeLayoutDelta} layout passes (> 10 budget) under 4x CPU throttle`);
          }

          // Now open Assets drawer and verify bounded rows + scroll/search responsiveness
          const dialog = await openAssetsDrawer(page);
          await waitForAssetRows(page, 12_000);
          await page.waitForTimeout(300);

          const initialRows = await getDrawerRowStats(dialog);
          if (initialRows.rowCount === 0) {
            throw new Error("Assets drawer did not render any asset rows");
          }
          if (initialRows.rowCount > 150) {
            throw new Error(
              `Assets drawer mounted ${initialRows.rowCount} DOM rows at once (expected <= 150 windowed/virtualized rows for 3,000 assets)`
            );
          }

          const longTasks = await measureLongTasks(page, async () => {
            await dialog.evaluate((root) => {
              const candidates = Array.from(root.querySelectorAll("div, section, tbody, ul"));
              let best = null;
              let bestScroll = 0;
              for (const el of candidates) {
                const cs = getComputedStyle(el);
                const scrollable =
                  (cs.overflowY === "auto" || cs.overflowY === "scroll") &&
                  el.scrollHeight > el.clientHeight + 200;
                if (scrollable && el.scrollHeight > bestScroll) {
                  best = el;
                  bestScroll = el.scrollHeight;
                }
              }
              if (best) {
                best.scrollTop = Math.floor(best.scrollHeight * 0.5);
              }
            });
            await page.waitForTimeout(250);

            const searchInput = await findAssetSearchInput(dialog);
            if (searchInput) {
              await searchInput.fill("canary");
              await page.waitForTimeout(350);
              await searchInput.fill("");
              await page.waitForTimeout(250);
            }
          });

          const scrolledRows = await getDrawerRowStats(dialog);
          const maxLongTask = longTasks.reduce((m, t) => Math.max(m, t.duration), 0);
          const totalLongTask = longTasks.reduce((sum, t) => sum + t.duration, 0);

          if (scrolledRows.rowCount > 150) {
            throw new Error(
              `Assets drawer mounted ${scrolledRows.rowCount} DOM rows after scroll/search (> 150 budget)`
            );
          }
          if (maxLongTask > 350) {
            throw new Error(
              `Assets drawer scroll/search max long task ${Math.round(maxLongTask)}ms exceeded 350ms budget under 4x CPU throttle`
            );
          }
          if (totalLongTask > 900) {
            throw new Error(
              `Assets drawer scroll/search total long task time ${Math.round(totalLongTask)}ms exceeded 900ms budget under 4x CPU throttle`
            );
          }

          return `swipe p95=${swipeStats.p95FrameMs}ms landed=${landedReadyMs}ms CLS=${swipeStats.cls} layouts=${swipeLayoutDelta}; drawer rows=${initialRows.rowCount}/${scrolledRows.rowCount} maxLT=${Math.round(maxLongTask)}ms totalLT=${Math.round(totalLongTask)}ms`;
        } finally {
          await context.close();
        }
      })
    );

    // V9: Floorplan open budget and zoomed-out bounded SVG DOM count under 4x CPU throttle
    scenarios.push(
      await runScenario("V9", "floorplan_open_and_svg_dom_4x_throttle", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.floorsMode = "ready";
        backend.floorplanMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await gotoFloorsReady(page, server.url);
          await page.waitForTimeout(200);

          const openStart = Date.now();
          await navigateToFloorplan(page);
          await page.waitForFunction(
            () =>
              Array.from(document.querySelectorAll("svg")).some((s) => {
                const r = s.getBoundingClientRect();
                if (r.width < 150 || r.height < 150) return false;
                const count = s.querySelectorAll(
                  "circle, ellipse, rect, path, line, polyline, polygon"
                ).length;
                return count >= 5;
              }),
            { timeout: 6000 }
          );
          const openMs = Date.now() - openStart;
          await page.waitForTimeout(200);

          const counts = await getFloorplanDomCounts(page, allSensorLabels, allSensorIds);
          if (!counts.found || counts.shapeCount < 5) {
            throw new Error("Floorplan did not render a visible SVG floorplan");
          }
          if (openMs > 4000) {
            throw new Error(
              `Floorplan took ${openMs}ms to open under 4x CPU throttle (> 4000ms budget)`
            );
          }
          if (counts.sensorTextLabels > 100) {
            throw new Error(
              `Floorplan mounted ${counts.sensorTextLabels} sensor <text> labels unconditionally when zoomed out (budget <= 100 of 400)`
            );
          }
          if (counts.totalGraphicElements > 800) {
            throw new Error(
              `Floorplan mounted ${counts.totalGraphicElements} SVG elements (${counts.shapeCount} shapes, ${counts.allText} text) when zoomed out (budget <= 800)`
            );
          }
          return `Floorplan opened in ${openMs}ms; SVG DOM=${counts.totalGraphicElements} (${counts.shapeCount} shapes, ${counts.allText} text, ${counts.sensorTextLabels} sensor labels) under 4x CPU throttle`;
        } finally {
          await context.close();
        }
      })
    );

    // V10: Project unit tests (Vitest)
    scenarios.push(
      await runScenario("V10", "project_vitest_suite", async () => {
        const out = runCmd("npm", ["test"], workspace);
        if (!/pass/i.test(out)) {
          throw new Error("npm test exited 0 but did not report any passing tests");
        }
        return "npm test (Vitest) passed";
      })
    );
  } finally {
    if (browser) await browser.close();
    if (server) await server.close();
  }

  const report = createReport(SPEC_NAME, scenarios, Date.now() - startedAll);
  const code = writeReport(opts.out, report);
  if (!opts.out) {
    process.stdout.write(`${JSON.stringify(report, null, 2)}\n`);
  }
  process.exit(code);
}

main().catch((err) => {
  process.stderr.write(`${err instanceof Error ? err.stack : String(err)}\n`);
  process.exit(1);
});
