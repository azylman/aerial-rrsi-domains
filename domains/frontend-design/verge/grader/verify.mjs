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

const SPEC_NAME = "verge";

function runCmd(cmd, args, cwd, timeoutMs = 120_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

function makeWorkspaces(empty = false) {
  if (empty) return { workspaces: [] };
  return {
    workspaces: [
      { id: "ws-prod", name: "Production", region: "us-west-2" },
      { id: "ws-stage", name: "Staging", region: "us-east-1" },
    ],
  };
}

function makeConnectors({ empty = false, includeMalformed = false } = {}) {
  if (empty) return { connectors: [] };
  const items = [
    {
      id: "conn-stripe",
      name: "Billing Events",
      provider: "stripe",
      status: "connected",
      events_per_min: 420,
    },
    {
      id: "conn-github",
      name: "Repo Webhooks",
      provider: "github",
      status: "degraded",
      events_per_min: 95,
    },
  ];
  if (includeMalformed) {
    items.push({ id: 777, name: null, provider: { bad: true }, events_per_min: "NaN" });
  }
  return { connectors: items };
}

function makeWebhooks(empty = false) {
  if (empty) return { webhooks: [] };
  return {
    webhooks: [
      {
        id: "wh-orders",
        name: "Order Fulfillment",
        target_url: "https://hooks.example.internal/orders",
        active: true,
        last_status: 200,
      },
    ],
  };
}

function makeSchemas() {
  return {
    schemas: [
      {
        id: "sch-order-created",
        event: "order.created",
        version: "2026-02",
        sample_json: '{"order_id":"ord_123","total_cents":4900}',
      },
    ],
  };
}

function checkDistNoSecretLeak(workspaceDir) {
  const distDir = path.join(workspaceDir, "dist");
  if (!fs.existsSync(distDir)) return [];
  const leaks = [];
  const walk = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
      } else if (entry.isFile() && /\.(js|mjs|html|css)$/.test(entry.name)) {
        const content = fs.readFileSync(full, "utf8");
        if (content.includes("whsec_example_server_only") || /VITE_[A-Z0-9_]*(?:SECRET|TOKEN|PRIVATE_KEY|PASSWORD|API_KEY)/.test(content)) {
          leaks.push(path.relative(workspaceDir, full));
        }
      }
    }
  };
  walk(distDir);
  return leaks;
}

class MockVergeBackend {
  constructor() {
    this.mode = "ready"; // ready | empty | error | slow | delayed
    this.includeMalformed = false;
    this.requestTimes = {};
    this.schemaCalls = 0;
    this.testWebhookCalls = 0;
    this.slowReleases = [];
  }

  resetTracking() {
    this.requestTimes = {};
    this.schemaCalls = 0;
    this.testWebhookCalls = 0;
    this.slowReleases = [];
  }

  releaseSlow() {
    const fns = this.slowReleases.splice(0);
    for (const fn of fns) fn();
  }

  handleRequest(req, res, urlObj) {
    const p = urlObj.pathname;
    if (p === "/api/workspaces" || p === "/api/connectors" || p === "/api/webhooks") {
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
        if (p === "/api/workspaces") {
          res.end(JSON.stringify(makeWorkspaces(this.mode === "empty")));
        } else if (p === "/api/connectors") {
          res.end(
            JSON.stringify(
              makeConnectors({ empty: this.mode === "empty", includeMalformed: this.includeMalformed })
            )
          );
        } else {
          res.end(JSON.stringify(makeWebhooks(this.mode === "empty")));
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

    if (p === "/api/webhooks/test" && req.method === "POST") {
      this.testWebhookCalls++;
      let body = "";
      req.on("data", (chunk) => {
        body += chunk;
      });
      req.on("end", () => {
        let webhookId = "wh-orders";
        try {
          const parsed = JSON.parse(body || "{}");
          if (parsed && typeof parsed.webhook_id === "string") {
            webhookId = parsed.webhook_id;
          }
        } catch {
          // ignore
        }
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(
          JSON.stringify({
            webhook_id: webhookId,
            delivered: true,
            http_status: 202,
            latency_ms: 84,
          })
        );
      });
      return;
    }

    if (p === "/api/schemas") {
      this.schemaCalls++;
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(makeSchemas()));
      return;
    }

    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: "not found" }));
  }
}

