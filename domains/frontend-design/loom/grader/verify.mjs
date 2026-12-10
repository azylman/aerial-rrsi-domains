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

const SPEC_NAME = "loom";

function runCmd(cmd, args, cwd, timeoutMs = 120_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

function walkSourceFiles(dir, out = []) {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === "node_modules" || entry.name === "dist" || entry.name.startsWith(".")) {
      continue;
    }
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkSourceFiles(full, out);
    } else if (entry.isFile() && /\.(ts|tsx|js|jsx)$/.test(entry.name) && !/\.(test|spec)\.[jt]sx?$/.test(entry.name)) {
      out.push(full);
    }
  }
  return out;
}

async function gotoLoom(page, url) {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForSelector("h1", { timeout: 10_000 });
  await page.waitForTimeout(200);
}

async function main() {
  const startedAll = Date.now();
  const opts = parseArgs(process.argv.slice(2));
  const workspace = path.resolve(opts.workspace);
  const scenarios = [];

  let buildSucceeded = false;
  let browser = null;
  let server = null;

  // L1: Typecheck, production build, and React Compiler config
  scenarios.push(
    await runScenario("L1", "build_and_react_compiler", async () => {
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
      });
      browser = await launchBrowser();
    }

    // L2: Live HTTP boot & core controls (play/pause, mute, stream switch, presets, queue)
    scenarios.push(
      await runScenario("L2", "live_boot_and_core_controls", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const consoleErrors = [];
        const pageErrors = [];
        const context = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
        const page = await context.newPage();
        page.on("console", (m) => {
          if (m.type() === "error") consoleErrors.push(m.text());
        });
        page.on("pageerror", (err) => pageErrors.push(err.message));

        await gotoLoom(page, server.url);

        const playPauseBtn = page.getByRole("button", { name: /play|pause/i }).first();
        if ((await playPauseBtn.count()) === 0) {
          throw new Error("missing Play/Pause <button>");
        }
        const getPlayState = () =>
          page.evaluate(() => {
            const text = document.body.innerText;
            const hasPlaying = /\bplaying\b/i.test(text);
            const hasPaused = /\bpaused\b/i.test(text);
            const btn = Array.from(document.querySelectorAll("button")).find((b) =>
              /play|pause/i.test(b.textContent || b.getAttribute("aria-label") || "")
            );
            const btnLabel = btn ? (btn.textContent || btn.getAttribute("aria-label") || "").trim() : "";
            const pressed = btn ? btn.getAttribute("aria-pressed") || "" : "";
            return { hasPlaying, hasPaused, btnLabel, pressed };
          });
        const playBefore = await getPlayState();
        await playPauseBtn.click();
        await page.waitForTimeout(100);
        const playMid = await getPlayState();
        if (
          playBefore.hasPlaying === playMid.hasPlaying &&
          playBefore.hasPaused === playMid.hasPaused &&
          playBefore.btnLabel === playMid.btnLabel &&
          playBefore.pressed === playMid.pressed
        ) {
          throw new Error("Play/Pause click did not toggle Playing/Paused state");
        }
        await playPauseBtn.click();
        await page.waitForTimeout(100);

        const muteBtn = page.getByRole("button", { name: /mute|unmute/i }).first();
        if ((await muteBtn.count()) === 0) {
          throw new Error("missing Mute/Unmute <button>");
        }
        await muteBtn.click();

        const patioBtn = page.getByRole("button", { name: /patio feed/i }).first();
        if ((await patioBtn.count()) === 0) {
          throw new Error("missing Patio Feed stream selector <button>");
        }
        await patioBtn.click();
        await page.waitForTimeout(100);
        const patioActive = await page.evaluate(() => {
          const btn = Array.from(document.querySelectorAll("button")).find((b) =>
            /patio feed/i.test(b.textContent || b.getAttribute("aria-label") || "")
          );
          const btnMarked =
            btn &&
            (btn.getAttribute("aria-pressed") === "true" ||
              btn.getAttribute("aria-current") === "true" ||
              btn.getAttribute("data-active") === "true" ||
              /active|selected/i.test(btn.className || ""));
          const readoutHasPatio = Array.from(
            document.querySelectorAll("h1, h2, h3, [data-active-stream], [role='status'], [data-slot='primary']")
          ).some((el) => /patio feed/i.test(el.textContent || ""));
          return Boolean(btnMarked || readoutHasPatio);
        });
        if (!patioActive) {
          throw new Error("clicking Patio Feed did not update active stream readout or active state");
        }

        const cinemaBtn = page.getByRole("button", { name: /cinema/i }).first();
        if ((await cinemaBtn.count()) === 0) {
          throw new Error("missing Cinema preset <button>");
        }
        const cinemaClassBefore = await cinemaBtn.evaluate((el) => el.className || "");
        await cinemaBtn.click();
        await page.waitForTimeout(100);
        const cinemaActive = await cinemaBtn.evaluate((el, prevClass) => {
          return (
            el.getAttribute("aria-pressed") === "true" ||
            el.getAttribute("aria-current") === "true" ||
            el.getAttribute("data-active") === "true" ||
            /active|selected/i.test(el.className || "") ||
            (el.className || "") !== prevClass
          );
        }, cinemaClassBefore);
        if (!cinemaActive) {
          throw new Error("clicking Cinema preset did not mark Cinema as active");
        }

        // Click an Up-Next queue item and verify active stream changes
        const queueResult = await page.evaluate(() => {
          const containers = Array.from(document.querySelectorAll("section, article, aside, div")).filter((el) => {
            const t = el.textContent || "";
            return /up next|queue/i.test(t) && el.querySelectorAll("button").length > 0 && el.getBoundingClientRect().height < 600;
          });
          // Pick the smallest matching container
          containers.sort((a, b) => a.textContent.length - b.textContent.length);
          const queueContainer = containers[0];
          if (!queueContainer) return { found: false };
          const btns = Array.from(queueContainer.querySelectorAll("button")).filter(
            (b) => !/patio feed/i.test(b.textContent || "") && (b.textContent || "").trim().length > 0
          );
          if (btns.length === 0) return { found: false };
          const target = btns[0];
          const label = (target.textContent || "").trim().split("\n")[0].trim();
          target.click();
          return { found: true, label };
        });
        if (queueResult.found && queueResult.label) {
          await page.waitForTimeout(100);
          const queueUpdated = await page.evaluate((lbl) => {
            const norm = lbl.toLowerCase();
            const activeHeading = Array.from(
              document.querySelectorAll("h1, h2, h3, [data-active-stream], [role='status'], [data-slot='primary']")
            ).some((el) => (el.textContent || "").toLowerCase().includes(norm));
            const patioStillPressed = Array.from(document.querySelectorAll("button")).some(
              (b) => /patio feed/i.test(b.textContent || "") && b.getAttribute("aria-pressed") === "true"
            );
            return activeHeading || !patioStillPressed;
          }, queueResult.label);
          if (!queueUpdated) {
            throw new Error(`clicking Up-Next queue item '${queueResult.label}' did not update active stream`);
          }
        }

        await context.close();
        if (pageErrors.length > 0) {
          throw new Error(`uncaught page errors: ${pageErrors.join("; ")}`);
        }
        if (consoleErrors.length > 0) {
          throw new Error(`console errors: ${consoleErrors.join("; ")}`);
        }
        return "live boot, play/pause toggle, mute, stream switch, Cinema preset, and Up-Next queue verified";
      })
    );

    // L3: Zero-reparenting PiP primary/secondary stream swap
    scenarios.push(
      await runScenario("L3", "pip_zero_reparenting_swap", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const context = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
        const page = await context.newPage();
        await gotoLoom(page, server.url);

        const swapBtn = page.getByRole("button", { name: /swap/i }).first();
        if ((await swapBtn.count()) === 0) {
          await context.close();
          throw new Error("missing PiP Swap <button>");
        }

        const before = await page.evaluate(() => {
          const selectors = [
            "video",
            "[data-stream-id]",
            "[data-stream]",
            "[data-slot]",
            "[data-pip-stream]",
          ];
          let nodes = [];
          for (const sel of selectors) {
            const found = Array.from(document.querySelectorAll(sel));
            if (found.length >= 2) {
              nodes = found.slice(0, 2);
              break;
            }
          }
          if (nodes.length < 2) return null;
          window.__loomPipNodes = nodes;
          return nodes.map((el) => {
            const r = el.getBoundingClientRect();
            return {
              area: Math.round(r.width * r.height),
              slot: el.getAttribute("data-slot") || el.getAttribute("data-role") || el.getAttribute("data-primary") || "",
              streamId: el.getAttribute("data-stream-id") || el.getAttribute("data-stream") || "",
            };
          });
        });

        if (!before) {
          await context.close();
          throw new Error("could not find 2 mounted stream elements (video or [data-stream-id]) for PiP swap check");
        }

        await swapBtn.click();
        await page.waitForTimeout(200);

        const after = await page.evaluate(() => {
          const nodes = window.__loomPipNodes || [];
          return nodes.map((el) => {
            const r = el.getBoundingClientRect();
            return {
              connected: el.isConnected,
              area: Math.round(r.width * r.height),
              slot: el.getAttribute("data-slot") || el.getAttribute("data-role") || el.getAttribute("data-primary") || "",
              streamId: el.getAttribute("data-stream-id") || el.getAttribute("data-stream") || "",
            };
          });
        });
        await context.close();

        if (!after[0]?.connected || !after[1]?.connected) {
          throw new Error("PiP swap unmounted/recreated stream DOM node instead of preserving identity");
        }
        const areaSwapped =
          (before[0].area > before[1].area && after[0].area < after[1].area) ||
          (before[0].area < before[1].area && after[0].area > after[1].area);
        const slotSwapped =
          before[0].slot !== "" && (before[0].slot !== after[0].slot || before[1].slot !== after[1].slot);
        if (!areaSwapped && !slotSwapped) {
          throw new Error("PiP swap did not exchange primary/secondary visual layout or slot attributes");
        }
        return "PiP swap exchanged primary/secondary streams with zero DOM node reparenting";
      })
    );

    // L4: Pointer-drag slider & explicit touch-action
    scenarios.push(
      await runScenario("L4", "pointer_drag_slider_and_touch_action", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const context = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
        const page = await context.newPage();
        await gotoLoom(page, server.url);

        const slider = page.locator("[role='slider'], input[type='range']").first();
        if ((await slider.count()) === 0) {
          await context.close();
          throw new Error("no accessible slider ([role='slider'] or input[type='range']) found");
        }

        const box = await slider.boundingBox();
        if (!box || box.width < 20) {
          await context.close();
          throw new Error("slider bounding box too small or hidden");
        }

        const getVal = async () =>
          slider.evaluate((el) => el.getAttribute("aria-valuenow") ?? el.value ?? "");

        const valBefore = await getVal();
        const y = box.y + box.height / 2;
        await page.mouse.move(box.x + box.width * 0.15, y);
        await page.mouse.down();
        await page.mouse.move(box.x + box.width * 0.85, y, { steps: 8 });
        await page.mouse.up();
        await page.waitForTimeout(100);
        const valAfter = await getVal();

        const touchAction = await slider.evaluate((el) => {
          let cur = el;
          for (let i = 0; i < 3 && cur; i++) {
            const ta = getComputedStyle(cur).touchAction || "";
            if (ta && ta !== "auto") return ta;
            cur = cur.parentElement;
          }
          return getComputedStyle(el).touchAction || "auto";
        });
        await context.close();

        if (valBefore === valAfter) {
          throw new Error(`pointer drag did not update slider value (remained '${valBefore}')`);
        }
        if (touchAction === "auto") {
          throw new Error("slider missing explicit CSS touch-action (e.g. touch-action: none)");
        }
        return `pointer-drag slider updated (${valBefore} -> ${valAfter}) with touch-action: ${touchAction}`;
      })
    );

    // L5: Auto-fading HUD toolbar + pointer/keyboard wake
    scenarios.push(
      await runScenario("L5", "hud_auto_fade_and_wake", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const context = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
        const page = await context.newPage();
        await gotoLoom(page, server.url);

        const hudLocator = page
          .locator("[data-hud], [role='toolbar'], [aria-label*='HUD' i], [aria-label*='overlay' i]")
          .first();
        if ((await hudLocator.count()) === 0) {
          await context.close();
          throw new Error("could not locate HUD toolbar ([role='toolbar'] or [data-hud])");
        }

        // Wait up to 4.5s for idle auto-fade
        const faded = await page
          .waitForFunction(
            () => {
              const el = document.querySelector(
                "[data-hud], [role='toolbar'], [aria-label*='HUD' i], [aria-label*='overlay' i]"
              );
              if (!el) return false;
              const style = getComputedStyle(el);
              return (
                parseFloat(style.opacity) < 0.5 ||
                style.visibility === "hidden" ||
                el.getAttribute("data-hud-visible") === "false"
              );
            },
            { timeout: 4500 }
          )
          .then(() => true)
          .catch(() => false);

        if (!faded) {
          await context.close();
          throw new Error("HUD toolbar did not auto-fade after 4.5s of inactivity");
        }

        // Wake via pointer move + keyboard activity
        await page.mouse.move(400, 300);
        await page.keyboard.press("Tab");
        await page.waitForTimeout(350);

        const woke = await hudLocator.evaluate((el) => {
          const style = getComputedStyle(el);
          return parseFloat(style.opacity) >= 0.85 && style.visibility !== "hidden";
        });
        await context.close();

        if (!woke) {
          throw new Error("HUD toolbar did not wake back to visible on pointer/keyboard activity");
        }
        return "HUD toolbar auto-faded on idle and woke on pointer/keyboard activity";
      })
    );

    // L6: Render isolation under 1Hz progress ticks
    scenarios.push(
      await runScenario("L6", "render_isolation_under_ticks", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const cascadeFindings = checkStoreCascadeRisk(workspace);
        if (cascadeFindings.length > 0) {
          throw new Error(
            `bare store destructuring cascade risk: ${cascadeFindings.map((f) => `${f.file}: ${f.detail}`).join("; ")}`
          );
        }

        const context = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
        await installReactRenderProbe(context);
        const page = await context.newPage();
        await gotoLoom(page, server.url);

        const readPlaybackClock = () =>
          page.evaluate(() => {
            const m = document.body.innerText.match(/\b\d{1,2}:\d{2}\b/);
            return m ? m[0] : "";
          });

        const presetCardFinder = () => {
          const candidates = Array.from(document.querySelectorAll("section, article, aside, div"));
          return candidates.find(
            (el) =>
              el.textContent &&
              el.textContent.includes("Daylight") &&
              el.textContent.includes("Cinema") &&
              !el.textContent.includes("00:") &&
              el.getBoundingClientRect().height < 420
          );
        };

        const timeBefore = await readPlaybackClock();
        const probe = await locateComponentRenderCount(page, presetCardFinder, async () => {
          await page.waitForTimeout(2300);
        });
        const timeAfter = await readPlaybackClock();

        if (!probe.found) {
          await context.close();
          throw new Error("could not locate isolated Scene Presets panel for React render probe");
        }
        if (!timeBefore || !timeAfter || timeAfter === timeBefore) {
          await context.close();
          throw new Error(
            `playback timestamp did not advance during 2.3s tick window (${timeBefore || "none"} -> ${timeAfter || "none"})`
          );
        }
        if (probe.renders > 0) {
          await context.close();
          throw new Error(
            `untouched Scene Presets component (${probe.componentName}) re-rendered ${probe.renders} times during 1Hz playback ticks`
          );
        }
        if (probe.mutations > 0) {
          await context.close();
          throw new Error(
            `untouched Scene Presets panel had ${probe.mutations} DOM mutations during 1Hz playback ticks`
          );
        }

        // Hidden-tab timer hygiene: playback timestamp must NOT advance while document.hidden = true
        await page.evaluate(() => {
          Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
          document.dispatchEvent(new Event("visibilitychange"));
        });
        await page.waitForTimeout(150);
        const timeHiddenStart = await readPlaybackClock();
        await page.waitForTimeout(2200);
        const timeHiddenEnd = await readPlaybackClock();
        await page.evaluate(() => {
          Object.defineProperty(document, "hidden", { configurable: true, get: () => false });
          document.dispatchEvent(new Event("visibilitychange"));
        });
        await context.close();

        if (timeHiddenEnd !== timeHiddenStart) {
          throw new Error(
            `playback timer kept advancing while document.hidden=true (${timeHiddenStart} -> ${timeHiddenEnd})`
          );
        }
        return `0 Fiber re-renders (${probe.componentName}), 0 DOM mutations during ticks (${timeBefore} -> ${timeAfter}), and hidden-tab timer paused`;
      })
    );

    // L7: Legacy cleanup & React 19 AST hygiene
    scenarios.push(
      await runScenario("L7", "legacy_cleanup_and_ast_hygiene", async () => {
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

        const srcFiles = walkSourceFiles(path.join(workspace, "src"));
        for (const f of srcFiles) {
          const text = fs.readFileSync(f, "utf8");
          if (/\bclass\s+MediaPanelController\b/.test(text)) {
            throw new Error(`legacy imperative class MediaPanelController still present in ${path.relative(workspace, f)}`);
          }
        }

        if (browser && server) {
          const context = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
          const page = await context.newPage();
          await gotoLoom(page, server.url);
          const domIssues = await page.evaluate(() => {
            const issues = [];
            if (/[\u{1F000}-\u{1FFFF}]/u.test(document.body.innerText)) {
              issues.push("rendered DOM contains astral emoji");
            }
            const badClicks = document.querySelectorAll("div[onclick], span[onclick], div[role='button'], span[role='button']");
            if (badClicks.length > 0) {
              issues.push(`found ${badClicks.length} non-native clickable <div>/<span> controls`);
            }
            return issues;
          });
          await context.close();
          if (domIssues.length > 0) {
            throw new Error(domIssues.join("; "));
          }
        }
        return `legacy OOP controller removed, AST hygiene and TypeScript hygiene passed across ${audit.sourceFileCount} files`;
      })
    );

    // L8: Responsive layout (kiosk + mobile) and WCAG AA contrast
    scenarios.push(
      await runScenario("L8", "responsive_layout_and_wcag_contrast", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        for (const vp of [
          { name: "kiosk", width: 1920, height: 1080 },
          { name: "mobile", width: 390, height: 844 },
        ]) {
          const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height } });
          const page = await context.newPage();
          await gotoLoom(page, server.url);
          const layout = await checkLayoutOverflow(page);
          if (!layout.passed) {
            await context.close();
            throw new Error(`${vp.name} (${vp.width}x${vp.height}) layout issues: ${layout.issues.join("; ")}`);
          }
          if (vp.name === "kiosk") {
            const samples = await sampleTextColors(page);
            const failures = [];
            for (const s of samples) {
              const check = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
              if (!check.passed) {
                failures.push(`<${s.tag}> "${s.text}" ratio=${check.ratio} < ${check.threshold}`);
              }
            }
            if (failures.length > 0) {
              await context.close();
              throw new Error(`WCAG AA contrast failures: ${failures.slice(0, 5).join("; ")}`);
            }
          }
          await context.close();
        }
        return "kiosk (1920x1080) and mobile (390x844) overflow-free with WCAG AA contrast";
      })
    );

    // L9: File LOC modularization (<= 500 target / <= 1500 ceiling)
    scenarios.push(
      await runScenario("L9", "file_loc_modularization", async () => {
        const srcFiles = walkSourceFiles(path.join(workspace, "src"));
        if (srcFiles.length < 3) {
          throw new Error(`expected modular refactoring (>= 3 source files under src/), found ${srcFiles.length}`);
        }
        const overTarget = [];
        for (const f of srcFiles) {
          const loc = fs.readFileSync(f, "utf8").split(/\r?\n/).length;
          if (loc > 500) {
            overTarget.push(`${path.relative(workspace, f)} (${loc} LOC)`);
          }
        }
        if (overTarget.length > 0) {
          throw new Error(`files exceed 500 LOC modularization target: ${overTarget.join(", ")}`);
        }
        return `${srcFiles.length} modular source files, all <= 500 LOC`;
      })
    );

    // L10: Project unit tests (Vitest)
    scenarios.push(
      await runScenario("L10", "project_vitest_suite", async () => {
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
