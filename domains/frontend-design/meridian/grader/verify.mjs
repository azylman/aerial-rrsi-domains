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

const SPEC_NAME = "meridian";

const ARCHIVE_TOTAL = 5000;
const ARCHIVE_CATEGORIES = [
  "deployment",
  "incident",
  "audit",
  "scaling",
  "network",
  "config",
];
const ARCHIVE_SEVERITIES = ["info", "warning", "critical"];
const SERVICE_NAMES = [
  "edge-gateway",
  "auth-service",
  "billing-api",
  "event-ingest",
  "search-indexer",
  "metrics-collector",
  "worker-pool",
  "artifact-store",
  "config-sync",
  "quota-guard",
  "cache-router",
  "trace-collector",
];
const REGIONS = ["us-west-2", "us-east-1", "eu-central-1", "ap-northeast-1"];

const GRAPH_GROUPS = [
  "ingress",
  "api",
  "worker",
  "storage",
  "messaging",
  "observability",
];
const GRAPH_STATUSES = ["healthy", "healthy", "healthy", "healthy", "degraded", "down"];
const EDGE_LABELS = [
  "routes-to",
  "reads-from",
  "writes-to",
  "publishes",
  "subscribes",
  "verifies",
  "proxies",
  "replicates",
  "queries",
  "dispatches",
];
const EDGE_LABEL_SET = new Set(EDGE_LABELS);
const PROTOCOLS = ["http", "grpc", "sql", "nats", "tls"];
const OWNERS = [
  "platform-edge",
  "identity-core",
  "commerce-infra",
  "data-pipeline",
  "search-platform",
  "telemetry-sre",
];

const UNIQUE_ARCHIVE_INDEX = 4986; // 1-based rec-4987
const UNIQUE_ARCHIVE_TOKEN = "canary-beacon-4987";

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

function makeOverview({ empty = false } = {}) {
  if (empty) {
    return { updated_at: "2026-01-15T12:00:00Z", services: [] };
  }
  return {
    updated_at: "2026-01-15T12:00:00Z",
    services: [
      { id: "svc-1", name: "Edge Gateway", region: "us-west-2", status: "healthy", uptime_pct: 99.98, requests_per_min: 42800 },
      { id: "svc-2", name: "Auth Service", region: "us-west-2", status: "healthy", uptime_pct: 99.99, requests_per_min: 18420 },
      { id: "svc-3", name: "Billing API", region: "us-east-1", status: "healthy", uptime_pct: 99.95, requests_per_min: 6150 },
      { id: "svc-4", name: "Event Ingest", region: "us-west-2", status: "degraded", uptime_pct: 98.74, requests_per_min: 31200 },
      { id: "svc-5", name: "Search Indexer", region: "eu-central-1", status: "healthy", uptime_pct: 99.91, requests_per_min: 9380 },
      { id: "svc-6", name: "Metrics Collector", region: "us-east-1", status: "healthy", uptime_pct: 99.97, requests_per_min: 55100 },
      { id: "svc-7", name: "Worker Pool", region: "ap-northeast-1", status: "down", uptime_pct: 94.12, requests_per_min: 410 },
      { id: "svc-8", name: "Artifact Store", region: "eu-central-1", status: "healthy", uptime_pct: 99.99, requests_per_min: 3290 },
    ],
  };
}

let cachedArchiveRecords = null;
function getArchiveRecords() {
  if (cachedArchiveRecords) return cachedArchiveRecords;
  const baseMs = Date.parse("2026-01-15T12:00:00Z");
  const records = new Array(ARCHIVE_TOTAL);
  for (let i = 0; i < ARCHIVE_TOTAL; i++) {
    const idNum = i + 1;
    const id = `rec-${String(idNum).padStart(4, "0")}`;
    const category = ARCHIVE_CATEGORIES[i % ARCHIVE_CATEGORIES.length];
    const severity =
      category === "incident"
        ? i % 3 === 0
          ? "critical"
          : "warning"
        : ARCHIVE_SEVERITIES[i % ARCHIVE_SEVERITIES.length];
    const service = SERVICE_NAMES[i % SERVICE_NAMES.length];
    const region = REGIONS[i % REGIONS.length];
    const timestamp = new Date(baseMs - i * 10_000).toISOString();

    if (i === UNIQUE_ARCHIVE_INDEX) {
      records[i] = {
        id,
        timestamp,
        category: "incident",
        severity: "critical",
        service: "search-indexer",
        summary: `Canary verification alert ${UNIQUE_ARCHIVE_TOKEN} on shard-42`,
        details: `Deterministic archive marker ${UNIQUE_ARCHIVE_TOKEN} observed across ${region} replicas for full-archive filtering.`,
      };
      continue;
    }

    records[i] = {
      id,
      timestamp,
      category,
      severity,
      service,
      summary: `${category} event #${idNum} for ${service} in ${region}`,
      details: `Operational ${category} record ${id} recorded by ${service} in ${region} with severity ${severity}. Revision r${(i % 48) + 1}.${i % 12}.`,
    };
  }
  cachedArchiveRecords = records;
  return records;
}

