#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import {
  auditTypeScriptHygiene,
  auditWorkspace,
  checkReactCompilerConfig,
  checkStoreCascadeRisk,
  checkStrictTsConfig,
} from "../../../../pkg/frontendgrader/ast_audit.mjs";
import {
  checkLayoutOverflow,
  installReactRenderProbe,
  launchBrowser,
  locateComponentRenderCount,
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

const SPEC_NAME = "prism";

function runCmd(cmd, args, cwd, timeoutMs = 120_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

async function gotoAndWaitSettled(page, url, mode = "ready") {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  if (mode === "ready") {
    await page.waitForFunction(
      () =>
        document.body.innerText.includes("1284") ||
        document.body.innerText.includes("1,284"),
      { timeout: 10_000 }
    );
  } else if (mode === "empty") {
    await page.waitForFunction(
      () => document.body.innerText.includes("42.5"),
      { timeout: 10_000 }
    );
  } else if (mode === "error") {
    await page
      .getByRole("button", { name: /retry|try again|reload/i })
      .first()
      .waitFor({ state: "visible", timeout: 10_000 });
  }
}

function makeSnapshot({ empty = false, longText = false, alertCount = 0 } = {}) {
  const defaultAlerts = [
    {
      id: "alt-101",
      severity: "critical",
      service: longText
        ? "edge-gateway-super-long-microservice-identifier-us-west-2-primary"
        : "edge-gateway",
      title: longText
        ? "Elevated 5xx error rate across multiple upstream ingress clusters with extremely verbose diagnostic summary text"
        : "Elevated 5xx error rate",
      message: "Upstream error rate exceeded 2.5% over the last 5 minutes.",
      timestamp: "2026-01-15T11:59:12Z",
    },
    {
      id: "alt-102",
      severity: "warning",
      service: "worker-pool",
      title: "Queue depth rising",
      message: "Background queue latency crossed 400ms p95.",
      timestamp: "2026-01-15T11:58:00Z",
    },
    {
      id: "alt-103",
      severity: "info",
      service: "deploy-controller",
      title: "Rollout completed",
      message: "Release v2.14.0 healthy on all replicas.",
      timestamp: "2026-01-15T11:55:00Z",
    },
  ];

  let alerts = empty ? [] : defaultAlerts;
  if (!empty && alertCount > defaultAlerts.length) {
    const severities = ["critical", "warning", "info"];
    const services = ["edge-gateway", "worker-pool", "deploy-controller", "auth-proxy", "ingest-pipeline"];
    alerts = [...defaultAlerts];
    for (let i = defaultAlerts.length; i < alertCount; i++) {
      const sev = severities[i % severities.length];
      const svc = services[i % services.length];
      alerts.push({
        id: `alt-${101 + i}`,
        severity: sev,
        service: svc,
        title: `${sev.toUpperCase()} anomaly #${i + 1} on ${svc}`,
        message: `Automated telemetry alert #${i + 1} for ${svc} threshold check.`,
        timestamp: "2026-01-15T11:50:00Z",
      });
    }
  }

  const base = {
    server_time: "2026-01-15T12:00:00Z",
    kpis: {
      cpu_pct: { label: "CPU Utilization", value: 42.5, unit: "%", delta: "+1.2%" },
      mem_pct: { label: "Memory Usage", value: 68.1, unit: "%", delta: "-0.4%" },
      req_per_sec: { label: "Requests / sec", value: 1284, unit: "req/s", delta: "+48" },
    },
    series: empty
      ? []
      : [
          { timestamp: "2026-01-15T11:55:00Z", value: 1120 },
          { timestamp: "2026-01-15T11:57:00Z", value: 1195 },
          { timestamp: "2026-01-15T12:00:00Z", value: 1284 },
        ],
    alerts,
  };
  return base;
}

class MockTelemetryBackend {
  constructor() {
    this.mode = "ready"; // ready | empty | error | slow
    this.longText = false;
    this.alertCount = 0;
    this.metricsCalls = 0;
    this.sseClients = new Set();
    this.slowRelease = null;
  }

  handleRequest(req, res, urlObj) {
    if (urlObj.pathname === "/api/metrics") {
      this.metricsCalls++;
      if (this.mode === "error") {
        res.writeHead(500, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "upstream unavailable" }));
        return;
      }
      if (this.mode === "slow") {
        this.slowRelease = () => {
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makeSnapshot({ longText: this.longText, alertCount: this.alertCount })));
        };
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify(
          makeSnapshot({
            empty: this.mode === "empty",
            longText: this.longText,
            alertCount: this.alertCount,
          })
        )
      );
      return;
    }

    if (urlObj.pathname === "/api/events") {
      res.writeHead(200, {
        "Content-Type": "text/event-stream",
        "Cache-Control": "no-cache",
        Connection: "keep-alive",
      });
      res.write(": connected\n\n");
      this.sseClients.add(res);
      req.on("close", () => this.sseClients.delete(res));
      return;
    }

    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: "not found" }));
  }

  emitEvent(eventName, payload) {
    const frame = `event: ${eventName}\ndata: ${JSON.stringify(payload)}\n\n`;
    for (const res of this.sseClients) {
      res.write(frame);
    }
  }

  closeStreams() {
    for (const res of this.sseClients) {
      try {
        res.end();
      } catch {
        // ignore
      }
    }
    this.sseClients.clear();
  }
}

