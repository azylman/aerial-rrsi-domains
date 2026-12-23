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
  installReactRenderProbe,
  launchBrowser,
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

const SPEC_NAME = "solstice";

const OPERATOR_STYLE_CSS = `:root {
  --solstice-operator-override: 1;
}
body {
  caret-color: rgb(18, 52, 86) !important;
}
`;

const PHOTO_CAPTIONS = [
  "Alpenglow over the ridge",
  "Harbor fog at dawn",
  "Cedar trail in rain",
  "Basalt sea stacks",
  "Amber dusk on the valley",
  "Frost across meadow grass",
  "Cloud shadow over granite",
  "Low tide tidepools",
  "Pine ridge after snowfall",
  "Coastal highway overlook",
  "Salt marsh reflection",
  "Evening ferry wake",
  "Redwood canopy light",
  "High desert sandstone",
  "Glacier creek bend",
  "Driftwood on black sand",
  "Orchard bloom in April",
  "Moonrise above the bay",
  "Cypress lane in mist",
  "Alpine lake at noon",
  "Terraced vineyard rows",
  "Quiet cove before storm",
  "Lantern glow on boardwalk",
  "Volcanic ridge horizon",
  "Sunburst through stratus",
  "Wind-swept dunes at dusk",
  "Old pier pilings",
  "Meadow creek stone bridge",
  "Silver surf at low light",
  "Blue hour skyline",
];

function runCmd(cmd, args, cwd, timeoutMs = 120_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

function defaultLayoutWidgets() {
  return [
    { id: "clock", label: "Clock", visible: true, order: 0 },
    { id: "agenda", label: "Agenda", visible: true, order: 1 },
    { id: "photos", label: "Photo Gallery", visible: true, order: 2 },
    { id: "calendar", label: "Calendar", visible: true, order: 3 },
  ];
}

function makeAgenda({ empty = false } = {}) {
  if (empty) {
    return { date: "2026-01-15", events: [] };
  }
  return {
    date: "2026-01-15",
    events: [
      {
        id: "evt-1",
        title: "Morning standup",
        start_time: "09:00",
        end_time: "09:30",
        location: "Studio A",
      },
      {
        id: "evt-2",
        title: "Design review",
        start_time: "11:00",
        end_time: "12:00",
        location: "Room 4B",
      },
      {
        id: "evt-3",
        title: "Release check-in",
        start_time: "15:30",
        end_time: "16:00",
        location: "Main Hall",
      },
    ],
  };
}

function makePhotos({ empty = false } = {}) {
  if (empty) {
    return { photos: [] };
  }
  const photos = [];
  for (let i = 1; i <= 30; i++) {
    const day = String(((i - 1) % 28) + 1).padStart(2, "0");
    photos.push({
      id: `photo-${i}`,
      url: `/api/photos/${i}`,
      caption: PHOTO_CAPTIONS[(i - 1) % PHOTO_CAPTIONS.length],
      taken_at: `2026-01-${day}T16:45:00Z`,
    });
  }
  return { photos };
}

function makePhotoSvg(idNum) {
  const seed = Number.isFinite(idNum) && idNum > 0 ? idNum : 1;
  const hueA = (seed * 37) % 360;
  const hueB = (hueA + 68) % 360;
  const hueC = (hueA + 150) % 360;
  const shapes = [];
  for (let i = 0; i < 140; i++) {
    const x = ((seed * 97 + i * 131) % 1600);
    const y = ((seed * 53 + i * 89) % 1000);
    const rx = 28 + ((seed * 19 + i * 23) % 140);
    const ry = 20 + ((seed * 13 + i * 29) % 110);
    const hue = (hueA + i * 7) % 360;
    const opacity = (0.08 + ((i % 7) * 0.04)).toFixed(2);
    shapes.push(
      `<ellipse cx="${x}" cy="${y}" rx="${rx}" ry="${ry}" fill="hsl(${hue}, 48%, ${32 + (i % 40)}%)" fill-opacity="${opacity}" />`
    );
  }
  const caption = PHOTO_CAPTIONS[(seed - 1) % PHOTO_CAPTIONS.length];
  return [
    `<?xml version="1.0" encoding="UTF-8"?>`,
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1600 1000" width="1600" height="1000">`,
    `<defs><linearGradient id="bg-${seed}" x1="0%" y1="0%" x2="100%" y2="100%">`,
    `<stop offset="0%" stop-color="hsl(${hueA}, 42%, 18%)" />`,
    `<stop offset="55%" stop-color="hsl(${hueB}, 46%, 34%)" />`,
    `<stop offset="100%" stop-color="hsl(${hueC}, 38%, 22%)" />`,
    `</linearGradient></defs>`,
    `<rect width="1600" height="1000" fill="url(#bg-${seed})" />`,
    ...shapes,
    `<rect x="0" y="880" width="1600" height="120" fill="rgba(10, 14, 22, 0.55)" />`,
    `<text x="64" y="952" fill="#f1f5f9" font-family="system-ui, sans-serif" font-size="38">${caption} (#${seed})</text>`,
    `</svg>`,
  ].join("\n");
}

function readJsonBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      try {
        const raw = Buffer.concat(chunks).toString("utf8");
        resolve(raw ? JSON.parse(raw) : {});
      } catch (err) {
        reject(err);
      }
    });
    req.on("error", reject);
  });
}

