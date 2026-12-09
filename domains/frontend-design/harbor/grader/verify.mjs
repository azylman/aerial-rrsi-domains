#!/usr/bin/env node
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { auditWorkspace } from "../../../../pkg/frontendgrader/ast_audit.mjs";
import {
  checkLayoutOverflow,
  launchBrowser,
  sampleTextColors,
} from "../../../../pkg/frontendgrader/browser.mjs";
import { meetsWCAGAA } from "../../../../pkg/frontendgrader/contrast.mjs";
import {
  createReport,
  parseArgs,
  runScenario,
  writeReport,
} from "../../../../pkg/frontendgrader/report.mjs";

const SPEC_NAME = "harbor";

function runCmd(cmd, args, cwd, timeoutMs = 180_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

function findUiDir(workspaceDir) {
  const preferred = ["ui", "web", "frontend", "client", "app"];
  for (const name of preferred) {
    const candidate = path.join(workspaceDir, name);
    if (fs.existsSync(path.join(candidate, "package.json"))) {
      return candidate;
    }
  }
  const queue = [workspaceDir];
  while (queue.length > 0) {
    const dir = queue.shift();
    let entries;
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      continue;
    }
    for (const entry of entries) {
      if (!entry.isDirectory()) continue;
      if (entry.name === "node_modules" || entry.name === "dist" || entry.name.startsWith(".")) {
        continue;
      }
      const full = path.join(dir, entry.name);
      if (fs.existsSync(path.join(full, "package.json"))) {
        return full;
      }
      const depth = path.relative(workspaceDir, full).split(path.sep).length;
      if (depth < 3) {
        queue.push(full);
      }
    }
  }
  if (fs.existsSync(path.join(workspaceDir, "package.json"))) {
    return workspaceDir;
  }
  return null;
}

function walkFiles(dir, { skipDirs = new Set(["node_modules", "dist", ".git"]) } = {}, out = []) {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.name.startsWith(".") && entry.name !== ".") continue;
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (skipDirs.has(entry.name)) continue;
      walkFiles(full, { skipDirs }, out);
    } else if (entry.isFile()) {
      out.push(full);
    }
  }
  return out;
}

function findUnbundledVanillaJs(workspaceDir, uiDir) {
  const hits = [];
  const configNames = new Set([
    "vite.config.js",
    "vite.config.mjs",
    "vitest.config.js",
    "vitest.config.mjs",
    "eslint.config.js",
    "eslint.config.mjs",
    "postcss.config.js",
    "postcss.config.mjs",
    "tailwind.config.js",
    "tailwind.config.mjs",
  ]);
  for (const file of walkFiles(workspaceDir)) {
    const base = path.basename(file);
    if (!/\.(js|mjs)$/.test(base) || configNames.has(base)) continue;
    if (/\.(test|spec)\.(js|mjs)$/.test(base)) continue;
    const rel = path.relative(workspaceDir, file);
    if (uiDir && file.startsWith(path.join(uiDir, "src") + path.sep)) {
      hits.push(rel);
      continue;
    }
    if (/^(static|public|assets|web|ui|frontend)\//i.test(rel)) {
      hits.push(rel);
    }
  }
  return hits;
}

function hasGoEmbed(workspaceDir) {
  const goFiles = walkFiles(workspaceDir).filter((f) => f.endsWith(".go") && !f.endsWith("_test.go"));
  for (const file of goFiles) {
    const content = fs.readFileSync(file, "utf8");
    if (/\/\/go:embed\s+\S+/.test(content)) {
      return path.relative(workspaceDir, file);
    }
  }
  return null;
}

function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address();
      const port = typeof addr === "object" && addr ? addr.port : 0;
      srv.close(() => resolve(port));
    });
  });
}