let cachedGraph = null;
function getGraphData() {
  if (cachedGraph) return cachedGraph;
  const nodeCount = 500;
  const edgeCount = 700;
  const cols = 25;
  const nodes = new Array(nodeCount);
  for (let i = 0; i < nodeCount; i++) {
    const col = i % cols;
    const row = Math.floor(i / cols);
    const jitterX = ((i * 37) % 41) - 20;
    const jitterY = ((i * 29) % 35) - 17;
    const x = i === 0 ? 160 : Math.max(80, Math.min(4720, 160 + col * 184 + jitterX));
    const y = i === 0 ? 160 : Math.max(80, Math.min(3520, 160 + row * 168 + jitterY));
    const id = `node-${String(i + 1).padStart(3, "0")}`;
    const group = GRAPH_GROUPS[i % GRAPH_GROUPS.length];
    const owner = OWNERS[i % OWNERS.length];
    const status = i === 0 ? "healthy" : GRAPH_STATUSES[i % GRAPH_STATUSES.length];
    const baseName = SERVICE_NAMES[i % SERVICE_NAMES.length];
    const label = i === 0 ? "edge-gateway" : `${baseName}-${i + 1}`;
    nodes[i] = {
      id,
      label,
      group,
      status,
      x,
      y,
      owner,
      description:
        i === 0
          ? "Primary public ingress gateway for traffic routing."
          : `Component ${label} in group ${group}, owned by ${owner}.`,
    };
  }

  const edges = [];
  const seenPairs = new Set();
  const addEdge = (srcIdx, dstIdx) => {
    if (srcIdx === dstIdx || edges.length >= edgeCount) return;
    const key = `${srcIdx}->${dstIdx}`;
    if (seenPairs.has(key)) return;
    seenPairs.add(key);
    const idx = edges.length;
    edges.push({
      id: `edge-${String(idx + 1).padStart(3, "0")}`,
      source: nodes[srcIdx].id,
      target: nodes[dstIdx].id,
      label: EDGE_LABELS[idx % EDGE_LABELS.length],
      protocol: PROTOCOLS[idx % PROTOCOLS.length],
    });
  };

  // Connected spine across all nodes
  for (let i = 0; i < nodeCount - 1; i++) {
    addEdge(i, i + 1);
  }
  // Extra vertical neighbor & cross-group links up to 700 edges
  for (let i = 0; i < nodeCount && edges.length < edgeCount; i++) {
    if (i + cols < nodeCount) {
      addEdge(i, i + cols);
    }
  }
  let cursor = 0;
  while (edges.length < edgeCount) {
    const src = (cursor * 7) % nodeCount;
    const dst = (cursor * 13 + 3) % nodeCount;
    addEdge(src, dst);
    cursor++;
  }

  cachedGraph = { nodes, edges };
  return cachedGraph;
}

class MockMeridianBackend {
  constructor() {
    this.overviewMode = "ready"; // ready | empty | error | slow
    this.archiveMode = "ready"; // ready | error
    this.graphMode = "ready"; // ready | error
    this.resetCounters();
  }

  resetCounters() {
    this.overviewCalls = 0;
    this.archiveCalls = 0;
    this.archiveBytesSent = 0;
    this.archiveRequests = [];
    this.graphCalls = 0;
    this.graphBytesSent = 0;
    this.slowRelease = null;
  }