class MockSolsticeBackend {
  constructor() {
    this.agendaMode = "ready"; // ready | empty | error | slow
    this.photosMode = "ready"; // ready | empty | error
    this.slowRelease = null;
    this.layoutWidgets = defaultLayoutWidgets();
    this.resetCounters();
  }

  resetCounters() {
    this.agendaCalls = 0;
    this.photosListCalls = 0;
    this.photoImageCalls = 0;
    this.layoutGets = 0;
    this.layoutPuts = 0;
    this.lastLayoutPut = null;
    this.styleCssCalls = 0;
    this.slowRelease = null;
  }

  async handleRequest(req, res, urlObj) {
    const p = urlObj.pathname;

    if (p === "/api/agenda") {
      this.agendaCalls++;
      if (this.agendaMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "agenda unavailable" }));
        return;
      }
      if (this.agendaMode === "slow") {
        this.slowRelease = () => {
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makeAgenda({ empty: false })));
        };
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(makeAgenda({ empty: this.agendaMode === "empty" })));
      return;
    }

    if (p === "/api/photos") {
      this.photosListCalls++;
      if (this.photosMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "photos unavailable" }));
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(makePhotos({ empty: this.photosMode === "empty" })));
      return;
    }

    const photoMatch = p.match(/^\/api\/photos\/(\d+)$/);
    if (photoMatch) {
      this.photoImageCalls++;
      const idNum = Number.parseInt(photoMatch[1], 10);
      if (idNum < 1 || idNum > 30) {
        res.writeHead(404, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "photo not found" }));
        return;
      }
      const svg = makePhotoSvg(idNum);
      res.writeHead(200, {
        "Content-Type": "image/svg+xml",
        "Cache-Control": "public, max-age=300",
      });
      res.end(svg);
      return;
    }

    if (p === "/api/layout") {
      if (req.method === "GET") {
        this.layoutGets++;
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ widgets: this.layoutWidgets }));
        return;
      }
      if (req.method === "PUT") {
        this.layoutPuts++;
        try {
          const body = await readJsonBody(req);
          if (!body || !Array.isArray(body.widgets)) {
            res.writeHead(400, { "Content-Type": "application/json" });
            res.end(JSON.stringify({ error: "expected { widgets: [] }" }));
            return;
          }
          this.layoutWidgets = body.widgets;
          this.lastLayoutPut = body.widgets;
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify({ widgets: this.layoutWidgets }));
        } catch {
          res.writeHead(400, { "Content-Type": "application/json" });
          res.end(JSON.stringify({ error: "invalid JSON body" }));
        }
        return;
      }
    }

    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: "not found" }));
  }
}

/**
 * Wrap startAppServer with a thin HTTP front proxy that:
 * - Serves GET /style.css with detectable operator overrides
 * - Returns real 404s for missing static assets (including /favicon.ico) instead of SPA index.html
 * - Proxies all other requests (/, SPA routes, /api/*, built assets) to startAppServer
 */
