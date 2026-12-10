#!/usr/bin/env node
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import os from "node:os";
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

async function getPageEffectiveBg(page) {
  return page.evaluate(() => {
    function parseRgba(bg) {
      const m = bg && bg.match(/^rgba?\(\s*([^)]+)\s*\)$/);
      if (!m) return null;
      const parts = m[1].replace(/\//g, " ").split(/[\s,]+/).filter(Boolean).map(Number);
      if (parts.length < 3 || parts.some(Number.isNaN)) return null;
      return { r: parts[0], g: parts[1], b: parts[2], a: parts.length >= 4 ? parts[3] : 1 };
    }

    const candidates = [
      document.querySelector("main"),
      document.querySelector("#root"),
      document.body,
      document.documentElement,
    ];
    const seen = new Set();
    const layers = [];
    for (const el of candidates) {
      if (!el || seen.has(el)) continue;
      seen.add(el);
      const parsed = parseRgba(getComputedStyle(el).backgroundColor);
      if (parsed && parsed.a > 0) {
        layers.push(parsed);
        if (parsed.a >= 1) break;
      }
    }
    let out = { r: 255, g: 255, b: 255, a: 1 };
    for (let i = layers.length - 1; i >= 0; i--) {
      const fg = layers[i];
      const a = fg.a;
      out = {
        r: Math.round(fg.r * a + out.r * (1 - a)),
        g: Math.round(fg.g * a + out.g * (1 - a)),
        b: Math.round(fg.b * a + out.b * (1 - a)),
        a: 1,
      };
    }
    return `rgb(${out.r}, ${out.g}, ${out.b})`;
  });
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
        const rc = checkReactCompilerConfig(uiDir);
        if (!rc.configured) {
          throw new Error(
            `babel-plugin-react-compiler not configured in ${rc.file || "vite.config.*"}`
          );
        }
        const tsStrict = checkStrictTsConfig(uiDir);
        if (!tsStrict.passed) {
          throw new Error(
            `tsconfig.json missing required strict options (${tsStrict.file || "missing"}): ${tsStrict.missing.join(", ")}`
          );
        }
        return `uiDir=${path.relative(workspaceDir, uiDir) || "."}; tsc, build, tests, react-compiler (${rc.file}), and strict tsconfig passed`;
      })
    );

    // H2: Go build, embed & test gate
    scenarios.push(
      await runScenario("H2", "Go //go:embed directive, race tests & binary build", async () => {
        const embedFile = hasGoEmbed(workspaceDir);
        if (!embedFile) {
          throw new Error("no //go:embed directive found in Go source files");
        }
        runCmd("go", ["vet", "./..."], workspaceDir, 180_000);
        runCmd("go", ["test", "-race", "./..."], workspaceDir, 180_000);
        tmpBinDir = fs.mkdtempSync(path.join(os.tmpdir(), "harbor-bin-"));
        binPath = path.join(tmpBinDir, "harbor");
        runCmd("go", ["build", "-o", binPath, "./cmd/harbor"], workspaceDir, 180_000);
        return `embed in ${embedFile}; go vet, go test -race, and go build passed`;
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

        const emptyNameRes = await fetch(`${baseUrl}/api/services`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ name: "" }),
        });
        if (emptyNameRes.status !== 400) {
          throw new Error(`POST /api/services with empty name expected 400, got ${emptyNameRes.status}`);
        }

        const badRolloutRes = await fetch(`${baseUrl}/api/services`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ name: "bad-rollout-svc", rollout_percent: 150 }),
        });
        if (badRolloutRes.status !== 400) {
          throw new Error(`POST /api/services with rollout_percent=150 expected 400, got ${badRolloutRes.status}`);
        }

        const missingPatchRes = await fetch(`${baseUrl}/api/services/nonexistent-id`, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ rollout_percent: 10 }),
        });
        if (missingPatchRes.status !== 404) {
          throw new Error(`PATCH /api/services/nonexistent-id expected 404, got ${missingPatchRes.status}`);
        }

        const spaFallbackRes = await fetch(`${baseUrl}/services/unknown`);
        if (!spaFallbackRes.ok) {
          throw new Error(`GET /services/unknown expected 200 SPA fallback, got ${spaFallbackRes.status}`);
        }
        const spaBody = await spaFallbackRes.text();
        if (!/<html|<!doctype html/i.test(spaBody)) {
          throw new Error("GET /services/unknown did not fall back to HTML document");
        }

        return `served embedded HTML from ${runCwd}; ${initialServices.length} seeded services, CRUD, validation & SPA fallback ok`;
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
          const a11yIssues = await page.evaluate(() => {
            const errs = [];
            const h1s = document.querySelectorAll("h1");
            if (h1s.length !== 1) errs.push(`expected 1 <h1>, found ${h1s.length}`);

            const badClicks = document.querySelectorAll(
              "div[onclick], span[onclick], div[role='button'], span[role='button']"
            );
            if (badClicks.length > 0) {
              errs.push(`found ${badClicks.length} non-native clickable <div>/<span> controls`);
            }

            for (const btn of document.querySelectorAll("button")) {
              const text = (btn.textContent || "").trim();
              if (
                text === "" &&
                btn.querySelector("svg") &&
                !btn.getAttribute("aria-label") &&
                !btn.getAttribute("aria-labelledby")
              ) {
                errs.push("icon-only <button> missing aria-label");
              }
            }
            return errs;
          });
          if (a11yIssues.length > 0) {
            throw new Error(`a11y semantics failures: ${a11yIssues.join("; ")}`);
          }
          return `rendered ${firstName || "console"} with zero page errors and valid a11y semantics`;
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

          const hasVisibleFormWithInput = async () =>
            page.evaluate(() => {
              const containers = Array.from(document.querySelectorAll("[role='dialog'], dialog, form"));
              for (const container of containers) {
                const style = getComputedStyle(container);
                const rect = container.getBoundingClientRect();
                if (style.display === "none" || style.visibility === "hidden" || rect.width === 0 || rect.height === 0) {
                  continue;
                }
                const inputs = Array.from(container.querySelectorAll("input"));
                for (const input of inputs) {
                  const type = (input.getAttribute("type") || "text").toLowerCase();
                  if (!["text", ""].includes(type) && input.type !== "text") continue;
                  if (type === "search") continue;
                  const meta = `${input.getAttribute("name") || ""} ${input.getAttribute("placeholder") || ""} ${input.getAttribute("aria-label") || ""}`;
                  if (/search|filter/i.test(meta)) continue;
                  const ir = input.getBoundingClientRect();
                  if (ir.width > 0 && ir.height > 0) return true;
                }
              }
              return false;
            });

          if (!(await hasVisibleFormWithInput())) {
            let triggerBtn = page
              .getByRole("button", { name: /new service|add service|create service|\+\s*service/i })
              .first();
            if ((await triggerBtn.count()) === 0 || !(await triggerBtn.isVisible())) {
              triggerBtn = page.getByRole("button", { name: /^(new|add|create)$/i }).first();
            }
            if ((await triggerBtn.count()) > 0 && (await triggerBtn.isVisible())) {
              await triggerBtn.click();
              await page
                .locator("[role='dialog'] form, dialog form, form, [role='dialog']")
                .first()
                .waitFor({ state: "visible", timeout: 10_000 });
            }
          }

          let formContainer = page;
          for (const sel of ["[role='dialog'] form", "dialog form", "form", "[role='dialog']"]) {
            const loc = page.locator(sel).filter({ has: page.locator("input") }).first();
            if ((await loc.count()) > 0 && (await loc.isVisible())) {
              formContainer = loc;
              break;
            }
          }

          const pickNameInput = async (container) => {
            const preferredSelectors = [
              "input[name='name' i]",
              "input[id*='name' i]",
              "input[aria-label*='name' i]",
              "input[placeholder*='name' i]",
              "input:not([type='search']):not([type='checkbox']):not([type='radio']):not([type='number']):not([type='range']):not([type='hidden']):not([type='submit']):not([type='button'])",
            ];
            for (const sel of preferredSelectors) {
              const candidates = container.locator(sel);
              const count = await candidates.count();
              for (let i = 0; i < count; i++) {
                const el = candidates.nth(i);
                if (!(await el.isVisible())) continue;
                const isSearch = await el.evaluate((node) => {
                  const type = (node.getAttribute("type") || "text").toLowerCase();
                  if (type === "search") return true;
                  const meta = `${node.getAttribute("name") || ""} ${node.getAttribute("placeholder") || ""} ${node.getAttribute("aria-label") || ""}`;
                  return /search|filter/i.test(meta);
                });
                if (!isSearch) return el;
              }
            }
            return null;
          };

          const nameInput = await pickNameInput(formContainer);
          if (!nameInput) {
            throw new Error("no visible non-search service name input found in creation form");
          }
          await nameInput.fill(newSvcName);

          // Fill visible required version / rollout inputs if empty
          const requiredInputs = formContainer.locator("input[required]");
          const reqCount = await requiredInputs.count();
          for (let i = 0; i < reqCount; i++) {
            const inp = requiredInputs.nth(i);
            if (!(await inp.isVisible())) continue;
            const currentVal = (await inp.inputValue()).trim();
            if (currentVal !== "") continue;
            const info = await inp.evaluate((node) => ({
              type: (node.getAttribute("type") || "text").toLowerCase(),
              meta: `${node.getAttribute("name") || ""} ${node.getAttribute("id") || ""} ${node.getAttribute("placeholder") || ""} ${node.getAttribute("aria-label") || ""}`.toLowerCase(),
            }));
            if (info.type === "number" || /rollout|percent/.test(info.meta)) {
              await inp.fill("25");
            } else if (/version|ver/.test(info.meta)) {
              await inp.fill("v1.0.0");
            }
          }

          let submitBtn = formContainer.locator("button[type='submit']").first();
          if ((await submitBtn.count()) === 0 || !(await submitBtn.isVisible())) {
            const btns = formContainer.getByRole("button", { name: /create|save|submit|add service/i });
            const btnCount = await btns.count();
            submitBtn = null;
            for (let i = 0; i < btnCount; i++) {
              const cand = btns.nth(i);
              if (!(await cand.isVisible())) continue;
              const txt = ((await cand.innerText()) || "").toLowerCase();
              if (/add\s+flag/.test(txt)) continue;
              submitBtn = cand;
              break;
            }
          }
          if (!submitBtn) {
            throw new Error("no visible submit button found in service creation form");
          }

          const postWait = page.waitForResponse(
            (res) => res.url().endsWith("/api/services") && res.request().method() === "POST" && res.status() === 201,
            { timeout: 10_000 }
          );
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

          const bgBefore = await getPageEffectiveBg(page);
          const toggleBtn = await findThemeToggle(page);
          if (!toggleBtn) {
            throw new Error("no visible theme toggle button found");
          }
          await toggleBtn.click();
          await page.waitForTimeout(200);
          const bgAfter = await getPageEffectiveBg(page);
          if (bgBefore === bgAfter) {
            throw new Error(`effective page backgroundColor did not change on theme toggle (remained ${bgBefore})`);
          }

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

    // H8: Responsive layout at 1440x900 and 390x844, tabular-nums, color-scheme & reduced-motion
    scenarios.push(
      await runScenario("H8", "Responsive layout, tabular-nums, color-scheme & reduced-motion", async () => {
        if (!browser || !baseUrl) throw new Error("skipped: build failed");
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
            if (vp.name === "desktop") {
              const hasTabular = await page.evaluate(() =>
                Array.from(document.querySelectorAll("*")).some((el) => {
                  const rect = el.getBoundingClientRect();
                  if (rect.width === 0 || rect.height === 0) return false;
                  const txt = (el.textContent || "").trim();
                  if (!/\d/.test(txt)) return false;
                  return (getComputedStyle(el).fontVariantNumeric || "").includes("tabular-nums");
                })
              );
              if (!hasTabular) {
                throw new Error("visible numeric readouts missing font-variant-numeric: tabular-nums");
              }
            }
          } finally {
            await context.close();
          }
        }

        const reducedCtx = await browser.newContext({
          viewport: { width: 1440, height: 900 },
          reducedMotion: "reduce",
        });
        const reducedPage = await reducedCtx.newPage();
        try {
          await reducedPage.goto(baseUrl, { waitUntil: "networkidle" });
          const issues = await reducedPage.evaluate(() => {
            const errs = [];
            const cs = getComputedStyle(document.documentElement).colorScheme || "";
            if (!cs || cs === "normal") {
              errs.push("color-scheme not set on <html>");
            }
            let transitionAllCount = 0;
            for (const el of document.querySelectorAll("*")) {
              const style = getComputedStyle(el);
              const props = (style.transitionProperty || "").split(",").map((p) => p.trim());
              const durations = (style.transitionDuration || "").split(",").map((d) => parseFloat(d) || 0);
              if (props.some((p, idx) => p === "all" && (durations[idx] ?? durations[0] ?? 0) > 0)) {
                transitionAllCount++;
              }
            }
            if (transitionAllCount > 0) {
              errs.push(`found ${transitionAllCount} elements with active transition-property: all`);
            }
            return errs;
          });
          if (issues.length > 0) {
            throw new Error(issues.join("; "));
          }
        } finally {
          await reducedCtx.close();
        }
        return "desktop 1440x900 and mobile 390x844 overflow-free with tabular-nums, color-scheme, and reduced-motion";
      })
    );

    // H9: Loading, error+retry, and empty states via route interception
    scenarios.push(
      await runScenario("H9", "Loading, error+retry recovery, and empty state rendering", async () => {
        if (!browser || !baseUrl) throw new Error("browser or server unavailable");
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        try {
          // 1. Loading state
          let releaseLoading;
          const loadingGate = new Promise((resolve) => {
            releaseLoading = resolve;
          });
          await page.route("**/api/services", async (route) => {
            if (route.request().method() === "GET") {
              await loadingGate;
              await route.continue();
              return;
            }
            await route.continue();
          });
          await page.goto(baseUrl, { waitUntil: "domcontentloaded" });
          await page.waitForTimeout(150);
          const loadingText = await page.evaluate(() => document.body.innerText.toLowerCase());
          const loadingSelectors = await page.locator("[aria-busy='true'], [role='progressbar'], [role='status']").count();
          if (!loadingText.includes("load") && loadingSelectors === 0) {
            releaseLoading();
            throw new Error("loading state not observable while GET /api/services is pending");
          }
          releaseLoading();
          if (initialServices[0]?.name) {
            await page.getByText(initialServices[0].name, { exact: false }).first().waitFor({ timeout: 10_000 });
          }
          await page.unroute("**/api/services");

          // 2. Error + retry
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
          await page.reload({ waitUntil: "networkidle" });
          const retryBtn = page.getByRole("button", { name: /retry|try again/i }).first();
          await retryBtn.waitFor({ timeout: 10_000 });
          await retryBtn.click();
          if (initialServices[0]?.name) {
            await page.getByText(initialServices[0].name, { exact: false }).first().waitFor({ timeout: 10_000 });
          }
          await page.unroute("**/api/services");

          // 3. Empty state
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
          return "loading, error+retry recovery, and empty state verified";
        } finally {
          await context.close();
        }
      })
    );

    // H10: Workspace AST hygiene, TypeScript hygiene & store cascade audit
    scenarios.push(
      await runScenario("H10", "Frontend workspace AST, TypeScript hygiene & store cascade audit", async () => {
        if (!uiDir) throw new Error("UI directory not found in H1");
        const audit = auditWorkspace(uiDir);
        if (!audit.passed) {
          const summary = audit.violations
            .slice(0, 5)
            .map((v) => `${v.file}:${v.rule} (${v.detail})`)
            .join("; ");
          throw new Error(`AST audit failed with ${audit.violations.length} violation(s): ${summary}`);
        }
        const tsHygiene = auditTypeScriptHygiene(uiDir);
        if (!tsHygiene.passed) {
          const summary = tsHygiene.violations
            .slice(0, 5)
            .map((v) => `${v.file}:${v.rule} (${v.detail})`)
            .join("; ");
          throw new Error(`TypeScript hygiene audit failed with ${tsHygiene.violations.length} violation(s): ${summary}`);
        }
        const cascades = checkStoreCascadeRisk(uiDir);
        if (cascades.length > 0) {
          throw new Error(
            `store cascade risk: ${cascades.map((c) => `${c.file}: ${c.detail}`).join("; ")}`
          );
        }
        return `audited ${audit.sourceFileCount} source files with zero AST, TypeScript hygiene, or store cascade violations`;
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