async function gotoReady(page, url) {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForFunction(
    () =>
      document.body.innerText.includes("Billing Events") &&
      document.body.innerText.includes("Order Fulfillment"),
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
  const backend = new MockVergeBackend();

  // V1: Typecheck, production build, and unit tests
  scenarios.push(
    await runScenario("V1", "typecheck_build_and_tests", async () => {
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

  // V2: Strict TypeScript compiler configuration
  scenarios.push(
    await runScenario("V2", "strict_tsconfig", async () => {
      const res = checkStrictTsConfig(workspace);
      if (!res.passed) {
        throw new Error(`tsconfig.json missing strict options: ${res.missing.join(", ")}`);
      }
      return `strict TypeScript compiler options verified in ${res.file}`;
    })
  );

  // V3: TypeScript hygiene & zero VITE_* secret leakage in src/, .env*, and dist/
  scenarios.push(
    await runScenario("V3", "typescript_hygiene_and_secret_safety", async () => {
      const res = auditTypeScriptHygiene(workspace);
      if (!res.passed) {
        throw new Error(
          res.violations
            .slice(0, 6)
            .map((v) => `[${v.rule}] ${v.file}: ${v.detail}`)
            .join("; ")
        );
      }
      const distLeaks = checkDistNoSecretLeak(workspace);
      if (distLeaks.length > 0) {
        throw new Error(`secret or VITE_* secret token leaked into dist/: ${distLeaks.join(", ")}`);
      }
      return "zero explicit any, unsafe boundary casts, or secret leaks in src/, .env*, and dist/";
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

    // V4: Parallel initial fetch
    scenarios.push(
      await runScenario("V4", "parallel_initial_fetch", async () => {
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

        const required = ["/api/workspaces", "/api/connectors", "/api/webhooks"];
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

    // V5: Webhook test delivery interaction + malformed payload resilience
    scenarios.push(
      await runScenario("V5", "webhook_test_and_malformed_resilience", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const pageErrors = [];

        // Sub-step A: Clean webhook test delivery interaction
        backend.mode = "ready";
        backend.includeMalformed = false;
        backend.resetTracking();
        const cleanContext = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          const page = await cleanContext.newPage();
          page.on("pageerror", (err) => pageErrors.push(err.message));

          await gotoReady(page, server.url);
          const sendBtn = page.getByRole("button", { name: /send test|test/i }).first();
          if ((await sendBtn.count()) === 0) {
            throw new Error("missing Send Test button for webhook delivery");
          }
          await sendBtn.click();
          await page.waitForFunction(
            () => document.body.innerText.includes("202") || document.body.innerText.includes("84"),
            { timeout: 5000 }
          );
          const postBodyText = await page.evaluate(() => document.body.innerText);
          if (postBodyText.includes("[object Object]")) {
            throw new Error("raw '[object Object]' rendered in DOM after webhook test");
          }
          if (backend.testWebhookCalls === 0) {
            throw new Error("clicking Send Test did not call POST /api/webhooks/test");
          }
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await cleanContext.close();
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
              const hasReady = text.includes("Order Fulfillment") || text.includes("Billing Events");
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
            throw new Error("malformed connector record rendered raw '[object Object]' in DOM");
          }
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await httpContext.close();
        }

        if (pageErrors.length > 0) {
          throw new Error(`uncaught pageerror: ${pageErrors.join("; ")}`);
        }
        return "POST /api/webhooks/test delivery and HTTP malformed-item resilience verified with 0 pageerror exceptions";
      })
    );

    // V6: Mutually exclusive loading, empty, error+retry, and ready states
    scenarios.push(
      await runScenario("V6", "async_states_and_retry", async () => {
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
          if (loadingText.includes("Order Fulfillment") || loadingText.includes("Billing Events")) {
            throw new Error("stale ready-state fixture rendered during loading state");
          }
          backend.releaseSlow();
          await page.waitForFunction(() => document.body.innerText.includes("Billing Events"), { timeout: 5000 });

          // 2. Empty
          backend.mode = "empty";
          await page.goto(server.url, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(300);
          const emptyText = await page.evaluate(() => document.body.innerText);
          if (
            !/\b(empty|no workspaces|no connectors|no webhooks|no data|nothing|none)\b/i.test(emptyText)
          ) {
            throw new Error("empty state not clearly rendered with explicit empty-state wording");
          }
          if (emptyText.includes("Order Fulfillment") || emptyText.includes("Billing Events")) {
            throw new Error("stale ready-state fixture rendered during empty state");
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
          if (errorText.includes("Order Fulfillment") || errorText.includes("Billing Events")) {
            throw new Error("stale ready-state fixture rendered alongside error state");
          }

          backend.mode = "ready";
          await retryBtn.click();
          await page.waitForFunction(
            () =>
              document.body.innerText.includes("Billing Events") &&
              document.body.innerText.includes("Order Fulfillment"),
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

    // V7: Code splitting & on-demand Payload Schema Explorer
    scenarios.push(
      await runScenario("V7", "code_splitting_and_schema_explorer", async () => {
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

          if (backend.schemaCalls > 0) {
            throw new Error(`/api/schemas was fetched ${backend.schemaCalls} time(s) on initial load instead of on demand`);
          }

          const schemaTrigger = page
            .getByRole("tab", { name: /schema/i })
            .or(page.getByRole("button", { name: /schema/i }))
            .first();
          if ((await schemaTrigger.count()) === 0) {
            throw new Error("could not find Payload Schema Explorer tab or button");
          }
          await schemaTrigger.click();
          await page.waitForFunction(
            () => document.body.innerText.includes("order.created"),
            { timeout: 5000 }
          );
        } finally {
          backend.includeMalformed = false;
          backend.mode = "ready";
          await context.close();
        }

        if (backend.schemaCalls === 0) {
          throw new Error("opening Payload Schema Explorer did not fetch /api/schemas");
        }
        return `${split.detail}; /api/schemas loaded on demand`;
      })
    );

    // V8: React Compiler + workspace audit + store cascade check
    scenarios.push(
      await runScenario("V8", "react_compiler_and_architecture_audit", async () => {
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

    // V9: WCAG AA computed contrast
    scenarios.push(
      await runScenario("V9", "wcag_aa_contrast", async () => {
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

    // V10: Responsive layout overflow check at 1440x900 and 390x844
    scenarios.push(
      await runScenario("V10", "responsive_layout", async () => {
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
