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

const SPEC_NAME = "atlas";

function runCmd(cmd, args, cwd, timeoutMs = 120_000) {
  return execFileSync(cmd, args, {
    cwd,
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
    timeout: timeoutMs,
  });
}

function makeAnalyticsSnapshot({ empty = false } = {}) {
  if (empty) {
    return {
      updated_at: "2026-01-15T12:00:00Z",
      kpis: [],
      revenue_series: [],
      category_breakdown: [],
      channel_composition: [],
    };
  }
  return {
    updated_at: "2026-01-15T12:00:00Z",
    kpis: [
      { id: "arr", label: "Annual Recurring Revenue", value: 4820000, unit: "$", delta: "+14.2%", trend: "up" },
      { id: "nrr", label: "Net Revenue Retention", value: 118.4, unit: "%", delta: "+2.1%", trend: "up" },
      { id: "cac_payback", label: "CAC Payback", value: 11.2, unit: "mo", delta: "-0.8 mo", trend: "down" },
      { id: "active_orgs", label: "Active Organizations", value: 1420, unit: "", delta: "+64", trend: "up" },
    ],
    revenue_series: [
      { date: "2025-08", revenue: 345000, target: 340000 },
      { date: "2025-09", revenue: 368000, target: 360000 },
      { date: "2025-10", revenue: 392000, target: 385000 },
      { date: "2025-11", revenue: 410000, target: 405000 },
      { date: "2025-12", revenue: 445000, target: 430000 },
      { date: "2026-01", revenue: 472000, target: 455000 },
    ],
    category_breakdown: [
      { category: "Enterprise", value: 2150000, share_pct: 44.6 },
      { category: "Mid-Market", value: 1540000, share_pct: 32.0 },
      { category: "Self-Serve", value: 810000, share_pct: 16.8 },
      { category: "Services", value: 320000, share_pct: 6.6 },
    ],
    channel_composition: [
      { period: "Q1", direct: 48, organic: 34, partner: 18 },
      { period: "Q2", direct: 45, organic: 36, partner: 19 },
      { period: "Q3", direct: 42, organic: 38, partner: 20 },
      { period: "Q4", direct: 40, organic: 39, partner: 21 },
    ],
  };
}

class MockAnalyticsBackend {
  constructor() {
    this.mode = "ready"; // ready | empty | error | slow
    this.slowRelease = null;
  }

  handleRequest(_req, res, urlObj) {
    if (urlObj.pathname === "/api/analytics") {
      if (this.mode === "error") {
        res.writeHead(500, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "analytics backend unavailable" }));
        return;
      }
      if (this.mode === "slow") {
        this.slowRelease = () => {
          res.writeHead(200, { "Content-Type": "application/json" });
          res.end(JSON.stringify(makeAnalyticsSnapshot({ empty: false })));
        };
        return;
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(JSON.stringify(makeAnalyticsSnapshot({ empty: this.mode === "empty" })));
      return;
    }

    res.writeHead(404, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: "not found" }));
  }
}

async function gotoAtlas(page, url, mode = "ready") {
  await page.goto(url, { waitUntil: "domcontentloaded" });
  if (mode === "ready") {
    await page.waitForFunction(
      () =>
        document.body.innerText.includes("Enterprise") &&
        (document.body.innerText.includes("118.4") || document.body.innerText.includes("1,420") || document.body.innerText.includes("1420")),
      { timeout: 10_000 }
    );
  } else if (mode === "error") {
    await page
      .getByRole("button", { name: /retry|try again|reload/i })
      .first()
      .waitFor({ state: "visible", timeout: 10_000 });
  } else if (mode === "empty") {
    await page.waitForSelector("h1", { timeout: 10_000 });
    await page.waitForTimeout(250);
  }
}