  handleRequest(req, res, urlObj) {
    const p = urlObj.pathname;

    if (p === "/api/overview") {
      this.overviewCalls++;
      if (this.overviewMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json; charset=utf-8" });
        res.end(JSON.stringify({ error: "overview unavailable" }));
        return;
      }
      if (this.overviewMode === "slow") {
        this.slowRelease = () => {
          res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
          res.end(JSON.stringify(makeOverview({ empty: false })));
        };
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
      res.end(JSON.stringify(makeOverview({ empty: this.overviewMode === "empty" })));
      return;
    }

    if (p === "/api/archive") {
      this.archiveCalls++;
      if (this.archiveMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json; charset=utf-8" });
        res.end(JSON.stringify({ error: "archive unavailable" }));
        return;
      }
      const all = getArchiveRecords();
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
      this.archiveBytesSent += byteLen;
      this.archiveRequests.push({
        url: req.url,
        limit: parsedLimit,
        itemCount: items.length,
        bytes: byteLen,
      });
      res.writeHead(200, { "Content-Type": "application/json; charset=utf-8" });
      res.end(payload);
      return;
    }

    if (p === "/api/graph") {
      this.graphCalls++;
      if (this.graphMode === "error") {
        res.writeHead(500, { "Content-Type": "application/json; charset=utf-8" });
        res.end(JSON.stringify({ error: "graph unavailable" }));
        return;
      }
      const payload = JSON.stringify(getGraphData());
      this.graphBytesSent += Buffer.byteLength(payload, "utf8");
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
async function startMeridianServer(distDir, backend) {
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

async function gotoOverviewReady(page, url) {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForFunction(
    () => document.body.innerText.includes("Edge Gateway"),
    { timeout: 10_000 }
  );
}

async function waitForArchiveBadge(page, timeout = 6000) {
  await page.waitForFunction(
    () => /\b5,?000\b/.test(document.body.innerText),
    { timeout }
  );
}

async function navigateToTab(page, tabId) {
  const re = new RegExp(`^\\s*${tabId}\\b|\\b${tabId}\\b`, "i");
  const candidates = [
    page.getByRole("tab", { name: new RegExp(tabId, "i") }).first(),
    page.locator(`a[href="#${tabId}"]`).first(),
    page.locator(`nav button`).filter({ hasText: re }).first(),
    page.getByRole("button", { name: new RegExp(`^${tabId}\\b`, "i") }).first(),
  ];

  for (const loc of candidates) {
    if ((await loc.count()) > 0 && (await loc.isVisible().catch(() => false))) {
      await loc.click();
      await page.waitForTimeout(150);
      return true;
    }
  }

  await page.evaluate((hash) => {
    window.location.hash = `#${hash}`;
  }, tabId);
  await page.waitForTimeout(150);
  return false;
}

async function waitForArchiveRows(page, timeout = 8000) {
  await page.waitForFunction(
    () => /\brec-\d{4}\b/.test(document.body.innerText),
    { timeout }
  );
}

async function getArchiveRowStats(page) {
  return page.evaluate(() => {
    const tbodyRows = document.querySelectorAll("tbody tr");
    const roleRows = Array.from(document.querySelectorAll("[role='row']")).filter(
      (r) => r.querySelector("[role='columnheader'], th") === null
    );
    const dataRows = document.querySelectorAll("[data-record-id], [data-row-id]");

    const recIdRe = /\brec-\d{4}\b/g;
    const bodyMatches = document.body.innerText.match(recIdRe) || [];
    const visibleIds = Array.from(new Set(bodyMatches));

    let rowCount = 0;
    if (tbodyRows.length > 0) {
      rowCount = tbodyRows.length;
    } else if (roleRows.length > 0) {
      rowCount = roleRows.length;
    } else if (dataRows.length > 0) {
      rowCount = dataRows.length;
    } else {
      rowCount = visibleIds.length;
    }

    return { rowCount, visibleIds };
  });
}

async function findArchiveSearchInput(page) {
  const candidates = [
    page.locator("input[type='search']").first(),
    page.getByPlaceholder(/search|filter/i).first(),
    page.getByRole("textbox", { name: /search|filter/i }).first(),
    page.locator("input[type='text']").first(),
  ];
  for (const loc of candidates) {
    if ((await loc.count()) > 0 && (await loc.isVisible().catch(() => false))) {
      return loc;
    }
  }
  return null;
}

async function findGraphSvg(page) {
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

async function getGraphDomCounts(page, edgeLabels) {
  return page.evaluate((labels) => {
    const labelSet = new Set(labels);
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
      return { found: false, shapeCount: 0, edgeTextLabels: 0, allText: 0, totalGraphicElements: 0 };
    }

    const inDefs = (el) => Boolean(el.closest("defs"));
    const shapes = Array.from(
      svg.querySelectorAll("circle, ellipse, rect, path, line, polyline, polygon")
    ).filter((el) => !inDefs(el));
    const texts = Array.from(svg.querySelectorAll("text")).filter((el) => !inDefs(el));
    let edgeTextLabels = 0;
    for (const t of texts) {
      const txt = (t.textContent || "").trim();
      if (labelSet.has(txt)) edgeTextLabels++;
    }
    return {
      found: true,
      shapeCount: shapes.length,
      edgeTextLabels,
      allText: texts.length,
      totalGraphicElements: shapes.length + texts.length,
      viewBox: svg.getAttribute("viewBox") || "",
      transform: svg.querySelector("g")?.getAttribute("transform") || "",
    };
  }, edgeLabels);
}

async function getGraphViewportSignature(page) {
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

async function getGraphEdgeStyleSnapshot(page) {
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
    if (!svg) return [];
    return Array.from(svg.querySelectorAll("line, path"))
      .filter((el) => !el.closest("defs"))
      .slice(0, 120)
      .map((el) => {
        const cs = getComputedStyle(el);
        return [
          cs.stroke,
          cs.strokeOpacity,
          cs.strokeWidth,
          cs.opacity,
          el.getAttribute("class") || "",
          el.getAttribute("data-highlighted") || "",
          el.getAttribute("data-active") || "",
          el.getAttribute("data-selected") || "",
        ].join("|");
      });
  });
}

async function auditOverviewCompositingAndFixedBg(page) {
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

    // 1. Running Web Animations / CSS keyframe animations on #overview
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

    // 2. Computed background-attachment: fixed on visible elements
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
  const backend = new MockMeridianBackend();
  const graphData = getGraphData();
  const nodesById = new Map(graphData.nodes.map((n) => [n.id, n]));
  const nodesByLabel = new Map(graphData.nodes.map((n) => [n.label, n]));

  // M1: Build, strict tsconfig, static architecture audit, and TS hygiene
  scenarios.push(
    await runScenario("M1", "build_and_ts_hygiene", async () => {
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
      server = await startMeridianServer(distDir, backend);
      browser = await launchBrowser();
    }

    // M2: #overview boot, loading/empty/error+retry states, health cards, exact 5000 badge, overflow & WCAG AA contrast
    scenarios.push(
      await runScenario("M2", "overview_boot_states_and_contrast", async () => {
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
          backend.overviewMode = "slow";
          backend.resetCounters();
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(150);
          const loadingText = await page.evaluate(() => document.body.innerText.toLowerCase());
          const loadingAria = await page
            .locator("[aria-busy='true'], [role='progressbar'], [role='status']")
            .count();
          if (!loadingText.includes("load") && loadingAria === 0) {
            throw new Error("loading state not observable while GET /api/overview is pending");
          }
          if (backend.slowRelease) backend.slowRelease();
          await page.waitForFunction(
            () => document.body.innerText.includes("Edge Gateway"),
            { timeout: 5000 }
          );

          // Empty state
          backend.overviewMode = "empty";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(300);
          const emptyText = await page.evaluate(() => document.body.innerText.toLowerCase());
          if (
            !emptyText.includes("no ") &&
            !emptyText.includes("empty") &&
            !emptyText.includes("none")
          ) {
            throw new Error("empty services state not clearly rendered when services=[]");
          }

          // Error + retry recovery
          backend.overviewMode = "error";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          const retryBtn = page
            .getByRole("button", { name: /retry|try again|reload/i })
            .first();
          await retryBtn.waitFor({ state: "visible", timeout: 5000 });
          backend.overviewMode = "ready";
          await retryBtn.click();
          await page.waitForFunction(
            () =>
              document.body.innerText.includes("Edge Gateway") &&
              document.body.innerText.includes("Worker Pool"),
            { timeout: 5000 }
          );
          await waitForArchiveBadge(page);

          const h1Count = await page.locator("h1").count();
          if (h1Count < 1) {
            throw new Error("expected an <h1> heading on #overview");
          }

          const layout = await checkLayoutOverflow(page);
          if (!layout.passed) {
            throw new Error(`#overview layout overflow: ${layout.issues.join("; ")}`);
          }

          const samples = await sampleTextColors(page);
          const failures = [];
          for (const s of samples) {
            const check = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
            if (!check.passed) {
              failures.push(
                `<${s.tag}> "${s.text}" ratio=${check.ratio} < ${check.threshold}`
              );
            }
          }
          if (failures.length > 0) {
            throw new Error(`WCAG AA contrast failures: ${failures.slice(0, 5).join("; ")}`);
          }
        } finally {
          backend.overviewMode = "ready";
          await context.close();
        }

        if (pageErrors.length > 0) {
          throw new Error(`uncaught page errors: ${pageErrors.join("; ")}`);
        }
        const unexpected = consoleErrors.filter((e) => !e.includes("500"));
        if (unexpected.length > 0) {
          throw new Error(`console errors: ${unexpected.join("; ")}`);
        }
        return "#overview states, 8 health cards, exact 5000 badge, overflow & WCAG AA contrast verified";
      })
    );

    // M3: #archive search, category filter, and row selection detail drawer
    scenarios.push(
      await runScenario("M3", "archive_table_filter_and_select", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.overviewMode = "ready";
        backend.archiveMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          await gotoOverviewReady(page, server.url);
          await navigateToTab(page, "archive");
          await waitForArchiveRows(page);

          const hash = await page.evaluate(() => window.location.hash);
          if (hash !== "#archive") {
            throw new Error(`expected URL hash #archive after clicking Archive tab, got "${hash}"`);
          }

          const layout = await checkLayoutOverflow(page);
          if (!layout.passed) {
            throw new Error(`#archive layout overflow: ${layout.issues.join("; ")}`);
          }

          const searchInput = await findArchiveSearchInput(page);
          if (!searchInput) {
            throw new Error("could not locate search input on #archive");
          }

          // Search for unique marker on row 4987
          await searchInput.fill(UNIQUE_ARCHIVE_TOKEN);
          await page.waitForFunction(
            () => document.body.innerText.includes("rec-4987"),
            { timeout: 5000 }
          );

          // Select matching row and verify detail view reveals full details text
          const rowTarget = page.getByText("rec-4987").first();
          await rowTarget.click();
          await page.waitForFunction(
            () =>
              document.body.innerText.includes("Deterministic archive marker") ||
              document.body.innerText.includes("full-archive filtering"),
            { timeout: 4000 }
          );

          // Empty search result state
          await searchInput.fill("zzzxqv-no-such-record-99999");
          await page.waitForTimeout(250);
          const noMatchText = await page.evaluate(() => document.body.innerText.toLowerCase());
          if (
            !noMatchText.includes("no ") &&
            !noMatchText.includes("empty") &&
            !noMatchText.includes("0 ") &&
            !noMatchText.includes("match")
          ) {
            throw new Error("expected clear empty state message when search matches zero records");
          }

          // Clear search and test category filter
          await searchInput.fill("");
          await page.waitForTimeout(200);
          const selectEl = page.locator("select").first();
          if ((await selectEl.count()) > 0 && (await selectEl.isVisible().catch(() => false))) {
            const options = await selectEl.locator("option").allTextContents();
            const incidentOpt = options.find((o) => /incident/i.test(o));
            if (incidentOpt) {
              await selectEl.selectOption({ label: incidentOpt });
              await page.waitForTimeout(250);
            }
          } else {
            const incidentBtn = page
              .getByRole("button", { name: /incident/i })
              .or(page.getByRole("radio", { name: /incident/i }))
              .first();
            if ((await incidentBtn.count()) > 0) {
              await incidentBtn.click();
              await page.waitForTimeout(250);
            } else {
              throw new Error("could not locate category filter control on #archive");
            }
          }

          const filteredText = await page.evaluate(() => document.body.innerText.toLowerCase());
          if (!filteredText.includes("incident")) {
            throw new Error("category filter for 'incident' did not display matching records");
          }
        } finally {
          await context.close();
        }
        return "#archive hash route, search (rec-4987), row detail inspection, empty state, and category filter verified";
      })
    );

    // M4: #graph render, zoom/pan controls, node click-to-inspect drawer, and connected-edge highlight
    scenarios.push(
      await runScenario("M4", "graph_pan_zoom_and_inspect", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.overviewMode = "ready";
        backend.graphMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          await gotoOverviewReady(page, server.url);
          await navigateToTab(page, "graph");
          await page.waitForFunction(
            () => {
              const svgs = Array.from(document.querySelectorAll("svg"));
              return svgs.some((s) => {
                const r = s.getBoundingClientRect();
                return r.width >= 150 && r.height >= 150;
              });
            },
            { timeout: 6000 }
          );
          await page.waitForTimeout(300);

          const hash = await page.evaluate(() => window.location.hash);
          if (hash !== "#graph") {
            throw new Error(`expected URL hash #graph after clicking Graph tab, got "${hash}"`);
          }
          if (backend.graphCalls === 0) {
            throw new Error("navigating to #graph did not request GET /api/graph");
          }

          const layout = await checkLayoutOverflow(page);
          if (!layout.passed) {
            throw new Error(`#graph layout overflow: ${layout.issues.join("; ")}`);
          }

          // Zoom in / reset check
          const sigInitial = await getGraphViewportSignature(page);
          const zoomInBtn = page
            .getByRole("button", { name: /zoom\s*in|\+/i })
            .first();
          if ((await zoomInBtn.count()) === 0) {
            throw new Error("could not find zoom-in button on #graph");
          }
          await zoomInBtn.click();
          await zoomInBtn.click();
          await page.waitForTimeout(150);
          const sigZoomed = await getGraphViewportSignature(page);
          if (sigZoomed === sigInitial) {
            throw new Error("zoom-in button did not update SVG viewBox or transform");
          }

          // Pan check via pointer drag on SVG
          const svgEl = await findGraphSvg(page);
          if (!svgEl) throw new Error("main graph <svg> element not found");
          const box = await svgEl.boundingBox();
          if (!box) throw new Error("graph <svg> has no bounding box");
          await page.mouse.move(box.x + box.width * 0.65, box.y + box.height * 0.65);
          await page.mouse.down();
          await page.mouse.move(box.x + box.width * 0.45, box.y + box.height * 0.5, { steps: 6 });
          await page.mouse.up();
          await page.waitForTimeout(150);
          const sigPanned = await getGraphViewportSignature(page);
          if (sigPanned === sigZoomed) {
            throw new Error("pointer drag on SVG canvas did not pan the graph view");
          }

          // Reset view so initial top-left nodes are visible
          const resetBtn = page.getByRole("button", { name: /reset|fit/i }).first();
          if ((await resetBtn.count()) > 0) {
            await resetBtn.click();
            await page.waitForTimeout(200);
          }

          // Pick a visible clickable node element inside the SVG
          const edgesBefore = await getGraphEdgeStyleSnapshot(page);
          const clickedInfo = await page.evaluate(() => {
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
              svg.querySelectorAll("[data-node-id], g[role='button'], g[tabindex], circle, rect")
            ).filter((el) => {
              if (el.closest("defs")) return false;
              const r = el.getBoundingClientRect();
              if (r.width < 4 || r.height < 4) return false;
              if (r.width > sRect.width * 0.5 || r.height > sRect.height * 0.5) return false;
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
              candidates.find((el) => el.getAttribute("data-node-id")) ||
              candidates.find((el) => el.getAttribute("role") === "button") ||
              candidates[0];
            if (!preferred) return null;
            const r = preferred.getBoundingClientRect();
            return {
              x: r.left + r.width / 2,
              y: r.top + r.height / 2,
              nodeId: preferred.getAttribute("data-node-id") || "",
              label:
                preferred.getAttribute("aria-label") ||
                (preferred.textContent || "").trim(),
            };
          });

          if (!clickedInfo) {
            throw new Error("could not find a visible node inside the SVG graph to inspect");
          }
          await page.mouse.click(clickedInfo.x, clickedInfo.y);
          await page.waitForTimeout(250);

          const drawerText = await page.evaluate(() => document.body.innerText);
          const matchedNode =
            (clickedInfo.nodeId && nodesById.get(clickedInfo.nodeId)) ||
            (clickedInfo.label && nodesByLabel.get(clickedInfo.label)) ||
            null;
          const hasOwner = OWNERS.some((o) => drawerText.includes(o));
          const hasNodeDetails =
            matchedNode
              ? drawerText.includes(matchedNode.owner) ||
                drawerText.includes(matchedNode.description) ||
                drawerText.includes(matchedNode.label)
              : hasOwner || /inbound|outbound|connections/i.test(drawerText);
          if (!hasNodeDetails) {
            throw new Error("clicking a graph node did not open an inspection drawer with node metadata");
          }

          const edgesAfter = await getGraphEdgeStyleSnapshot(page);
          const edgeChanged =
            edgesBefore.length !== edgesAfter.length ||
            edgesBefore.some((v, idx) => v !== edgesAfter[idx]);
          if (!edgeChanged) {
            throw new Error("selecting a graph node did not highlight connected edges");
          }

          // Close via Escape
          await page.keyboard.press("Escape");
          await page.waitForTimeout(150);
        } finally {
          await context.close();
        }
        return "#graph hash route, zoom, pan, node inspection drawer, and connected-edge highlighting verified";
      })
    );

    // M5: Cold #overview boot transfer budget (no 5,000-row archive payload, no /api/graph fetch, no external CDNs/404s)
    scenarios.push(
      await runScenario("M5", "cold_overview_transfer_budget", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.overviewMode = "ready";
        backend.archiveMode = "ready";
        backend.graphMode = "ready";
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

          await gotoOverviewReady(page, server.url);
          await waitForArchiveBadge(page);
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
        const maxArchiveBytes = 16 * 1024;
        if (backend.archiveBytesSent > maxArchiveBytes) {
          throw new Error(
            `cold #overview boot transferred ${backend.archiveBytesSent} bytes from /api/archive (budget <= ${maxArchiveBytes} bytes; requests=${JSON.stringify(backend.archiveRequests)})`
          );
        }
        if (backend.graphCalls > 0) {
          throw new Error(`cold #overview boot eagerly fetched GET /api/graph (${backend.graphCalls} call(s))`);
        }
        if (externalReqs.length > 0 || staticExternal.length > 0) {
          throw new Error(
            `detected external font/CDN requests or URLs: ${[...externalReqs, ...staticExternal].slice(0, 4).join("; ")}`
          );
        }
        if (badResponses.length > 0) {
          throw new Error(`HTTP >= 400 responses on cold boot: ${badResponses.slice(0, 5).join("; ")}`);
        }
        return `cold #overview boot: /api/archive=${backend.archiveBytesSent}B (budget <=16KB), 0 /api/graph calls, 0 external CDNs, 0 404s`;
      })
    );

    // M6: Code splitting (static + deferred JS chunks loaded on #archive and #graph)
    scenarios.push(
      await runScenario("M6", "code_splitting_lazy_tabs", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const split = checkCodeSplitting(workspace);
        if (!split.passed) {
          throw new Error(`code splitting failed: ${split.detail}`);
        }

        backend.overviewMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        const overviewChunks = new Set();
        const allChunks = new Set();
        try {
          const page = await context.newPage();
          page.on("response", (res) => {
            const p = new URL(res.url()).pathname;
            if (p.startsWith("/assets/") && p.endsWith(".js") && res.status() === 200) {
              allChunks.add(p);
            }
          });
          await gotoOverviewReady(page, server.url);
          await page.waitForLoadState("networkidle").catch(() => {});
          for (const c of allChunks) overviewChunks.add(c);

          await navigateToTab(page, "archive");
          await waitForArchiveRows(page);
          await page.waitForLoadState("networkidle").catch(() => {});

          await navigateToTab(page, "graph");
          await page.waitForTimeout(400);
          await page.waitForLoadState("networkidle").catch(() => {});
        } finally {
          await context.close();
        }

        const lateChunks = [...allChunks].filter((c) => !overviewChunks.has(c));
        if (lateChunks.length === 0) {
          throw new Error(
            `switching to #archive/#graph did not load any deferred JS chunk after cold #overview boot (${overviewChunks.size} loaded initially)`
          );
        }
        return `${split.detail}; ${lateChunks.length} deferred chunk(s) loaded on #archive/#graph`;
      })
    );