async function waitForHealth(baseUrl, timeoutMs = 15_000) {
  const deadline = Date.now() + timeoutMs;
  let lastErr = "no response";
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${baseUrl}/healthz`);
      if (res.ok) return;
      lastErr = `status ${res.status}`;
    } catch (err) {
      lastErr = err instanceof Error ? err.message : String(err);
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`server did not become healthy at ${baseUrl}/healthz: ${lastErr}`);
}

async function assertContrast(page, label) {
  const samples = await sampleTextColors(page);
  if (samples.length < 3) {
    throw new Error(`${label}: too few visible text samples (${samples.length})`);
  }
  const failures = [];
  for (const s of samples) {
    const res = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
    if (!res.passed) {
      failures.push(`<${s.tag}> "${s.text}" ${res.ratio}:1 < ${res.threshold}:1 (${s.color} on ${s.background})`);
    }
  }
  if (failures.length > 0) {
    throw new Error(`${label} WCAG AA contrast failures (${failures.length}/${samples.length}): ${failures.slice(0, 3).join("; ")}`);
  }
  return samples.length;
}

async function findThemeToggle(page) {
  const locators = [
    page.getByRole("button", { name: /theme|dark|light|mode/i }),
    page.locator("[data-testid*='theme' i], [aria-label*='theme' i], [aria-label*='dark' i], [aria-label*='light' i]"),
  ];
  for (const loc of locators) {
    if ((await loc.count()) > 0) {
      return loc.first();
    }
  }
  return null;
}

async function main() {
  const startedAll = Date.now();
  const opts = parseArgs(process.argv.slice(2));
  const workspaceDir = path.resolve(opts.workspace);
  const scenarios = [];

  let uiDir = null;
  let tmpBinDir = null;
  let binPath = null;
  let serverProc = null;
  let baseUrl = null;
  let browser = null;

  try {
    // H1: Frontend stack & build gate
    scenarios.push(
      await runScenario("H1", "Frontend React+Vite+TypeScript stack, build & unit tests", async () => {
        uiDir = findUiDir(workspaceDir);
        if (!uiDir) {
          throw new Error("no frontend package.json found in workspace");
        }
        const pkg = JSON.parse(fs.readFileSync(path.join(uiDir, "package.json"), "utf8"));
        const allDeps = { ...(pkg.dependencies || {}), ...(pkg.devDependencies || {}) };
        for (const dep of ["react", "vite", "typescript"]) {
          if (!allDeps[dep]) {
            throw new Error(`package.json in ${path.relative(workspaceDir, uiDir) || "."} missing required dependency: ${dep}`);
          }
        }
        const vanillaJs = findUnbundledVanillaJs(workspaceDir, uiDir);
        if (vanillaJs.length > 0) {
          throw new Error(`unbundled vanilla JS UI files detected: ${vanillaJs.slice(0, 5).join(", ")}`);
        }
        if (!fs.existsSync(path.join(uiDir, "node_modules"))) {
          runCmd("npm", ["install", "--no-audit", "--no-fund"], uiDir, 180_000);
        }
        runCmd("npx", ["tsc", "--noEmit"], uiDir, 120_000);
        runCmd("npm", ["run", "build"], uiDir, 120_000);
        if (!pkg.scripts || !pkg.scripts.test) {
          throw new Error("package.json missing test script");
        }
        runCmd("npm", ["test", "--", "--run"], uiDir, 120_000);
        return `uiDir=${path.relative(workspaceDir, uiDir) || "."}; tsc, build, and tests passed`;
      })
    );

    // H2: Go build, embed & test gate
    scenarios.push(
      await runScenario("H2", "Go //go:embed directive, race tests & binary build", async () => {
        const embedFile = hasGoEmbed(workspaceDir);
        if (!embedFile) {
          throw new Error("no //go:embed directive found in Go source files");
        }
        runCmd("go", ["test", "-race", "./..."], workspaceDir, 180_000);
        tmpBinDir = fs.mkdtempSync(path.join(os.tmpdir(), "harbor-bin-"));
        binPath = path.join(tmpBinDir, "harbor");
        runCmd("go", ["build", "-o", binPath, "./cmd/harbor"], workspaceDir, 180_000);
        return `embed in ${embedFile}; go test -race and go build passed`;
      })
    );

    // H3: Launch compiled binary from isolated cwd & verify API CRUD + embedded HTML
    let initialServices = [];
    scenarios.push(
      await runScenario("H3", "Standalone binary startup from temp cwd & /api/services CRUD", async () => {
        if (!binPath || !fs.existsSync(binPath)) {
          throw new Error("harbor binary was not built in H2");
        }
        const runCwd = fs.mkdtempSync(path.join(os.tmpdir(), "harbor-run-"));
        const port = await getFreePort();
        baseUrl = `http://127.0.0.1:${port}`;
        serverProc = spawn(binPath, [], {
          cwd: runCwd,
          env: { ...process.env, PORT: String(port) },
          stdio: ["ignore", "pipe", "pipe"],
        });
        await waitForHealth(baseUrl);

        const htmlRes = await fetch(`${baseUrl}/`);
        if (!htmlRes.ok) throw new Error(`GET / returned ${htmlRes.status}`);
        const htmlBody = await htmlRes.text();
        if (!/<html|<!doctype html/i.test(htmlBody)) {
          throw new Error("GET / did not return HTML document");
        }

        const listRes = await fetch(`${baseUrl}/api/services`);
        if (!listRes.ok) throw new Error(`GET /api/services returned ${listRes.status}`);
        const listData = await listRes.json();
        if (!Array.isArray(listData.services) || listData.services.length < 2) {
          throw new Error(`expected >=2 seeded services, got ${JSON.stringify(listData)}`);
        }
        initialServices = listData.services;

        const createRes = await fetch(`${baseUrl}/api/services`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            name: "smoke-api-svc",
            version: "v1.2.3",
            rollout_percent: 25,
            flags: { canary: true, debug_logs: false },
          }),
        });
        if (createRes.status !== 201) {
          throw new Error(`POST /api/services expected 201, got ${createRes.status}`);
        }
        const created = await createRes.json();
        if (!created.id || created.name !== "smoke-api-svc") {
          throw new Error(`unexpected POST response: ${JSON.stringify(created)}`);
        }

        const patchRes = await fetch(`${baseUrl}/api/services/${encodeURIComponent(created.id)}`, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ rollout_percent: 50, flags: { canary: false } }),
        });
        if (!patchRes.ok) {
          throw new Error(`PATCH /api/services/${created.id} returned ${patchRes.status}`);
        }
        const patched = await patchRes.json();
        if (patched.rollout_percent !== 50 || patched.flags?.canary !== false) {
          throw new Error(`PATCH did not persist changes: ${JSON.stringify(patched)}`);
        }
        return `served embedded HTML from ${runCwd}; ${initialServices.length} seeded services + CRUD ok`;
      })
    );

    if (baseUrl) {
      browser = await launchBrowser();
    }

    // H4: Initial render & API hydration
    scenarios.push(
      await runScenario("H4", "Initial browser render & /api/services hydration", async () => {
        if (!browser || !baseUrl) throw new Error("browser or server unavailable");
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        const pageErrors = [];
        page.on("pageerror", (err) => pageErrors.push(err.message));
        try {
          await page.goto(baseUrl, { waitUntil: "networkidle" });
          const firstName = initialServices[0]?.name;
          if (firstName) {
            await page.getByText(firstName, { exact: false }).first().waitFor({ timeout: 10_000 });
          }
          if (pageErrors.length > 0) {
            throw new Error(`uncaught page errors: ${pageErrors.join("; ")}`);
          }
          return `rendered ${firstName || "console"} with zero page errors`;
        } finally {
          await context.close();
        }
      })
    );

    // H5: Interactive flag toggle persisted across reload
    scenarios.push(
      await runScenario("H5", "Interactive feature flag toggle persists across reload", async () => {
        if (!browser || !baseUrl) throw new Error("browser or server unavailable");
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        try {
          await page.goto(baseUrl, { waitUntil: "networkidle" });
          const toggle = page.locator("input[type='checkbox'], button[role='switch']").first();
          await toggle.waitFor({ timeout: 10_000 });

          const readChecked = async () => {
            const tag = await toggle.evaluate((el) => el.tagName.toLowerCase());
            if (tag === "input") return toggle.isChecked();
            return (await toggle.getAttribute("aria-checked")) === "true";
          };

          const before = await readChecked();
          const patchWait = page.waitForResponse(
            (res) => res.url().includes("/api/services/") && res.request().method() === "PATCH" && res.ok(),
            { timeout: 10_000 }
          );
          await toggle.click();
          await patchWait;

          await page.reload({ waitUntil: "networkidle" });
          const toggleAfter = page.locator("input[type='checkbox'], button[role='switch']").first();
          await toggleAfter.waitFor({ timeout: 10_000 });
          const tagAfter = await toggleAfter.evaluate((el) => el.tagName.toLowerCase());
          const after =
            tagAfter === "input"
              ? await toggleAfter.isChecked()
              : (await toggleAfter.getAttribute("aria-checked")) === "true";
          if (after === before) {
            throw new Error(`flag toggle did not persist after reload (still ${before})`);
          }
          return `toggled flag ${before} -> ${after} and persisted across reload`;
        } finally {
          await context.close();
        }
      })
    );

    // H6: Interactive service creation persisted across reload
    scenarios.push(
      await runScenario("H6", "Interactive service creation persists across reload", async () => {
        if (!browser || !baseUrl) throw new Error("browser or server unavailable");
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        const newSvcName = "harbor-ui-created";
        try {
          await page.goto(baseUrl, { waitUntil: "networkidle" });
          const openBtn = page.getByRole("button", { name: /new service|add service|create service/i }).first();
          if ((await openBtn.count()) > 0 && (await openBtn.isVisible())) {
            await openBtn.click();
          }

          const nameInput = page
            .locator("input[name='name' i], input[placeholder*='service' i], input[placeholder*='name' i], input[aria-label*='name' i]")
            .first();
          await nameInput.waitFor({ timeout: 10_000 });
          await nameInput.fill(newSvcName);

          const postWait = page.waitForResponse(
            (res) => res.url().endsWith("/api/services") && res.request().method() === "POST" && res.status() === 201,
            { timeout: 10_000 }
          );
          const submitBtn = page.locator("button[type='submit'], button:has-text('Create'), button:has-text('Save'), button:has-text('Add')").last();
          await submitBtn.click();
          await postWait;

          await page.getByText(newSvcName, { exact: false }).first().waitFor({ timeout: 10_000 });
          await page.reload({ waitUntil: "networkidle" });
          await page.getByText(newSvcName, { exact: false }).first().waitFor({ timeout: 10_000 });
          return `created ${newSvcName} via UI and persisted across reload`;
        } finally {
          await context.close();
        }
      })
    );

    // H7: Dual theme toggle + theme cookie persistence + WCAG AA contrast in both modes
    scenarios.push(
      await runScenario("H7", "Dual Dark/Light theme toggle, theme cookie & WCAG AA contrast", async () => {
        if (!browser || !baseUrl) throw new Error("browser or server unavailable");
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        try {
          await page.goto(baseUrl, { waitUntil: "networkidle" });
          const countInitial = await assertContrast(page, "initial theme");

          const toggleBtn = await findThemeToggle(page);
          if (!toggleBtn) {
            throw new Error("no visible theme toggle button found");
          }
          await toggleBtn.click();
          await page.waitForTimeout(200);

          const cookies = await context.cookies(baseUrl);
          const themeCookie = cookies.find((c) => c.name === "theme");
          if (!themeCookie || !["dark", "light"].includes(themeCookie.value)) {
            throw new Error(`expected 'theme' cookie to be dark|light, got ${JSON.stringify(themeCookie)}`);
          }

          const countToggled = await assertContrast(page, `toggled theme (${themeCookie.value})`);

          await page.reload({ waitUntil: "networkidle" });
          const cookiesAfter = await context.cookies(baseUrl);
          const themeAfter = cookiesAfter.find((c) => c.name === "theme");
          if (!themeAfter || themeAfter.value !== themeCookie.value) {
            throw new Error(`theme cookie did not persist after reload`);
          }
          return `theme=${themeCookie.value} persisted; contrast passed (${countInitial}/${countToggled} samples)`;
        } finally {
          await context.close();
        }
      })
    );

    // H8: Responsive layout at 1440x900 and 390x844
    scenarios.push(
      await runScenario("H8", "Responsive desktop (1440x900) and mobile (390x844) zero overflow", async () => {
        if (!browser || !baseUrl) throw new Error("browser or server unavailable");
        for (const vp of [
          { name: "desktop", width: 1440, height: 900 },
          { name: "mobile", width: 390, height: 844 },
        ]) {
          const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height } });
          const page = await context.newPage();
          try {
            await page.goto(baseUrl, { waitUntil: "networkidle" });
            const layout = await checkLayoutOverflow(page);
            if (!layout.passed) {
              throw new Error(`${vp.name} (${vp.width}x${vp.height}) overflow: ${layout.issues.join("; ")}`);
            }
          } finally {
            await context.close();
          }
        }
        return "desktop 1440x900 and mobile 390x844 passed with zero horizontal overflow";
      })
    );

    // H9: Error+retry and empty states via route interception
    scenarios.push(
      await runScenario("H9", "Error+retry recovery and empty state rendering", async () => {
        if (!browser || !baseUrl) throw new Error("browser or server unavailable");
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        try {
          // 1. Error + retry
          let failOnce = true;
          await page.route("**/api/services", async (route) => {
            if (route.request().method() === "GET" && failOnce) {
              failOnce = false;
              await route.fulfill({
                status: 500,
                contentType: "application/json",
                body: JSON.stringify({ error: "injected failure" }),
              });
              return;
            }
            await route.continue();
          });
          await page.goto(baseUrl, { waitUntil: "networkidle" });
          const retryBtn = page.getByRole("button", { name: /retry|try again/i }).first();
          await retryBtn.waitFor({ timeout: 10_000 });
          await retryBtn.click();
          if (initialServices[0]?.name) {
            await page.getByText(initialServices[0].name, { exact: false }).first().waitFor({ timeout: 10_000 });
          }
          await page.unroute("**/api/services");

          // 2. Empty state
          await page.route("**/api/services", async (route) => {
            if (route.request().method() === "GET") {
              await route.fulfill({
                status: 200,
                contentType: "application/json",
                body: JSON.stringify({ services: [] }),
              });
              return;
            }
            await route.continue();
          });
          await page.reload({ waitUntil: "networkidle" });
          const bodyText = (await page.locator("body").innerText()).toLowerCase();
          if (!/no services|empty|get started|create your first|add a service|0 services/.test(bodyText)) {
            throw new Error("empty state message not detected when /api/services returns []");
          }
          return "error+retry recovery and empty state verified";
        } finally {
          await context.close();
        }
      })
    );

    // H10: Workspace AST hygiene
    scenarios.push(
      await runScenario("H10", "Frontend workspace AST hygiene audit", async () => {
        if (!uiDir) throw new Error("UI directory not found in H1");
        const audit = auditWorkspace(uiDir);
        if (!audit.passed) {
          const summary = audit.violations
            .slice(0, 5)
            .map((v) => `${v.file}:${v.rule} (${v.detail})`)
            .join("; ");
          throw new Error(`AST audit failed with ${audit.violations.length} violation(s): ${summary}`);
        }
        return `audited ${audit.sourceFiles.length} source files with zero violations`;
      })
    );
  } finally {
    if (browser) {
      await browser.close().catch(() => {});
    }
    if (serverProc && !serverProc.killed) {
      serverProc.kill("SIGTERM");
    }
    if (tmpBinDir) {
      fs.rmSync(tmpBinDir, { recursive: true, force: true });
    }
  }

  const report = createReport(SPEC_NAME, scenarios, Date.now() - startedAll);
  const exitCode = writeReport(opts.out, report);
  process.exit(exitCode);
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