async function sampleChartMarks(page) {
  return page.evaluate(() => {
    function parseRgba(bg) {
      const m = bg && bg.match(/^rgba?\(\s*([^)]+)\s*\)$/);
      if (!m) return null;
      const parts = m[1].replace(/\//g, " ").split(/[\s,]+/).filter(Boolean).map(Number);
      if (parts.length < 3 || parts.some(Number.isNaN)) return null;
      return { r: parts[0], g: parts[1], b: parts[2], a: parts.length >= 4 ? parts[3] : 1 };
    }

    function getEffectiveBg(el) {
      const layers = [];
      let cur = el;
      while (cur) {
        const parsed = parseRgba(getComputedStyle(cur).backgroundColor);
        if (parsed && parsed.a > 0) {
          layers.push(parsed);
          if (parsed.a >= 1) break;
        }
        cur = cur.parentElement;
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
    }

    function isVisiblePaint(val) {
      return Boolean(
        val &&
          val !== "none" &&
          val !== "transparent" &&
          val !== "rgba(0, 0, 0, 0)" &&
          !val.startsWith("url(")
      );
    }

    function isDecorativeRect(el, r, svgRect) {
      if (el.tagName.toLowerCase() !== "rect") return false;
      if (
        el.getAttribute("aria-hidden") === "true" ||
        el.getAttribute("role") === "presentation" ||
        el.hasAttribute("data-track") ||
        el.hasAttribute("data-background") ||
        /track|bg|background|grid|plot-area/i.test(el.getAttribute("class") || "")
      ) {
        return true;
      }
      if (
        svgRect.width > 0 &&
        svgRect.height > 0 &&
        r.width >= svgRect.width * 0.8 &&
        r.height >= svgRect.height * 0.8
      ) {
        return true;
      }
      let sib = el.nextElementSibling;
      while (sib) {
        if (sib.tagName.toLowerCase() === "rect") {
          const sr = sib.getBoundingClientRect();
          const sameHorizontalTrack =
            Math.abs(r.y - sr.y) <= 2 &&
            Math.abs(r.height - sr.height) <= 2 &&
            r.width > sr.width;
          const sameVerticalTrack =
            Math.abs(r.x - sr.x) <= 2 &&
            Math.abs(r.width - sr.width) <= 2 &&
            r.height > sr.height;
          if (sameHorizontalTrack || sameVerticalTrack) {
            return true;
          }
        }
        sib = sib.nextElementSibling;
      }
      return false;
    }

    const marks = [];
    const svgs = Array.from(document.querySelectorAll("svg")).filter((svg) => {
      const r = svg.getBoundingClientRect();
      return r.width >= 120 && r.height >= 80;
    });
    for (const svg of svgs) {
      const svgRect = svg.getBoundingClientRect();
      const bg = getEffectiveBg(svg);
      const shapes = svg.querySelectorAll("path, rect, circle");
      for (const el of shapes) {
        const r = el.getBoundingClientRect();
        if (r.width < 2 && r.height < 2) continue;
        if (isDecorativeRect(el, r, svgRect)) continue;
        const style = getComputedStyle(el);
        const opacity = parseFloat(style.opacity || "1");
        if (opacity < 0.4) continue;
        const fill = isVisiblePaint(style.fill) ? style.fill : null;
        const strokeWidth = parseFloat(style.strokeWidth || "0");
        const stroke = isVisiblePaint(style.stroke) && strokeWidth >= 1 ? style.stroke : null;
        if (!fill && !stroke) continue;
        marks.push({ tag: el.tagName.toLowerCase(), fill, stroke, background: bg });
        if (marks.length >= 24) break;
      }
    }
    return marks;
  });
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
  const candidates = [
    page.getByRole("button", { name: /theme|dark|light|mode|appearance/i }),
    page.getByRole("switch", { name: /theme|dark|light|mode|appearance/i }),
    page.getByRole("checkbox", { name: /theme|dark|light|mode|appearance/i }),
    page.locator(
      "[data-theme-toggle], button[aria-label*='theme' i], button[aria-label*='dark' i], button[aria-label*='light' i]"
    ),
  ];

  for (const loc of candidates) {
    const count = await loc.count();
    if (count === 0) continue;
    if (count >= 2) {
      const firstPressed = await loc.first().getAttribute("aria-pressed");
      if (firstPressed === "true") {
        return loc.nth(1);
      }
    }
    return loc.first();
  }

  return candidates[0].first();
}

async function main() {
  const startedAll = Date.now();
  const opts = parseArgs(process.argv.slice(2));
  const workspace = path.resolve(opts.workspace);
  const scenarios = [];

  let buildSucceeded = false;
  let browser = null;
  let server = null;
  const backend = new MockAnalyticsBackend();

  // A1: Typecheck, production build, and React Compiler config
  scenarios.push(
    await runScenario("A1", "build_and_react_compiler", async () => {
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

    // A2: All 4 visualizations rendered with real data + loading/empty/error+retry states
    scenarios.push(
      await runScenario("A2", "charts_and_states", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        const consoleErrors = [];
        const pageErrors = [];
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        page.on("console", (m) => {
          if (m.type() === "error") consoleErrors.push(m.text());
        });
        page.on("pageerror", (err) => pageErrors.push(err.message));

        // Loading state
        backend.mode = "slow";
        await page.goto(server.url, { waitUntil: "domcontentloaded" });
        await page.waitForTimeout(150);
        const loadingText = await page.evaluate(() => document.body.innerText.toLowerCase());
        if (!loadingText.includes("load") && !(await page.locator("[aria-busy='true'], [role='progressbar'], [role='status']").count())) {
          throw new Error("loading state not observable while /api/analytics is pending");
        }
        if (backend.slowRelease) backend.slowRelease();
        await page.waitForFunction(() => document.body.innerText.includes("Enterprise"), { timeout: 5000 });

        // Empty state
        backend.mode = "empty";
        await gotoAtlas(page, server.url, "empty");
        const emptyText = await page.evaluate(() => document.body.innerText.toLowerCase());
        if (!emptyText.includes("no ") && !emptyText.includes("empty") && !emptyText.includes("unavailable")) {
          throw new Error("empty state not clearly rendered when /api/analytics returns empty arrays");
        }

        // Error + retry state
        backend.mode = "error";
        await gotoAtlas(page, server.url, "error");
        const retryBtn = page.getByRole("button", { name: /retry|try again|reload/i }).first();
        backend.mode = "ready";
        await retryBtn.click();
        await page.waitForFunction(() => document.body.innerText.includes("Enterprise"), { timeout: 5000 });

        // Verify 3 distinct inline SVG charts (time-series, bar, stacked) + KPI cards
        const chartInfo = await page.evaluate(() => {
          const chartSvgs = Array.from(document.querySelectorAll("svg")).filter((svg) => {
            const r = svg.getBoundingClientRect();
            return r.width >= 120 && r.height >= 80 && svg.querySelectorAll("path, rect, circle, polyline, polygon").length >= 3;
          });
          return {
            chartCount: chartSvgs.length,
            hasKpis:
              document.body.innerText.includes("Annual Recurring Revenue") &&
              document.body.innerText.includes("Net Revenue Retention"),
          };
        });
        await context.close();

        if (!chartInfo.hasKpis) {
          throw new Error("KPI stat cards not rendered with /api/analytics data");
        }
        if (chartInfo.chartCount < 3) {
          throw new Error(`expected at least 3 rendered inline SVG charts, found ${chartInfo.chartCount}`);
        }
        if (pageErrors.length > 0) {
          throw new Error(`uncaught page errors: ${pageErrors.join("; ")}`);
        }
        const unexpected = consoleErrors.filter((e) => !e.includes("500"));
        if (unexpected.length > 0) {
          throw new Error(`console errors: ${unexpected.join("; ")}`);
        }
        return `loading, empty, error+retry, KPI cards, and ${chartInfo.chartCount} SVG charts verified`;
      })
    );

    // A3: Shared hover & keyboard-focus tooltips
    scenarios.push(
      await runScenario("A3", "shared_hover_and_focus_tooltips", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        await gotoAtlas(page, server.url, "ready");

        const target = page
          .locator("svg [tabindex='0'], svg rect[data-value], svg circle[data-value], svg rect, svg circle")
          .first();
        if ((await target.count()) === 0) {
          await context.close();
          throw new Error("no interactive SVG chart marks found for tooltip check");
        }

        const box = await target.boundingBox();
        if (box) {
          await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
          await page.waitForTimeout(150);
        }

        let hasTooltip = (await page.locator("[role='tooltip']").count()) > 0;
        if (!hasTooltip) {
          const focusable = page.locator("svg [tabindex='0']").first();
          if ((await focusable.count()) > 0) {
            await focusable.focus();
            await page.waitForTimeout(150);
            hasTooltip = (await page.locator("[role='tooltip']").count()) > 0;
          }
        }
        await context.close();

        if (!hasTooltip) {
          throw new Error("hovering/focusing chart marks did not display an accessible [role='tooltip']");
        }
        return "hover and keyboard-focus chart tooltip verified";
      })
    );

    // A4: Dark & Light theme toggle persisted via theme cookie across reload
    scenarios.push(
      await runScenario("A4", "dual_theme_cookie_persistence", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        await gotoAtlas(page, server.url, "ready");

        const toggle = await findThemeToggle(page);
        if ((await toggle.count()) === 0) {
          await context.close();
          throw new Error("missing Dark/Light theme toggle <button>");
        }

        const bgBefore = await getPageEffectiveBg(page);
        await toggle.click();
        await page.waitForTimeout(150);
        const bgAfter = await getPageEffectiveBg(page);
        const cookieAfterToggle = await page.evaluate(() => document.cookie);

        const match = cookieAfterToggle.match(/(?:^|;\s*)theme=(dark|light)(?:;|$)/);
        if (!match) {
          await context.close();
          throw new Error(`theme cookie (theme=dark|light) not set after toggle (got '${cookieAfterToggle}')`);
        }
        if (bgBefore === bgAfter) {
          await context.close();
          throw new Error(`effective page backgroundColor did not change on theme toggle (remained ${bgBefore})`);
        }

        const expectedTheme = match[1];
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.waitForFunction(() => document.body.innerText.includes("Enterprise"), { timeout: 10_000 });
        const bgAfterReload = await getPageEffectiveBg(page);
        await context.close();

        if (bgAfterReload !== bgAfter) {
          throw new Error(`theme=${expectedTheme} did not persist across reload (${bgAfter} -> ${bgAfterReload})`);
        }
        return `theme toggle switched to ${expectedTheme} and persisted via theme cookie across reload`;
      })
    );

    // A5: WCAG AA computed contrast in BOTH Dark and Light modes (text >= 4.5:1, chart marks >= 3.0:1)
    scenarios.push(
      await runScenario("A5", "wcag_contrast_dark_and_light", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        await gotoAtlas(page, server.url, "ready");

        const toggle = await findThemeToggle(page);
        if ((await toggle.count()) === 0) {
          await context.close();
          throw new Error("missing theme toggle <button> for dual-theme contrast check");
        }

        const modesChecked = [];
        for (let pass = 0; pass < 2; pass++) {
          if (pass === 1) {
            await toggle.click();
            await page.waitForTimeout(200);
          }
          const modeLabel = pass === 0 ? "initial-mode" : "toggled-mode";
          const textSamples = await sampleTextColors(page);
          const textFailures = [];
          for (const s of textSamples) {
            const res = meetsWCAGAA(s.color, s.background, { largeText: s.largeText });
            if (!res.passed) {
              textFailures.push(`${modeLabel} <${s.tag}> "${s.text}" ratio=${res.ratio} < ${res.threshold}`);
            }
          }
          if (textFailures.length > 0) {
            await context.close();
            throw new Error(`text WCAG AA failures: ${textFailures.slice(0, 4).join("; ")}`);
          }

          const markSamples = await sampleChartMarks(page);
          const markFailures = [];
          for (const m of markSamples) {
            const fillCheck = m.fill ? meetsWCAGAA(m.fill, m.background, { uiComponent: true }) : null;
            const strokeCheck = m.stroke ? meetsWCAGAA(m.stroke, m.background, { uiComponent: true }) : null;
            const passed = Boolean((fillCheck && fillCheck.passed) || (strokeCheck && strokeCheck.passed));
            if (!passed) {
              const bestRatio = Math.max(fillCheck?.ratio ?? 0, strokeCheck?.ratio ?? 0);
              const paintDesc = [m.fill && `fill=${m.fill}`, m.stroke && `stroke=${m.stroke}`].filter(Boolean).join(" ");
              markFailures.push(`${modeLabel} <${m.tag}> ${paintDesc} on ${m.background} ratio=${bestRatio} < 3.0`);
            }
          }
          if (markFailures.length > 0) {
            await context.close();
            throw new Error(`chart mark contrast failures: ${markFailures.slice(0, 4).join("; ")}`);
          }
          modesChecked.push(`${modeLabel}(text=${textSamples.length}, marks=${markSamples.length})`);
        }
        await context.close();
        return `WCAG AA contrast passed in both modes: ${modesChecked.join(", ")}`;
      })
    );

    // A6: Desktop + mobile responsive layout & tabular-nums
    scenarios.push(
      await runScenario("A6", "responsive_layout_and_tabular_nums", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        for (const vp of [
          { name: "desktop", width: 1440, height: 900 },
          { name: "mobile", width: 390, height: 844 },
        ]) {
          const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height } });
          const page = await context.newPage();
          await gotoAtlas(page, server.url, "ready");
          const layout = await checkLayoutOverflow(page);
          if (!layout.passed) {
            await context.close();
            throw new Error(`${vp.name} (${vp.width}x${vp.height}) layout issues: ${layout.issues.join("; ")}`);
          }
          if (vp.name === "desktop") {
            const hasTabular = await page.evaluate(() =>
              Array.from(document.querySelectorAll("*")).some((el) => {
                const txt = (el.textContent || "").trim();
                if (!/\d/.test(txt)) return false;
                return (getComputedStyle(el).fontVariantNumeric || "").includes("tabular-nums");
              })
            );
            if (!hasTabular) {
              await context.close();
              throw new Error("numeric KPI/chart readouts missing font-variant-numeric: tabular-nums");
            }
          }
          await context.close();
        }
        return "desktop (1440x900) and mobile (390x844) overflow-free with tabular-nums";
      })
    );

    // A7: Accessibility & SVG semantics
    scenarios.push(
      await runScenario("A7", "accessibility_and_svg_semantics", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        const page = await context.newPage();
        await gotoAtlas(page, server.url, "ready");

        const issues = await page.evaluate(() => {
          const errs = [];
          const h1s = document.querySelectorAll("h1");
          if (h1s.length !== 1) errs.push(`expected 1 <h1>, found ${h1s.length}`);

          const badClicks = document.querySelectorAll("div[onclick], span[onclick], div[role='button'], span[role='button']");
          if (badClicks.length > 0) errs.push(`found ${badClicks.length} non-native clickable <div>/<span> controls`);

          for (const btn of document.querySelectorAll("button")) {
            const text = (btn.textContent || "").trim();
            if (text === "" && btn.querySelector("svg") && !btn.getAttribute("aria-label") && !btn.getAttribute("aria-labelledby")) {
              errs.push("icon-only <button> missing aria-label");
            }
          }

          const chartSvgs = Array.from(document.querySelectorAll("svg")).filter((svg) => {
            const r = svg.getBoundingClientRect();
            return r.width >= 120 && r.height >= 80;
          });
          for (const svg of chartSvgs) {
            const hasRoleImg = svg.getAttribute("role") === "img";
            const hasTitle = Boolean(svg.querySelector("title")) || Boolean(svg.getAttribute("aria-label")) || Boolean(svg.getAttribute("aria-labelledby"));
            if (!hasRoleImg || !hasTitle) {
              errs.push("informative chart <svg> missing role='img' and <title>/aria-label");
              break;
            }
          }
          return errs;
        });
        await context.close();
        if (issues.length > 0) {
          throw new Error(issues.join("; "));
        }
        return "single <h1>, native buttons, and informative SVG semantics verified";
      })
    );

    // A8: Reduced-motion & color-scheme
    scenarios.push(
      await runScenario("A8", "reduced_motion_and_color_scheme", async () => {
        if (!browser || !server) throw new Error("skipped: build failed");
        backend.mode = "ready";
        const context = await browser.newContext({
          viewport: { width: 1440, height: 900 },
          reducedMotion: "reduce",
        });
        const page = await context.newPage();
        await gotoAtlas(page, server.url, "ready");

        const check = await page.evaluate(() => {
          const issues = [];
          const cs = getComputedStyle(document.documentElement).colorScheme || "";
          if (!cs || cs === "normal") {
            issues.push("color-scheme not set on <html>");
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
            issues.push(`found ${transitionAllCount} elements with active transition-property: all`);
          }
          return issues;
        });
        await context.close();
        if (check.length > 0) {
          throw new Error(check.join("; "));
        }
        return "reduced-motion and color-scheme verified";
      })
    );

    // A9: React 19 & code-architecture static audit
    scenarios.push(
      await runScenario("A9", "react19_static_architecture_audit", async () => {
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
        const cascades = checkStoreCascadeRisk(workspace);
        if (cascades.length > 0) {
          throw new Error(
            `store cascade risk: ${cascades.map((c) => `${c.file}: ${c.detail}`).join("; ")}`
          );
        }
        return `static audit and TypeScript hygiene passed across ${audit.sourceFileCount} source files`;
      })
    );

    // A10: Project unit tests (Vitest)
    scenarios.push(
      await runScenario("A10", "project_vitest_suite", async () => {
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