    // M7: 5s idle soak on #overview under 4x CPU throttle (compositing & paint hygiene)
    scenarios.push(
      await runScenario("M7", "overview_idle_compositing_and_paint_soak", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.overviewMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await cdp.send("Performance.enable");
          await gotoOverviewReady(page, server.url);
          await waitForArchiveBadge(page);
          await page.waitForTimeout(800);

          const styleViolations = await auditOverviewCompositingAndFixedBg(page);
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
              `compositing/paint hygiene violations on #overview: ${styleViolations.slice(0, 4).join("; ")}`
            );
          }
          if (paintDeltaMs > 250) {
            throw new Error(
              `5s idle #overview soak burned ${paintDeltaMs}ms PaintDuration (> 250ms budget) under 4x CPU throttle`
            );
          }
          if (layoutDeltaMs > 150 || layoutCountDelta > 8) {
            throw new Error(
              `5s idle #overview soak caused ${layoutCountDelta} layouts / ${layoutDeltaMs}ms LayoutDuration under 4x CPU throttle`
            );
          }
          if (scriptDeltaMs > 200) {
            throw new Error(
              `5s idle #overview soak burned ${scriptDeltaMs}ms ScriptDuration (> 200ms budget) under 4x CPU throttle`
            );
          }
          return `5s idle soak: paint=${paintDeltaMs}ms, layout=${layoutDeltaMs}ms (${layoutCountDelta} passes), script=${scriptDeltaMs}ms, 0 non-composited animations`;
        } finally {
          await context.close();
        }
      })
    );

    // M8: #archive scroll and search input responsiveness under 4x CPU throttle
    scenarios.push(
      await runScenario("M8", "archive_scroll_and_search_perf_4x_throttle", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.overviewMode = "ready";
        backend.archiveMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await cdp.send("Performance.enable");
          await page.goto(`${server.url}/#archive`, { waitUntil: "domcontentloaded" });
          await waitForArchiveRows(page, 12_000);
          await page.waitForTimeout(300);

          const initial = await getArchiveRowStats(page);
          if (initial.rowCount === 0) {
            throw new Error("#archive did not render any rows");
          }
          if (initial.rowCount > 150) {
            throw new Error(
              `#archive mounted ${initial.rowCount} DOM rows at once (expected <= 150 windowed/virtualized rows for 5,000 records)`
            );
          }

          const longTasks = await measureLongTasks(page, async () => {
            // Scroll the archive list container
            await page.evaluate(() => {
              const findScroller = () => {
                const candidates = Array.from(document.querySelectorAll("div, section, main, tbody"));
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
                return best || document.scrollingElement;
              };
              const scroller = findScroller();
              if (scroller) {
                scroller.scrollTop = Math.floor(scroller.scrollHeight * 0.5);
              }
            });
            await page.waitForTimeout(250);

            const searchInput = await findArchiveSearchInput(page);
            if (searchInput) {
              await searchInput.fill("canary");
              await page.waitForTimeout(350);
              await searchInput.fill("");
              await page.waitForTimeout(250);
            }
          });

          const scrolled = await getArchiveRowStats(page);
          const maxLongTask = longTasks.reduce((m, t) => Math.max(m, t.duration), 0);
          const totalLongTask = longTasks.reduce((sum, t) => sum + t.duration, 0);

          if (scrolled.rowCount > 150) {
            throw new Error(
              `#archive mounted ${scrolled.rowCount} DOM rows after scroll/search (> 150 budget)`
            );
          }
          if (maxLongTask > 350) {
            throw new Error(
              `#archive scroll/search max long task ${Math.round(maxLongTask)}ms exceeded 350ms budget under 4x CPU throttle`
            );
          }
          if (totalLongTask > 900) {
            throw new Error(
              `#archive scroll/search total long task time ${Math.round(totalLongTask)}ms exceeded 900ms budget under 4x CPU throttle`
            );
          }
          return `#archive rows=${initial.rowCount} (scrolled=${scrolled.rowCount}), maxLongTask=${Math.round(maxLongTask)}ms, totalLongTask=${Math.round(totalLongTask)}ms under 4x CPU throttle`;
        } finally {
          await context.close();
        }
      })
    );

    // M9: #graph open budget and zoomed-out viewport-bounded SVG DOM count under 4x CPU throttle
    scenarios.push(
      await runScenario("M9", "graph_open_budget_and_svg_dom_4x_throttle", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.overviewMode = "ready";
        backend.graphMode = "ready";
        backend.resetCounters();
        const context = await browser.newContext({ viewport: { width: 1280, height: 800 } });
        try {
          const page = await context.newPage();
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await gotoOverviewReady(page, server.url);
          await page.waitForTimeout(200);

          const openStart = Date.now();
          await navigateToTab(page, "graph");
          await page.waitForFunction(
            () => {
              const svgs = Array.from(document.querySelectorAll("svg"));
              return svgs.some((s) => {
                const r = s.getBoundingClientRect();
                if (r.width < 150 || r.height < 150) return false;
                const count = s.querySelectorAll(
                  "circle, ellipse, rect, path, line, polyline, polygon"
                ).length;
                return count >= 5;
              });
            },
            { timeout: 6000 }
          );
          const openMs = Date.now() - openStart;
          await page.waitForTimeout(200);

          const counts = await getGraphDomCounts(page, [...EDGE_LABEL_SET]);
          if (!counts.found || counts.shapeCount < 5) {
            throw new Error("#graph did not render a visible SVG dependency graph");
          }
          if (openMs > 4000) {
            throw new Error(
              `#graph took ${openMs}ms to open under 4x CPU throttle (> 4000ms budget)`
            );
          }
          if (counts.edgeTextLabels > 100) {
            throw new Error(
              `#graph mounted ${counts.edgeTextLabels} edge <text> labels unconditionally when zoomed out (budget <= 100 of 700)`
            );
          }
          if (counts.totalGraphicElements > 1000) {
            throw new Error(
              `#graph mounted ${counts.totalGraphicElements} SVG elements (${counts.shapeCount} shapes, ${counts.allText} text) when zoomed out (budget <= 1000)`
            );
          }
          return `#graph opened in ${openMs}ms; SVG DOM=${counts.totalGraphicElements} (${counts.shapeCount} shapes, ${counts.allText} text, ${counts.edgeTextLabels} edge labels) under 4x CPU throttle`;
        } finally {
          await context.close();
        }
      })
    );

    // M10: Project unit tests (Vitest)
    scenarios.push(
      await runScenario("M10", "project_vitest_suite", async () => {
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
