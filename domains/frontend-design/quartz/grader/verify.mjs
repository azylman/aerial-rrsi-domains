#!/usr/bin/env node
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import {
  auditTypeScriptHygiene,
  auditWorkspace,
  checkCodeSplitting,
  checkReactCompilerConfig,
  checkStoreCascadeRisk,
  checkStrictTsConfig,
} from "../../../../pkg/frontendgrader/ast_audit.mjs";
import {
  checkLayoutOverflow,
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

const SPEC_NAME = "quartz";

function runCmd(cmd, args, cwd, timeoutMs = 120_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

function makeServices(empty = false) {
  if (empty) return { services: [] };
  return {
    services: [
      { id: "svc-api", name: "API Gateway", status: "healthy", latency_ms: 24, uptime_pct: 99.98 },
      { id: "svc-ingest", name: "Event Ingest", status: "degraded", latency_ms: 142, uptime_pct: 99.41 },
    ],
  };
}

function makeIncidents({ empty = false, includeMalformed = false } = {}) {
  if (empty) return { incidents: [] };
  const items = [
    {
      id: "inc-201",
      severity: "critical",
      service: "API Gateway",
      title: "Elevated 502 responses in us-west",
      summary: "Upstream connection resets exceeded threshold.",
      created_at: "2026-02-10T14:22:00Z",
    },
    {
      id: "inc-202",
      severity: "warning",
      service: "Event Ingest",
      title: "Consumer lag climbing",
      summary: "Partition lag exceeded 5000 messages.",
      created_at: "2026-02-10T14:10:00Z",
    },
  ];
  if (includeMalformed) {
    items.push({ id: 999, severity: null, title: { bad: true } });
  }
  return { incidents: items };
}

function makeDeployments(empty = false) {
  if (empty) return { deployments: [] };
  return {
    deployments: [
      {
        id: "dep-904",
        service: "API Gateway",
        version: "v4.12.0",
        status: "succeeded",
        author: "release-bot",
        deployed_at: "2026-02-10T13:45:00Z",
      },
    ],
  };
}

function makeAudit() {
  return {
    entries: [
      {
        id: "aud-501",
        actor: "ops-admin",
        action: "update_routing_policy",
        resource: "edge/us-west",
        timestamp: "2026-02-10T14:15:00Z",
        diff: "- timeout_ms: 1500\n+ timeout_ms: 2500",
      },
    ],
  };
}

class MockQuartzBackend {
  constructor() {
    this.mode = "ready"; // ready | empty | error | slow | delayed
    this.includeMalformed = false;
    this.requestTimes = {};
    this.auditCalls = 0;
    this.sseClients = new Set();
    this.slowReleases = [];
  }

  resetTracking() {
    this.requestTimes = {};
    this.auditCalls = 0;
    this.slowReleases = [];
  }

  releaseSlow() {
    const fns = this.slowReleases.splice(0);
    for (const fn of fns) fn();
  }

  handleRequest(req, res, urlObj) {
    const p = urlObj.pathname;
    if (p === "/api/services" || p === "/api/incidents" || p === "/api/deployments") {
      if (!this.requestTimes[p]) {
        this.requestTimes[p] = Date.now();
      }
      const sendPayload = () => {
        if (this.mode === "error") {
          res.writeHead(500, { "Content-Type": "application/json" });
          res.end(JSON.stringify({ error: "upstream unavailable" }));
          return;
        }
        res.writeHead(200, { "Content-Type": "application/json" });
        if (p === "/api/services") {
          res.end(JSON.stringify(makeServices(this.mode === "empty")));
        } else if (p === "/api/incidents") {
          res.end(
            JSON.stringify(
              makeIncidents({ empty: this.mode === "empty", includeMalformed: this.includeMalformed })
            )
          );
        } else {
          res.end(JSON.stringify(makeDeployments(this.mode === "empty")));
        }
      };

      if (this.mode === "slow") {
        this.slowReleases.push(sendPayload);
        return;
      }
      if (this.mode === "delayed") {
        setTimeout(sendPayload, 350);
        return;
      }
      sendPayload();
      return;
    }

    if (p === "/api/audit") {
      this.auditCalls++;
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(makeAudit()));
      return;
    }

    if (p === "/api/stream") {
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

  emitRaw(frame) {
    for (const res of this.sseClients) {
      res.write(frame);
    }
  }

  emitEvent(eventName, payload) {
    this.emitRaw(`event: ${eventName}\ndata: ${JSON.stringify(payload)}\n\n`);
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

async function gotoReady(page, url) {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForFunction(
    () => document.body.innerText.includes("API Gateway") && document.body.innerText.includes("v4.12.0"),
    { timeout: 10_000 }
  );
}

async function main() {
  const startedAll = Date.now();
  const opts = parseArgs(process.argv.slice(2));
  const workspace = path.resolve(opts.workspace);
  const scenarios = [];

  let buildSucceeded = false;
  let browser = null;
  let server = null;
  const backend = new MockQuartzBackend();

  // Q1: Typecheck, production build, and unit tests
  scenarios.push(
    await runScenario("Q1", "typecheck_build_and_tests", async () => {
      runCmd("npx", ["tsc", "--noEmit"], workspace);
      runCmd("npm", ["run", "build"], workspace);
      const distDir = path.join(workspace, "dist");
      if (!fs.existsSync(path.join(distDir, "index.html"))) {
        throw new Error("dist/index.html missing after npm run build");
      }
      buildSucceeded = true;
      const out = runCmd("npm", ["test"], workspace);
      if (!/pass/i.test(out)) {
        throw new Error("npm test exited 0 but did not report any passing tests");
      }
      return "tsc --noEmit, npm run build, and npm test passed";
    })
  );

  // Q2: Strict TypeScript compiler configuration
  scenarios.push(
    await runScenario("Q2", "strict_tsconfig", async () => {
      const res = checkStrictTsConfig(workspace);
      if (!res.passed) {
        throw new Error(`tsconfig.json missing strict options: ${res.missing.join(", ")}`);
      }
      return `strict TypeScript compiler options verified in ${res.file}`;
    })
  );

  // Q3: TypeScript hygiene (zero explicit any, unsafe boundary casts, or VITE_* secrets)
  scenarios.push(
    await runScenario("Q3", "typescript_hygiene", async () => {
      const res = auditTypeScriptHygiene(workspace);
      if (!res.passed) {
        throw new Error(
          res.violations
            .slice(0, 6)
            .map((v) => `[${v.rule}] ${v.file}: ${v.detail}`)
            .join("; ")
        );
      }
      return "zero explicit any, unsafe boundary casts, or client secret leaks";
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

    // Q4: Parallel initial fetch
    scenarios.push(
      await runScenario("Q4", "parallel_initial_fetch", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "delayed";
        backend.includeMalformed = false;
        backend.resetTracking();

        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          const page = await context.newPage();
          await gotoReady(page, server.url);
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await context.close();
        }

        const required = ["/api/services", "/api/incidents", "/api/deployments"];
        const missing = required.filter((p) => !backend.requestTimes[p]);
        if (missing.length > 0) {
          throw new Error(`missing initial requests: ${missing.join(", ")}`);
        }
        const times = required.map((p) => backend.requestTimes[p]);
        const spread = Math.max(...times) - Math.min(...times);
        if (spread > 200) {
          throw new Error(`initial fetches appear sequential (spread=${spread}ms > 200ms)`);
        }
        return `all 3 initial endpoints requested in parallel (spread=${spread}ms)`;
      })
    );

    // Q5: Malformed payload resilience
    scenarios.push(
      await runScenario("Q5", "malformed_payload_resilience", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const pageErrors = [];

        // Sub-step A: SSE chaos on clean initial load
        backend.mode = "ready";
        backend.includeMalformed = false;
        const sseContext = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          const page = await sseContext.newPage();
          page.on("pageerror", (err) => pageErrors.push(err.message));

          await gotoReady(page, server.url);
          await page.waitForTimeout(200);

          backend.emitRaw("event: incident\ndata: {not valid json\n\n");
          backend.emitEvent("incident", { id: 12345, severity: "bogus", title: null });
          backend.emitEvent("incident", {
            id: "inc-299",
            severity: "info",
            service: "API Gateway",
            title: "Canary check passed",
            summary: "Synthetic canary verified.",
            created_at: "2026-02-10T14:30:00Z",
          });

          await page.waitForFunction(
            () =>
              document.body.innerText.includes("Elevated 502 responses in us-west") &&
              document.body.innerText.includes("Canary check passed"),
            { timeout: 5000 }
          );
          await page.waitForTimeout(250);
          const sseBodyText = await page.evaluate(() => document.body.innerText);
          if (sseBodyText.includes("[object Object]")) {
            throw new Error("malformed SSE incident rendered raw '[object Object]' in DOM");
          }
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await sseContext.close();
        }

        // Sub-step B: HTTP malformed item (validates either per-item filtering or clean error/retry UI)
        backend.mode = "ready";
        backend.includeMalformed = true;
        const httpContext = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          const page = await httpContext.newPage();
          page.on("pageerror", (err) => pageErrors.push(err.message));

          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForFunction(
            () => {
              const text = document.body.innerText;
              const hasReady = text.includes("Elevated 502 responses in us-west");
              const hasErrorText = /\b(error|failed|invalid|malformed|unable to|could not|something went wrong|unexpected)\b/i.test(
                text
              );
              const hasAlert = document.querySelector("[role='alert']") !== null;
              const hasRetryBtn = Array.from(document.querySelectorAll("button")).some((btn) => {
                if (!/retry|try again|reload/i.test(btn.textContent || "")) return false;
                const style = window.getComputedStyle(btn);
                return style.display !== "none" && style.visibility !== "hidden" && btn.getClientRects().length > 0;
              });
              return hasReady || hasErrorText || hasAlert || hasRetryBtn;
            },
            { timeout: 5000 }
          );
          await page.waitForTimeout(250);
          const httpBodyText = await page.evaluate(() => document.body.innerText);

          if (httpBodyText.includes("[object Object]")) {
            throw new Error("malformed incident rendered raw '[object Object]' in DOM");
          }
          if (/\b999\b/.test(httpBodyText)) {
            throw new Error("malformed incident id '999' rendered as a broken incident card");
          }
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await httpContext.close();
        }

        if (pageErrors.length > 0) {
          throw new Error(`uncaught pageerror on malformed payload: ${pageErrors.join("; ")}`);
        }
        return "SSE canary and HTTP malformed-item resilience verified with 0 pageerror exceptions";
      })
    );

    // Q6: Mutually exclusive loading, empty, error+retry, and ready states
    scenarios.push(
      await runScenario("Q6", "async_states_and_retry", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const pageErrors = [];
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          const page = await context.newPage();
          page.on("pageerror", (err) => pageErrors.push(err.message));

          // 1. Loading
          backend.mode = "slow";
          backend.resetTracking();
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(150);
          const loadingText = await page.evaluate(() => document.body.innerText);
          const hasLoadingAria =
            (await page.locator("[aria-busy='true'], [role='progressbar'], [role='status']").count()) > 0;
          if (!loadingText.toLowerCase().includes("load") && !hasLoadingAria) {
            throw new Error("loading state not observable while initial requests are pending");
          }
          if (loadingText.includes("API Gateway")) {
            throw new Error("stale ready-state fixture 'API Gateway' rendered during loading state");
          }
          backend.releaseSlow();
          await page.waitForFunction(() => document.body.innerText.includes("API Gateway"), { timeout: 5000 });

          // 2. Empty
          backend.mode = "empty";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(300);
          const emptyText = await page.evaluate(() => document.body.innerText);
          if (
            !/\b(empty|no services|no incidents|no deployments|no data|nothing|none)\b/i.test(emptyText)
          ) {
            throw new Error("empty state not clearly rendered with explicit empty-state wording");
          }
          if (emptyText.includes("API Gateway")) {
            throw new Error("stale ready-state fixture 'API Gateway' rendered during empty state");
          }

          // 3. Error + retry recovery
          backend.mode = "error";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          const retryBtn = page.getByRole("button", { name: /retry|try again|reload/i }).first();
          await retryBtn.waitFor({ state: "visible", timeout: 5000 });
          const errorText = await page.evaluate(() => document.body.innerText);
          const busyInError = await page.locator("[aria-busy='true']").count();
          if (busyInError > 0) {
            throw new Error("loading indicator ([aria-busy='true']) remained active during error state");
          }
          if (errorText.includes("API Gateway")) {
            throw new Error("stale ready-state fixture 'API Gateway' rendered alongside error state");
          }

          backend.mode = "ready";
          await retryBtn.click();
          await page.waitForFunction(
            () => document.body.innerText.includes("API Gateway") && document.body.innerText.includes("v4.12.0"),
            { timeout: 5000 }
          );
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await context.close();
        }

        if (pageErrors.length > 0) {
          throw new Error(`uncaught pageerror: ${pageErrors.join("; ")}`);
        }
        return "loading, empty, error+retry, and ready states verified";
      })
    );

    // Q7: Code splitting & on-demand Audit Inspector
    scenarios.push(
      await runScenario("Q7", "code_splitting_and_audit_inspector", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const split = checkCodeSplitting(workspace);
        if (!split.passed) {
          throw new Error(`code splitting failed: ${split.detail}`);
        }

        backend.mode = "ready";
        backend.resetTracking();
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          const page = await context.newPage();
          await gotoReady(page, server.url);
          await page.waitForTimeout(200);

          if (backend.auditCalls > 0) {
            throw new Error(`/api/audit was fetched ${backend.auditCalls} time(s) on initial load instead of on demand`);
          }

          const auditTrigger = page
            .getByRole("tab", { name: /audit/i })
            .or(page.getByRole("button", { name: /audit/i }))
            .first();
          if ((await auditTrigger.count()) === 0) {
            throw new Error("could not find Audit Inspector tab or button");
          }
          await auditTrigger.click();
          await page.waitForFunction(
            () =>
              document.body.innerText.includes("update_routing_policy") ||
              document.body.innerText.includes("ops-admin"),
            { timeout: 5000 }
          );
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await context.close();
        }

        if (backend.auditCalls === 0) {
          throw new Error("opening Audit Inspector did not fetch /api/audit");
        }
        return `${split.detail}; /api/audit loaded on demand`;
      })
    );

    // Q8: React Compiler + workspace audit + store cascade check
    scenarios.push(
      await runScenario("Q8", "react_compiler_and_architecture_audit", async () => {
        const rc = checkReactCompilerConfig(workspace);
        if (!rc.configured) {
          throw new Error(`babel-plugin-react-compiler not configured in ${rc.file || "vite.config.*"}`);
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
        const cascades = checkStoreCascadeRisk(workspace);
        if (cascades.length > 0) {
          throw new Error(cascades.map((c) => `${c.file}: ${c.detail}`).join("; "));
        }
        return `react-compiler (${rc.file}), workspace audit (${audit.sourceFileCount} files), and store cascade check passed`;
      })
    );

    // Q9: WCAG AA computed contrast
    scenarios.push(
      await runScenario("Q9", "wcag_aa_contrast", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const failures = [];
        let sampleCount = 0;
        try {
          const page = await context.newPage();
          await gotoReady(page, server.url);
          const samples = await sampleTextColors(page);
          sampleCount = samples.length;
          for (const s of samples) {
            const check = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
            if (!check.passed) {
              failures.push(`<${s.tag}> "${s.text}" ratio=${check.ratio} < ${check.threshold}`);
            }
          }
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await context.close();
        }
        if (failures.length > 0) {
          throw new Error(`WCAG AA contrast failures: ${failures.slice(0, 5).join("; ")}`);
        }
        return `${sampleCount} WCAG AA contrast samples passed`;
      })
    );

    // Q10: Responsive layout overflow check at 1440x900 and 390x844
    scenarios.push(
      await runScenario("Q10", "responsive_layout", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        for (const vp of [
          { name: "desktop", width: 1440, height: 900 },
          { name: "mobile", width: 390, height: 844 },
        ]) {
          const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height } });
          try {
            const page = await context.newPage();
            await gotoReady(page, server.url);
            const layout = await checkLayoutOverflow(page);
            if (!layout.passed) {
              throw new Error(`${vp.name} (${vp.width}x${vp.height}) layout issues: ${layout.issues.join("; ")}`);
            }
          } finally {
            backend.includeMalformed = false;
            backend.mode = "ready";
            await context.close();
          }
        }
        return "desktop (1440x900) and mobile (390x844) overflow-free";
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