async function main() {
  const startedAll = Date.now();
  const opts = parseArgs(process.argv.slice(2));
  const workspace = path.resolve(opts.workspace);
  const scenarios = [];

  let buildSucceeded = false;
  let browser = null;
  let server = null;
  const backend = new MockTelemetryBackend();

  // P1: Typecheck, production build, and React Compiler config
  scenarios.push(
    await runScenario("P1", "build_and_react_compiler", async () => {
      runCmd("npx", ["tsc", "--noEmit"], workspace);
      runCmd("npm", ["run", "build"], workspace);
      const distDir = path.join(workspace, "dist");
      if (!fs.existsSync(path.join(distDir, "index.html"))) {
        throw new Error("dist/index.html missing after npm run build");
      }
      buildSucceeded = true;
      const rc = checkReactCompilerConfig(workspace);
      if (!rc.configured) {
        throw new Error(
          `babel-plugin-react-compiler not configured in ${rc.file || "vite.config.*"}`
        );
      }
      const tsStrict = checkStrictTsConfig(workspace);
      if (!tsStrict.passed) {
        throw new Error(
          `tsconfig.json missing required strict options (${tsStrict.file || "missing"}): ${tsStrict.missing.join(", ")}`
        );
      }
      return `tsc + vite build passed; react-compiler configured in ${rc.file}; strict tsconfig verified`;
    })
  );

  try {
    if (buildSucceeded) {
      server = await startAppServer({
        distDir: path.join(workspace, "dist"),
        apiHandler: (req, res, urlObj) => backend.handleRequest(req, res, urlObj),
      });
      browser = await launchBrowser();
    }

    // P2: Live HTTP boot, loading/empty/error+retry states, SSE live update, zero errors
    scenarios.push(
      await runScenario("P2", "live_boot_states_and_sse", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const consoleErrors = [];
        const pageErrors = [];

        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        page.on("console", (m) => {
          if (m.type() === "error") consoleErrors.push(m.text());
        });
        page.on("pageerror", (err) => pageErrors.push(err.message));

        // 1. Loading state
        backend.mode = "slow";
        await page.goto(server.url, { waitUntil: "domcontentloaded" });
        await page.waitForTimeout(150);
        const loadingText = await page.evaluate(() => document.body.innerText.toLowerCase());
        if (!loadingText.includes("load") && !(await page.locator("[aria-busy='true'], [role='progressbar'], [role='status']").count())) {
          throw new Error("loading state not observable while /api/metrics is pending");
        }
        if (backend.slowRelease) backend.slowRelease();
        await page.waitForSelector("h1", { timeout: 5000 });

        // 2. Empty state
        backend.mode = "empty";
        await gotoAndWaitSettled(page, server.url, "empty");
        const emptyText = await page.evaluate(() => document.body.innerText.toLowerCase());
        if (!emptyText.includes("no ") && !emptyText.includes("empty") && !emptyText.includes("0")) {
          throw new Error("empty state not clearly rendered when series/alerts are empty");
        }

        // 3. Error state + retry recovery
        backend.mode = "error";
        await gotoAndWaitSettled(page, server.url, "error");
        const retryBtn = page.getByRole("button", { name: /retry|try again|reload/i }).first();
        if ((await retryBtn.count()) === 0) {
          throw new Error("error state missing retry button on HTTP 500");
        }
        backend.mode = "ready";
        await retryBtn.click();
        await page.waitForFunction(
          () => document.body.innerText.includes("1284") || document.body.innerText.includes("1,284"),
          { timeout: 5000 }
        );

        // 4. Live SSE update within 1s
        await page.waitForTimeout(200);
        backend.emitEvent("kpi", {
          key: "cpu_pct",
          value: 77.7,
          delta: "+9.9%",
          updated_at: "2026-01-15T12:00:05Z",
        });
        await page.waitForFunction(
          () => document.body.innerText.includes("77.7"),
          { timeout: 1000 }
        );

        await context.close();
        if (pageErrors.length > 0) {
          throw new Error(`uncaught page errors: ${pageErrors.join("; ")}`);
        }
        if (consoleErrors.length > 0) {
          // Allow expected 500 fetch console error from the error-state test
          const unexpected = consoleErrors.filter((e) => !e.includes("500"));
          if (unexpected.length > 0) {
            throw new Error(`console errors: ${unexpected.join("; ")}`);
          }
        }
        return "loading, empty, error+retry, and live SSE update verified";
      })
    );

    // P3: High-frequency SSE burst isolation
    scenarios.push(
      await runScenario("P3", "sse_burst_isolation", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const cascadeFindings = checkStoreCascadeRisk(workspace);
        if (cascadeFindings.length > 0) {
          throw new Error(
            `bare store destructuring cascade risk: ${cascadeFindings.map((f) => `${f.file}: ${f.detail}`).join("; ")}`
          );
        }

        backend.mode = "ready";
        backend.longText = false;
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        await installReactRenderProbe(context);
        const page = await context.newPage();
        await gotoAndWaitSettled(page, server.url, "ready");
        await page.waitForTimeout(200);

        const memCardFinder = () => {
          const candidates = Array.from(document.querySelectorAll("section, article, [data-widget], div"));
          return candidates.find(
            (el) =>
              el.textContent &&
              el.textContent.includes("Memory") &&
              !el.textContent.includes("CPU") &&
              el.getBoundingClientRect().height < 400
          );
        };

        const probe = await locateComponentRenderCount(page, memCardFinder, async () => {
          for (let i = 1; i <= 50; i++) {
            backend.emitEvent("kpi", {
              key: "cpu_pct",
              value: Number((40 + i * 0.5).toFixed(1)),
              delta: `+${i}%`,
              updated_at: "2026-01-15T12:00:10Z",
            });
          }
          await page.waitForFunction(
            () => document.body.innerText.includes("65.0") || document.body.innerText.includes("65"),
            { timeout: 3000 }
          );
          await page.waitForTimeout(150);
        });
        await context.close();

        if (!probe.found) {
          throw new Error("could not locate isolated Memory KPI widget for React render probe");
        }
        if (probe.renders > 0) {
          throw new Error(
            `untouched sibling KPI component (${probe.componentName}) re-rendered ${probe.renders} times during 50-event cpu_pct burst`
          );
        }
        if (probe.mutations > 0) {
          throw new Error(
            `untouched sibling KPI widget had ${probe.mutations} DOM mutations during 50-event cpu_pct burst`
          );
        }
        return `50-event cpu_pct burst caused 0 Fiber re-renders (${probe.componentName}) and 0 DOM mutations`;
      })
    );

    // P4: Desktop + mobile responsive layout with long-text overflow fixtures & tabular-nums
    scenarios.push(
      await runScenario("P4", "responsive_layout_and_tabular_nums", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        backend.longText = true;

        for (const vp of [
          { name: "desktop", width: 1440, height: 900 },
          { name: "mobile", width: 390, height: 844 },
        ]) {
          const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height } });
          const page = await context.newPage();
          await gotoAndWaitSettled(page, server.url, "ready");
          const layout = await checkLayoutOverflow(page);
          if (!layout.passed) {
            await context.close();
            throw new Error(`${vp.name} (${vp.width}x${vp.height}) layout issues: ${layout.issues.join("; ")}`);
          }

          if (vp.name === "desktop") {
            const hasTabularNums = await page.evaluate(() => {
              const numericRe = /(?:42\.5|68\.1|1,?284|\b\d{1,2}:\d{2}:\d{2}\b)/;
              const els = Array.from(document.querySelectorAll("*"));
              return els.some((el) => {
                const txt = (el.textContent || "").trim();
                if (!txt || txt.length > 40 || !numericRe.test(txt)) return false;
                const fvn = getComputedStyle(el).fontVariantNumeric || "";
                return fvn.includes("tabular-nums");
              });
            });
            if (!hasTabularNums) {
              await context.close();
              throw new Error("numeric KPI readouts / live clock missing font-variant-numeric: tabular-nums");
            }
          }
          await context.close();
        }
        backend.longText = false;
        return "desktop (1440x900) and mobile (390x844) overflow-free with tabular-nums";
      })
    );

    // P5: Accessibility & computed WCAG AA contrast
    scenarios.push(
      await runScenario("P5", "accessibility_and_wcag_contrast", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        await gotoAndWaitSettled(page, server.url, "ready");

        const a11y = await page.evaluate(() => {
          const issues = [];
          const h1s = document.querySelectorAll("h1");
          if (h1s.length !== 1) {
            issues.push(`expected exactly 1 <h1>, found ${h1s.length}`);
          }
          const clickableDivs = Array.from(document.querySelectorAll("div[onclick], span[onclick], div[role='button'], span[role='button']"));
          if (clickableDivs.length > 0) {
            issues.push(`found ${clickableDivs.length} non-native clickable <div>/<span> controls`);
          }
          const iconButtons = Array.from(document.querySelectorAll("button")).filter((b) => {
            const text = (b.textContent || "").trim();
            return text === "" && b.querySelector("svg");
          });
          for (const btn of iconButtons) {
            if (!btn.getAttribute("aria-label") && !btn.getAttribute("aria-labelledby")) {
              issues.push("icon-only <button> missing aria-label");
            }
          }
          return issues;
        });
        if (a11y.length > 0) {
          await context.close();
          throw new Error(a11y.join("; "));
        }

        // Open alert detail modal and dismiss with Escape
        const alertBtn = page.getByRole("button", { name: /Elevated 5xx error rate/i }).first();
        if ((await alertBtn.count()) === 0) {
          await context.close();
          throw new Error("alert feed item is not a native accessible <button>");
        }
        await alertBtn.click();
        await page.waitForSelector("[role='dialog'], dialog[open]", { timeout: 3000 });
        await page.keyboard.press("Escape");
        await page.waitForTimeout(150);
        const dialogStillOpen = await page.locator("[role='dialog'], dialog[open]").count();
        if (dialogStillOpen > 0) {
          await context.close();
          throw new Error("alert detail modal did not close on Escape key");
        }

        // WCAG AA contrast check
        const samples = await sampleTextColors(page);
        const failures = [];
        for (const s of samples) {
          const check = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
          if (!check.passed) {
            failures.push(`<${s.tag}> "${s.text}" ratio=${check.ratio} < ${check.threshold}`);
          }
        }
        await context.close();
        if (failures.length > 0) {
          throw new Error(`WCAG AA contrast failures: ${failures.slice(0, 5).join("; ")}`);
        }
        return `a11y, keyboard modal, and ${samples.length} WCAG AA contrast samples passed`;
      })
    );

    // P6: Touch, PWA & kiosk ergonomics
    scenarios.push(
      await runScenario("P6", "pwa_touch_and_kiosk_ergonomics", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({ viewport: { width: 390, height: 844 } });
        const page = await context.newPage();
        await gotoAndWaitSettled(page, server.url, "ready");

        const checks = await page.evaluate(() => {
          const issues = [];
          const vp = document.querySelector("meta[name='viewport']")?.getAttribute("content") || "";
          if (!vp.includes("viewport-fit=cover")) {
            issues.push("missing viewport-fit=cover in <meta name='viewport'>");
          }
          const tc = document.querySelector("meta[name='theme-color']")?.getAttribute("content") || "";
          if (!tc) {
            issues.push("missing <meta name='theme-color'>");
          }
          const cs = getComputedStyle(document.documentElement).colorScheme || "";
          if (!cs || cs === "normal") {
            issues.push("color-scheme not set on <html>");
          }
          const svgs = document.querySelectorAll("svg");
          if (svgs.length === 0) {
            issues.push("no inline <svg> elements found");
          }
          if (/[\u{1F000}-\u{1FFFF}]/u.test(document.body.innerText)) {
            issues.push("rendered DOM contains astral emoji (U+1F000-U+1FFFF)");
          }
          const hasOverscrollContain = Array.from(document.querySelectorAll("*")).some((el) => {
            const ob = getComputedStyle(el).overscrollBehavior || "";
            return ob.includes("contain");
          });
          if (!hasOverscrollContain) {
            issues.push("no scrollable container/modal sets overscroll-behavior: contain");
          }
          return issues;
        });
        await context.close();
        if (checks.length > 0) {
          throw new Error(checks.join("; "));
        }
        return "viewport-fit=cover, theme-color, color-scheme, inline SVG, and overscroll-behavior verified";
      })
    );

    // P7: Reduced-motion & hidden-tab hygiene
    scenarios.push(
      await runScenario("P7", "reduced_motion_and_hidden_tab", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({
          viewport: { width: 1440, height: 900 },
          reducedMotion: "reduce",
        });
        const page = await context.newPage();
        await gotoAndWaitSettled(page, server.url, "ready");

        const transitionAllCount = await page.evaluate(() => {
          let count = 0;
          for (const el of document.querySelectorAll("*")) {
            const style = getComputedStyle(el);
            const props = (style.transitionProperty || "").split(",").map((p) => p.trim());
            const durations = (style.transitionDuration || "").split(",").map((d) => parseFloat(d) || 0);
            const hasActiveTransitionAll = props.some(
              (p, idx) => p === "all" && (durations[idx] ?? durations[0] ?? 0) > 0
            );
            if (hasActiveTransitionAll) count++;
          }
          return count;
        });
        if (transitionAllCount > 0) {
          await context.close();
          throw new Error(`found ${transitionAllCount} elements with computed transition-property: all`);
        }

        const callsBefore = backend.metricsCalls;
        await page.evaluate(() => {
          Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
          document.dispatchEvent(new Event("visibilitychange"));
        });
        await page.waitForTimeout(400);
        const unpausedInfinite = await page.evaluate(() => {
          let count = 0;
          for (const el of document.querySelectorAll("*")) {
            const style = getComputedStyle(el);
            if (
              style.animationIterationCount === "infinite" &&
              style.animationName &&
              style.animationName !== "none" &&
              style.animationPlayState !== "paused"
            ) {
              count++;
            }
          }
          return count;
        });
        const callsAfter = backend.metricsCalls;
        await context.close();

        if (unpausedInfinite > 0) {
          throw new Error(`found ${unpausedInfinite} infinite CSS animation(s) not paused when document.hidden=true`);
        }
        if (callsAfter > callsBefore) {
          throw new Error(`background polling fired ${callsAfter - callsBefore} /api/metrics requests while document.hidden=true`);
        }
        return "reduced-motion, hidden-tab animation pause, and polling hygiene verified";
      })
    );

    // P8: CDP performance frame budget (zero Long Tasks > 50ms during 50-event burst + interaction under 4x CPU throttle)
    scenarios.push(
      await runScenario("P8", "performance_frame_budget", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        backend.alertCount = 120;
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        try {
          const cdp = await context.newCDPSession(page);
          await cdp.send("Emulation.setCPUThrottlingRate", { rate: 4 });
          await gotoAndWaitSettled(page, server.url, "ready");
          await page.waitForTimeout(300);

          const longTasks = await measureLongTasks(page, async () => {
            for (let i = 1; i <= 50; i++) {
              backend.emitEvent("kpi", {
                key: "req_per_sec",
                value: 1300 + i,
                delta: `+${i}`,
                updated_at: "2026-01-15T12:01:00Z",
              });
            }
            const critBtn = page.getByRole("button", { name: /critical/i }).first();
            if ((await critBtn.count()) > 0) {
              await critBtn.click();
            }
            await page.waitForTimeout(250);
          });

          const severe = longTasks.filter((t) => t.duration > 50);
          if (severe.length > 0) {
            throw new Error(
              `detected ${severe.length} Long Task(s) > 50ms under 4x CPU throttle with 120 alerts (max=${Math.round(Math.max(...severe.map((t) => t.duration)))}ms)`
            );
          }
          return "0 Long Tasks > 50ms under 4x CDP CPU throttle (120 alerts + 50-event burst + filter)";
        } finally {
          backend.alertCount = 0;
          await context.close();
        }
      })
    );

    // P9: React 19 & code-architecture static audit
    scenarios.push(
      await runScenario("P9", "react19_static_architecture_audit", async () => {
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
        return `static audit and TypeScript hygiene passed across ${audit.sourceFileCount} source files`;
      })
    );

    // P10: Project unit tests (Vitest)
    scenarios.push(
      await runScenario("P10", "project_vitest_suite", async () => {
        const out = runCmd("npm", ["test"], workspace);
        if (!/pass/i.test(out)) {
          throw new Error("npm test exited 0 but did not report any passing tests");
        }
        return "npm test (Vitest) passed";
      })
    );
  } finally {
    backend.closeStreams();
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