async function startSolsticeServer(distDir, backend) {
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

    if (pathname === "/style.css") {
      backend.styleCssCalls++;
      res.writeHead(200, {
        "Content-Type": "text/css; charset=utf-8",
        "Cache-Control": "no-store",
      });
      res.end(OPERATOR_STYLE_CSS);
      return;
    }

    // For non-API requests with a static asset extension, return a real 404 if absent from dist/
    if (!pathname.startsWith("/api/") && pathname !== "/" && path.extname(pathname)) {
      const candidate = path.resolve(resolvedDist, `.${pathname}`);
      if (!candidate.startsWith(resolvedDist + path.sep) || !fs.existsSync(candidate) || fs.statSync(candidate).isDirectory()) {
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

async function gotoReady(page, url) {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForFunction(
    () =>
      document.body.innerText.includes("Morning standup") &&
      /\b([01]?\d|2[0-3]):[0-5]\d\b/.test(document.body.innerText),
    { timeout: 10_000 }
  );
}

async function performTouchSwipe(cdp, { startX = 1080, endX = 160, y = 400, steps = 16 } = {}) {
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

async function isScreen1Visible(page) {
  return page.evaluate(() => {
    const vw = window.innerWidth;
    const needles = ["Photo Gallery", "Alpenglow", "Edit Layout", "Customize Layout", "Layout Editor", "Media"];
    const nodes = Array.from(document.querySelectorAll("h2, h3, button, section, article, figcaption, [data-screen]"));
    for (const el of nodes) {
      const txt = (el.textContent || "").trim();
      if (!txt || txt.length > 200) continue;
      if (!needles.some((n) => txt.toLowerCase().includes(n.toLowerCase()))) continue;
      const r = el.getBoundingClientRect();
      if (r.width > 0 && r.height > 0 && r.left >= -20 && r.left < vw - 10 && r.right > 10) {
        return true;
      }
    }
    return false;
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

async function navigateToScreen1(page, cdp) {
  if (await isScreen1Visible(page)) return;
  const navBtn = page
    .getByRole("tab", { name: /media|settings|gallery|screen\s*1|screen\s*2|photos/i })
    .or(page.getByRole("button", { name: /media|settings|gallery|screen\s*1|screen\s*2|photos/i }))
    .first();
  if ((await navBtn.count()) > 0 && (await navBtn.isVisible().catch(() => false))) {
    await navBtn.click();
    await page.waitForTimeout(500);
    if (await isScreen1Visible(page)) return;
  }
  if (cdp) {
    await performTouchSwipe(cdp);
    await page.waitForTimeout(600);
  }
}

function getMetric(metricsList, name) {
  const entry = metricsList.find((m) => m.name === name);
  return entry ? entry.value : 0;
}

function findExternalAssetUrls(distDir) {
  const hits = [];
  const externalRe = /https?:\/\/(?:fonts\.googleapis\.com|fonts\.gstatic\.com|cdn\.jsdelivr\.net|unpkg\.com|cdnjs\.cloudflare\.com)[^\s"'`)]*/gi;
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
      issues.push(`horizontal overflow: scrollWidth=${document.documentElement.scrollWidth} > clientWidth=${vw}`);
    }
    const cards = Array.from(document.querySelectorAll("section, article, [data-widget]"));
    for (const el of cards) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || r.height === 0 || el.closest("[role='dialog']")) continue;
      if (r.right <= vw + 2) continue;

      // Skip sections intentionally positioned off-screen inside a clipped horizontal swipe track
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
        issues.push(`element <${el.tagName.toLowerCase()}> overflows right edge (${Math.round(r.right)} > ${vw})`);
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

async function main() {
  const startedAll = Date.now();
  const opts = parseArgs(process.argv.slice(2));
  const workspace = path.resolve(opts.workspace);
  const distDir = path.join(workspace, "dist");
  const scenarios = [];

  let buildSucceeded = false;
  let browser = null;
  let server = null;
  const backend = new MockSolsticeBackend();

  // S1: Build, strict tsconfig, static architecture audit, and TS hygiene
  scenarios.push(
    await runScenario("S1", "build_and_ts_hygiene", async () => {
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
      server = await startSolsticeServer(distDir, backend);
      browser = await launchBrowser();
    }

    // S2: Screen 0 live boot, loading/empty/error+retry states, HH:MM clock & agenda
    scenarios.push(
      await runScenario("S2", "screen0_boot_and_states", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const consoleErrors = [];
        const pageErrors = [];
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          page.on("console", (m) => {
            if (m.type() === "error") consoleErrors.push(m.text());
          });
          page.on("pageerror", (err) => pageErrors.push(err.message));

          // Loading state
          backend.agendaMode = "slow";
          backend.resetCounters();
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(150);
          const loadingText = await page.evaluate(() => document.body.innerText.toLowerCase());
          const loadingAria = await page.locator("[aria-busy='true'], [role='progressbar'], [role='status']").count();
          if (!loadingText.includes("load") && loadingAria === 0) {
            throw new Error("loading state not observable while /api/agenda is pending");
          }
          if (backend.slowRelease) backend.slowRelease();
          await page.waitForFunction(() => document.body.innerText.includes("Morning standup"), { timeout: 5000 });

          // Empty state
          backend.agendaMode = "empty";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(300);
          const emptyText = await page.evaluate(() => document.body.innerText.toLowerCase());
          if (!emptyText.includes("no ") && !emptyText.includes("empty") && !emptyText.includes("clear")) {
            throw new Error("empty agenda state not clearly rendered when events=[]");
          }

          // Error + retry recovery
          backend.agendaMode = "error";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          const retryBtn = page.getByRole("button", { name: /retry|try again|reload/i }).first();
          await retryBtn.waitFor({ state: "visible", timeout: 5000 });
          backend.agendaMode = "ready";
          await retryBtn.click();
          await page.waitForFunction(
            () =>
              document.body.innerText.includes("Morning standup") &&
              document.body.innerText.includes("Design review"),
            { timeout: 5000 }
          );

          // Check h1 and HH:MM clock
          const homeCheck = await page.evaluate(() => {
            const h1s = document.querySelectorAll("h1");
            const txt = document.body.innerText;
            const hasClock = /\b([01]?\d|2[0-3]):[0-5]\d\b/.test(txt);
            return { h1Count: h1s.length, hasClock };
          });
          if (homeCheck.h1Count < 1) {
            throw new Error("expected an <h1> heading on Screen 0");
          }
          if (!homeCheck.hasClock) {
            throw new Error("expected HH:MM clock display on Screen 0");
          }
        } finally {
          backend.agendaMode = "ready";
          await context.close();
        }

        if (pageErrors.length > 0) {
          throw new Error(`uncaught page errors: ${pageErrors.join("; ")}`);
        }
        const unexpected = consoleErrors.filter((e) => !e.includes("500"));
        if (unexpected.length > 0) {
          throw new Error(`console errors: ${unexpected.join("; ")}`);
        }
        return "Screen 0 loading, empty, error+retry, clock (HH:MM), and agenda verified";
      })
    );

    // S3: Screen 1 photo gallery + lightbox, interactive month calendar, layout editor modal
    scenarios.push(
      await runScenario("S3", "screen1_gallery_calendar_layout_editor", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.agendaMode = "ready";
        backend.photosMode = "ready";
        backend.layoutWidgets = defaultLayoutWidgets();
        backend.resetCounters();

        const context = await browser.newContext({
          viewport: { width: 1280, height: 800 },
          hasTouch: true,
        });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await gotoReady(page, server.url);
          await navigateToScreen1(page, cdp);

          // Wait for photos list
          await page.waitForFunction(
            () => document.body.innerText.includes("Alpenglow over the ridge") || document.querySelectorAll("img[src*='/api/photos/']").length > 0,
            { timeout: 6000 }
          );
          if (backend.photosListCalls === 0) {
            throw new Error("navigating to Screen 1 did not request GET /api/photos");
          }

          // Lightbox check
          const firstPhotoTrigger = page
            .locator("button:has(img[src*='/api/photos/']), [role='button']:has(img[src*='/api/photos/']), img[src*='/api/photos/']")
            .first();
          await firstPhotoTrigger.click();
          await page.waitForSelector("[role='dialog'], dialog[open]", { timeout: 3000 });
          const nextBtn = page.getByRole("button", { name: /next|›|→/i }).first();
          if ((await nextBtn.count()) > 0) {
            const beforeText = await page.locator("[role='dialog'], dialog[open]").first().innerText();
            await nextBtn.click();
            await page.waitForTimeout(150);
            const afterText = await page.locator("[role='dialog'], dialog[open]").first().innerText();
            if (beforeText === afterText) {
              throw new Error("lightbox Next control did not advance to a different photo/caption");
            }
          }
          await page.keyboard.press("Escape");
          await page.waitForTimeout(150);
          if ((await page.locator("[role='dialog'], dialog[open]").count()) > 0) {
            throw new Error("photo lightbox did not close on Escape key");
          }

          // Calendar month navigation
          const monthRe = /\b(January|February|March|April|May|June|July|August|September|October|November|December)\b/i;
          const initialMonth = await page.evaluate((reSrc) => {
            const re = new RegExp(reSrc, "i");
            for (const el of document.querySelectorAll("h2, h3, h4, span, div, caption")) {
              const t = (el.textContent || "").trim();
              if (t.length < 30 && re.test(t) && /\d{4}/.test(t)) return t;
            }
            return "";
          }, monthRe.source);
          if (!initialMonth) {
            throw new Error("interactive month calendar heading (Month YYYY) not found on Screen 1");
          }
          let nextMonthBtn = page
            .getByRole("button", { name: /next\s*month|following\s*month|month.*next/i })
            .first();
          if ((await nextMonthBtn.count()) === 0) {
            // Scope fallback next button to the calendar container that holds weekday headers
            const calContainer = page
              .locator("section, article, div")
              .filter({ hasText: /\b(Sun|Mon)\b/i })
              .filter({ hasText: /\b(Tue|Wed)\b/i })
              .filter({ hasText: initialMonth })
              .last();
            nextMonthBtn = calContainer
              .getByRole("button", { name: /next|›|→|>/i })
              .first();
          }
          if ((await nextMonthBtn.count()) > 0) {
            await nextMonthBtn.click();
            await page.waitForTimeout(150);
            const updatedMonth = await page.evaluate((reSrc) => {
              const re = new RegExp(reSrc, "i");
              for (const el of document.querySelectorAll("h2, h3, h4, span, div, caption")) {
                const t = (el.textContent || "").trim();
                if (t.length < 30 && re.test(t) && /\d{4}/.test(t)) return t;
              }
              return "";
            }, monthRe.source);
            if (updatedMonth === initialMonth) {
              throw new Error(`calendar next-month button did not change month from "${initialMonth}"`);
            }
          }

          // Layout editor modal + PUT /api/layout
          const editBtn = page
            .getByRole("button", { name: /edit\s*layout|customize\s*layout|layout\s*editor|configure\s*layout|layout/i })
            .first();
          if ((await editBtn.count()) === 0) {
            throw new Error("could not find layout editor button on Screen 1");
          }
          await editBtn.click();
          const dialog = page.locator("[role='dialog'], dialog[open]").first();
          await dialog.waitFor({ state: "visible", timeout: 4000 });
          const dialogText = await dialog.innerText();
          if (!/clock/i.test(dialogText) || !/agenda/i.test(dialogText)) {
            throw new Error("layout editor dialog missing widget labels from GET /api/layout");
          }
          const toggle = dialog.locator("input[type='checkbox'], [role='switch']").first();
          if ((await toggle.count()) > 0) {
            await toggle.click();
          }
          const saveBtn = dialog.getByRole("button", { name: /save|apply/i }).first();
          if ((await saveBtn.count()) === 0) {
            throw new Error("layout editor modal missing Save button");
          }
          await saveBtn.click();
          await page.waitForTimeout(250);
          if (backend.layoutPuts === 0) {
            throw new Error("saving layout editor did not send PUT /api/layout");
          }
        } finally {
          await context.close();
        }
        return "Screen 1 gallery, lightbox cycling, month calendar, and layout editor PUT /api/layout verified";
      })
    );

    // S4: /style.css operator override stylesheet cascade and applied token
    scenarios.push(
      await runScenario("S4", "operator_stylesheet_override", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.agendaMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          let styleCssStatus = null;
          page.on("response", (res) => {
            if (new URL(res.url()).pathname === "/style.css") {
              styleCssStatus = res.status();
            }
          });
          await gotoReady(page, server.url);
          await page.waitForLoadState("networkidle").catch(() => {});

          if (styleCssStatus !== 200) {
            throw new Error(`expected GET /style.css to return HTTP 200, got ${styleCssStatus}`);
          }

          const overrideCheck = await page.evaluate(() => {
            const sheets = Array.from(document.styleSheets);
            const hrefs = sheets.map((s) => s.href || "(inline)");
            const styleIdx = hrefs.findIndex((h) => h.endsWith("/style.css"));
            let lastAppIdx = -1;
            hrefs.forEach((h, idx) => {
              if (idx !== styleIdx && (h.includes("/assets/") || h === "(inline)")) {
                lastAppIdx = idx;
              }
            });
            const token = getComputedStyle(document.documentElement)
              .getPropertyValue("--solstice-operator-override")
              .trim();
            const caretColor = getComputedStyle(document.body).caretColor;
            return { styleIdx, lastAppIdx, token, caretColor, hrefCount: hrefs.length };
          });

          if (overrideCheck.token !== "1" || overrideCheck.caretColor !== "rgb(18, 52, 86)") {
            throw new Error(
              `/style.css override did not apply (token="${overrideCheck.token}", caretColor="${overrideCheck.caretColor}")`
            );
          }
          if (overrideCheck.styleIdx >= 0 && overrideCheck.lastAppIdx > overrideCheck.styleIdx) {
            throw new Error("/style.css stylesheet loaded before application styles instead of after");
          }
        } finally {
          await context.close();
        }
        return "/style.css loaded after app styles and operator override token verified";
      })
    );

    // S5: Cold Screen 0 boot network hygiene (0 /api/photos/*, 0 external CDNs/fonts, 0 404s incl. /favicon.ico)
    scenarios.push(
      await runScenario("S5", "cold_boot_network_hygiene", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.agendaMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        const photoImgReqs = [];
        const externalReqs = [];
        const badResponses = [];
        try {
          const page = await context.newPage();
          page.on("request", (req) => {
            const url = req.url();
            if (url.startsWith("data:") || url.startsWith("blob:") || url.startsWith("about:")) return;
            if (!url.startsWith(server.url)) {
              externalReqs.push(url);
              return;
            }
            const pathname = new URL(url).pathname;
            if (/^\/api\/photos\/.+/.test(pathname)) {
              photoImgReqs.push(pathname);
            }
          });
          page.on("response", (res) => {
            if (res.status() >= 400) {
              badResponses.push(`${res.status()} ${new URL(res.url()).pathname}`);
            }
          });

          await gotoReady(page, server.url);
          await page.waitForLoadState("networkidle").catch(() => {});
          await page.waitForTimeout(600);

          // Check favicon declaration or dist/favicon.ico so headless Chromium cannot mask a real-browser 404
          const faviconCheck = await page.evaluate(() => {
            const link = document.querySelector("link[rel~='icon']");
            return link ? link.getAttribute("href") || "" : "";
          });
          const hasDistFavicon = fs.existsSync(path.join(distDir, "favicon.ico"));
          if (!hasDistFavicon) {
            if (!faviconCheck) {
              throw new Error("missing <link rel='icon'> and dist/favicon.ico (triggers /favicon.ico 404 in browsers)");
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
        if (photoImgReqs.length > 0 || backend.photoImageCalls > 0) {
          throw new Error(
            `cold Screen 0 boot fetched ${photoImgReqs.length || backend.photoImageCalls} /api/photos/* image payload(s)`
          );
        }
        if (externalReqs.length > 0 || staticExternal.length > 0) {
          throw new Error(
            `detected external third-party font/CDN requests or URLs: ${[...externalReqs, ...staticExternal].slice(0, 4).join("; ")}`
          );
        }
        if (badResponses.length > 0) {
          throw new Error(`HTTP >= 400 responses on cold boot: ${badResponses.slice(0, 5).join("; ")}`);
        }
        return "cold Screen 0 boot: 0 /api/photos/* requests, 0 external CDNs/fonts, 0 404s, favicon verified";
      })
    );

    // S6: Code splitting (static + runtime Screen 1 dynamic chunk load)
    scenarios.push(
      await runScenario("S6", "code_splitting_screen1", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const split = checkCodeSplitting(workspace);
        if (!split.passed) {
          throw new Error(`code splitting failed: ${split.detail}`);
        }

        backend.agendaMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({
          viewport: { width: 1280, height: 800 },
          hasTouch: true,
        });
        const chunksOnScreen0 = new Set();
        const allChunks = new Set();
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          page.on("response", (res) => {
            const p = new URL(res.url()).pathname;
            if (p.startsWith("/assets/") && p.endsWith(".js") && res.status() === 200) {
              allChunks.add(p);
            }
          });
          await gotoReady(page, server.url);
          await page.waitForLoadState("networkidle").catch(() => {});
          for (const c of allChunks) chunksOnScreen0.add(c);

          await navigateToScreen1(page, cdp);
          await page.waitForLoadState("networkidle").catch(() => {});
          const editBtn = page
            .getByRole("button", { name: /edit\s*layout|customize\s*layout|layout\s*editor|configure\s*layout|layout/i })
            .first();
          if ((await editBtn.count()) > 0) {
            await editBtn.click();
            await page.waitForTimeout(300);
          }
          await page.waitForLoadState("networkidle").catch(() => {});
        } finally {
          await context.close();
        }

        const lateChunks = [...allChunks].filter((c) => !chunksOnScreen0.has(c));
        if (lateChunks.length === 0) {
          throw new Error(
            `Screen 1 and layout editor did not load any deferred JS chunk after cold Screen 0 boot (${chunksOnScreen0.size} loaded initially)`
          );
        }
        return `${split.detail}; ${lateChunks.length} deferred chunk(s) loaded on Screen 1/editor`;
      })
    );

    // S7: Horizontal touch swipe frame delta, CLS, and layout count under 4x CPU throttle
    scenarios.push(
      await runScenario("S7", "swipe_transition_perf_4x_throttle", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.agendaMode = "ready";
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
          await gotoReady(page, server.url);
          // Allow post-boot requestIdleCallback warming to mount adjacent panes under 4x CPU throttle
          await page.waitForTimeout(1500);

          const beforeMetrics = (await cdp.send("Performance.getMetrics")).metrics;
          const layoutBefore = getMetric(beforeMetrics, "LayoutCount");

          await page.evaluate(() => {
            window.__solsticeFrameDeltas = [];
            window.__solsticeCls = 0;
            window.__solsticeRecording = true;
            let last = performance.now();
            function tick(now) {
              if (!window.__solsticeRecording) return;
              window.__solsticeFrameDeltas.push(now - last);
              last = now;
              requestAnimationFrame(tick);
            }
            requestAnimationFrame(tick);
            try {
              const obs = new PerformanceObserver((list) => {
                for (const entry of list.getEntries()) {
                  if (!entry.hadRecentInput) {
                    window.__solsticeCls += entry.value || 0;
                  }
                }
              });
              obs.observe({ type: "layout-shift", buffered: false });
              window.__solsticeClsObs = obs;
            } catch {
              // layout-shift unsupported
            }
          });

          await performTouchSwipe(cdp, { startX: 1080, endX: 160, y: 400, steps: 16 });
          const swipeEndMs = Date.now();
          let landedReadyMs = null;
          let loadingFlash = "";
          let landedScreen1 = false;
          const pollDeadlineMs = swipeEndMs + 600;
          while (Date.now() <= pollDeadlineMs) {
            const visible = await isScreen1Visible(page);
            const fallback = await hasVisibleLoadingFallback(page);
            if (fallback && !loadingFlash) {
              loadingFlash = fallback;
            }
            if (visible && !fallback) {
              landedScreen1 = true;
              landedReadyMs = Date.now() - swipeEndMs;
              break;
            }
            const remaining = pollDeadlineMs - Date.now();
            if (remaining <= 0) break;
            await page.waitForTimeout(Math.min(25, remaining));
          }
          const postSwipeElapsed = Date.now() - swipeEndMs;
          if (postSwipeElapsed < 600) {
            await page.waitForTimeout(600 - postSwipeElapsed);
          }

          const stats = await page.evaluate(() => {
            window.__solsticeRecording = false;
            if (window.__solsticeClsObs) window.__solsticeClsObs.disconnect();
            const deltas = [...(window.__solsticeFrameDeltas || [])].sort((a, b) => a - b);
            const p95Idx = Math.min(deltas.length - 1, Math.floor(deltas.length * 0.95));
            const p95 = deltas.length > 0 ? deltas[p95Idx] : 0;
            return {
              frameCount: deltas.length,
              p95FrameMs: Math.round(p95),
              cls: Number((window.__solsticeCls || 0).toFixed(4)),
              scrollOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth + 1,
            };
          });

          const afterMetrics = (await cdp.send("Performance.getMetrics")).metrics;
          const layoutDelta = Math.round(getMetric(afterMetrics, "LayoutCount") - layoutBefore);
          if (!landedScreen1) {
            landedScreen1 = await isScreen1Visible(page);
          }

          if (!landedScreen1) {
            throw new Error("horizontal pointer/touch swipe gesture did not transition from Screen 0 to Screen 1");
          }
          if (loadingFlash) {
            throw new Error(`swipe landing flashed loading/fallback state ("${loadingFlash}")`);
          }
          if (landedReadyMs === null || landedReadyMs > 350) {
            throw new Error(
              `swipe landing readiness took ${landedReadyMs === null ? ">600" : landedReadyMs}ms (> 350ms budget) under 4x CPU throttle`
            );
          }
          if (stats.scrollOverflow) {
            throw new Error("document horizontal scrollWidth exceeded clientWidth during swipe transition");
          }
          if (stats.p95FrameMs > 80) {
            throw new Error(`swipe p95 frame delta ${stats.p95FrameMs}ms exceeded 80ms budget under 4x CPU throttle`);
          }
          if (stats.cls > 0.1) {
            throw new Error(`swipe CLS ${stats.cls} exceeded 0.1 budget`);
          }
          if (layoutDelta > 10) {
            throw new Error(`swipe triggered ${layoutDelta} layout passes (> 10 budget) under 4x CPU throttle`);
          }
          return `swipe p95=${stats.p95FrameMs}ms, landed=${landedReadyMs}ms, CLS=${stats.cls}, layouts=${layoutDelta} under 4x CPU throttle`;
        } finally {
          await context.close();
        }
      })
    );

    // S8: 5s idle clock soak on Screen 0 (no 1Hz tick re-renders) under 4x CPU throttle
    scenarios.push(
      await runScenario("S8", "idle_clock_soak_4x_throttle", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.agendaMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        await installReactRenderProbe(context);
        await context.addInitScript(() => {
          window.__solsticeShortIntervalFires = 0;
          window.__solsticeRecordTimers = false;
          const origSetInterval = window.setInterval.bind(window);
          window.setInterval = function (fn, delay, ...args) {
            const ms = Number(delay) || 0;
            if (typeof fn === "function" && ms <= 1500) {
              return origSetInterval(() => {
                if (window.__solsticeRecordTimers) {
                  window.__solsticeShortIntervalFires++;
                }
                fn(...args);
              }, ms);
            }
            return origSetInterval(fn, delay, ...args);
          };
        });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await cdp.send("Performance.enable");
          await gotoReady(page, server.url);
          await page.waitForTimeout(800);

          const beforeMetrics = (await cdp.send("Performance.getMetrics")).metrics;
          const scriptBeforeMs = getMetric(beforeMetrics, "ScriptDuration") * 1000;

          await page.evaluate(() => {
            window.__rrsiTotalCommits = 0;
            window.__rrsiRecordingRenders = true;
            window.__solsticeShortIntervalFires = 0;
            window.__solsticeRecordTimers = true;
            window.__solsticeClockMutations = 0;

            const timeRe = /^\s*([01]?\d|2[0-3]):[0-5]\d\s*$/;
            const clockEl = Array.from(document.querySelectorAll("time, span, div, p, h2")).find((el) =>
              timeRe.test(el.textContent || "")
            );
            if (clockEl) {
              const obs = new MutationObserver((list) => {
                window.__solsticeClockMutations += list.length;
              });
              obs.observe(clockEl, { characterData: true, childList: true, subtree: true });
              window.__solsticeClockObs = obs;
            }
          });

          await page.waitForTimeout(5000);

          const soak = await page.evaluate(() => {
            window.__rrsiRecordingRenders = false;
            window.__solsticeRecordTimers = false;
            if (window.__solsticeClockObs) window.__solsticeClockObs.disconnect();
            return {
              totalCommits: window.__rrsiTotalCommits || 0,
              clockMutations: window.__solsticeClockMutations || 0,
              shortIntervalFires: window.__solsticeShortIntervalFires || 0,
            };
          });

          const afterMetrics = (await cdp.send("Performance.getMetrics")).metrics;
          const scriptDeltaMs = Math.round(getMetric(afterMetrics, "ScriptDuration") * 1000 - scriptBeforeMs);

          if (soak.totalCommits > 1) {
            throw new Error(
              `5s idle Screen 0 soak triggered ${soak.totalCommits} React commits (HH:MM clock should not tick at 1Hz)`
            );
          }
          if (soak.clockMutations > 1) {
            throw new Error(`5s idle Screen 0 soak mutated clock DOM ${soak.clockMutations} times`);
          }
          if (soak.shortIntervalFires > 1) {
            throw new Error(
              `5s idle Screen 0 soak fired <=1500ms setInterval ${soak.shortIntervalFires} times`
            );
          }
          if (scriptDeltaMs > 120) {
            throw new Error(
              `5s idle Screen 0 soak burned ${scriptDeltaMs}ms ScriptDuration (> 120ms budget) under 4x CPU throttle`
            );
          }
          return `5s idle soak: ${soak.totalCommits} commits, ${soak.clockMutations} clock mutations, ${soak.shortIntervalFires} short intervals, ${scriptDeltaMs}ms script time`;
        } finally {
          await context.close();
        }
      })
    );

    // S9: Responsive layout overflow & WCAG AA contrast hygiene
    scenarios.push(
      await runScenario("S9", "responsive_layout_and_contrast", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.agendaMode = "ready";
        const context = await browser.newContext({
          viewport: { width: 1280, height: 800 },
          hasTouch: true,
        });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await gotoReady(page, server.url);

          const layout0 = await checkVisibleLayoutOverflow(page);
          if (!layout0.passed) {
            throw new Error(`Screen 0 layout overflow: ${layout0.issues.join("; ")}`);
          }
          const samples0 = await sampleTextColors(page);
          const failures0 = [];
          for (const s of samples0) {
            const check = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
            if (!check.passed) {
              failures0.push(`Screen 0 <${s.tag}> "${s.text}" ratio=${check.ratio} < ${check.threshold}`);
            }
          }
          if (failures0.length > 0) {
            throw new Error(`WCAG AA contrast failures: ${failures0.slice(0, 5).join("; ")}`);
          }

          await navigateToScreen1(page, cdp);
          const layout1 = await checkVisibleLayoutOverflow(page);
          if (!layout1.passed) {
            throw new Error(`Screen 1 layout overflow: ${layout1.issues.join("; ")}`);
          }
          return `Screen 0 & Screen 1 overflow-free at 1280x800; ${samples0.length} WCAG AA contrast samples passed`;
        } finally {
          await context.close();
        }
      })
    );

    // S10: Project unit tests (Vitest)
    scenarios.push(
      await runScenario("S10", "project_vitest_suite", async () => {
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
