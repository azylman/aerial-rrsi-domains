import fs from "node:fs";
import http from "node:http";
import path from "node:path";

const MIME_TYPES = {
  ".html": "text/html; charset=utf-8",
  ".js": "application/javascript; charset=utf-8",
  ".mjs": "application/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
};

/**
 * Launch headless Chromium with Kubernetes-safe flags (no-sandbox, no /dev/shm, no GPU).
 */
export async function launchBrowser() {
  const { chromium } = await import("playwright");
  return chromium.launch({
    headless: true,
    args: ["--no-sandbox", "--disable-dev-shm-usage", "--disable-gpu"],
  });
}

/**
 * Start an HTTP server serving built static assets from distDir and delegating /api/* to apiHandler.
 */
export async function startAppServer({ distDir, apiHandler }) {
  const resolvedDist = path.resolve(distDir);
  const server = http.createServer((req, res) => {
    const urlObj = new URL(req.url || "/", "http://127.0.0.1");
    if (urlObj.pathname.startsWith("/api/") && apiHandler) {
      apiHandler(req, res, urlObj);
      return;
    }

    let relPath = decodeURIComponent(urlObj.pathname);
    if (relPath === "/") relPath = "/index.html";
    let filePath = path.join(resolvedDist, relPath);
    if (!filePath.startsWith(resolvedDist) || !fs.existsSync(filePath) || fs.statSync(filePath).isDirectory()) {
      filePath = path.join(resolvedDist, "index.html");
    }

    if (!fs.existsSync(filePath)) {
      res.writeHead(404, { "Content-Type": "text/plain" });
      res.end("Not Found");
      return;
    }

    const ext = path.extname(filePath).toLowerCase();
    res.writeHead(200, { "Content-Type": MIME_TYPES[ext] || "application/octet-stream" });
    fs.createReadStream(filePath).pipe(res);
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const addr = server.address();
  const port = typeof addr === "object" && addr ? addr.port : 0;

  return {
    port,
    url: `http://127.0.0.1:${port}`,
    close: () => new Promise((resolve) => server.close(() => resolve())),
  };
}

/**
 * Check horizontal scroll overflow and card bounding-box overlap on the current viewport.
 */
export async function checkLayoutOverflow(page) {
  return page.evaluate(() => {
    const doc = document.documentElement;
    const horizontalOverflow = doc.scrollWidth > doc.clientWidth + 1;
    const issues = [];
    if (horizontalOverflow) {
      issues.push(`horizontal overflow: scrollWidth=${doc.scrollWidth} > clientWidth=${doc.clientWidth}`);
    }

    const cards = Array.from(document.querySelectorAll("section, article, [data-widget]"))
      .filter((el) => {
        const r = el.getBoundingClientRect();
        return r.width > 0 && r.height > 0 && !el.closest("[role='dialog']");
      });

    for (const el of cards) {
      const r = el.getBoundingClientRect();
      if (r.right > doc.clientWidth + 2) {
        issues.push(`element <${el.tagName.toLowerCase()}> overflows right edge (${Math.round(r.right)} > ${doc.clientWidth})`);
      }
    }

    return {
      passed: issues.length === 0,
      scrollWidth: doc.scrollWidth,
      clientWidth: doc.clientWidth,
      issues,
    };
  });
}

/**
 * Sample visible text elements and return their computed foreground and effective background colors.
 */
export async function sampleTextColors(page) {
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

    const samples = [];
    const nodes = document.querySelectorAll("h1, h2, h3, p, span, button, a, label, th, td, time");
    for (const el of nodes) {
      const rect = el.getBoundingClientRect();
      if (rect.width === 0 || rect.height === 0) continue;
      const text = (el.textContent || "").trim();
      if (!text) continue;
      const style = getComputedStyle(el);
      if (style.visibility === "hidden" || style.display === "none" || Number(style.opacity) === 0) {
        continue;
      }
      const fontSize = parseFloat(style.fontSize) || 16;
      const fontWeight = parseInt(style.fontWeight, 10) || 400;
      const largeText = fontSize >= 24 || (fontSize >= 18.66 && fontWeight >= 700);
      samples.push({
        tag: el.tagName.toLowerCase(),
        text: text.slice(0, 40),
        color: style.color,
        background: getEffectiveBg(el),
        largeText,
      });
      if (samples.length >= 40) break;
    }
    return samples;
  });
}

/**
 * Measure Long Tasks (> 50ms) during an asynchronous action using PerformanceObserver.
 */
export async function measureLongTasks(page, actionFn) {
  await page.evaluate(() => {
    window.__rrsiLongTasks = [];
    if (typeof PerformanceObserver !== "undefined") {
      try {
        const obs = new PerformanceObserver((list) => {
          for (const entry of list.getEntries()) {
            window.__rrsiLongTasks.push({
              name: entry.name,
              duration: entry.duration,
            });
          }
        });
        obs.observe({ type: "longtask", buffered: false });
        window.__rrsiLongTaskObs = obs;
      } catch {
        // longtask unsupported
      }
    }
  });

  await actionFn();

  return page.evaluate(() => {
    if (window.__rrsiLongTaskObs) {
      window.__rrsiLongTaskObs.disconnect();
    }
    return window.__rrsiLongTasks || [];
  });
}

/**
 * Install a React 19 Fiber commit probe via context.addInitScript BEFORE React boots.
 * Wraps or defines window.__REACT_DEVTOOLS_GLOBAL_HOOK__ to count FunctionComponent
 * commits while window.__rrsiRecordingRenders is true.
 */
export async function installReactRenderProbe(context) {
  await context.addInitScript(() => {
    window.__rrsiRecordingRenders = false;
    window.__rrsiRenderCounts = new WeakMap();
    window.__rrsiTotalCommits = 0;

    function recordFiberTree(root) {
      if (!window.__rrsiRecordingRenders || !root || !root.current) return;
      window.__rrsiTotalCommits++;
      const stack = [root.current];
      while (stack.length > 0) {
        const fiber = stack.pop();
        if (!fiber) continue;
        if (fiber.sibling) stack.push(fiber.sibling);
        if (fiber.child) stack.push(fiber.child);

        // FunctionComponent=0, ForwardRef=11, MemoComponent=14, SimpleMemoComponent=15
        if (fiber.tag === 0 || fiber.tag === 11 || fiber.tag === 14 || fiber.tag === 15) {
          const performedWork = (fiber.flags & 1) !== 0;
          const hadDuration = typeof fiber.actualDuration === "number" && fiber.actualDuration > 0;
          if ((performedWork || hadDuration) && fiber.type && (typeof fiber.type === "function" || typeof fiber.type === "object")) {
            const prev = window.__rrsiRenderCounts.get(fiber.type) || 0;
            window.__rrsiRenderCounts.set(fiber.type, prev + 1);
          }
        }
      }
    }

    const existing = window.__REACT_DEVTOOLS_GLOBAL_HOOK__;
    if (existing && typeof existing === "object") {
      const origOnCommit = existing.onCommitFiberRoot;
      existing.onCommitFiberRoot = function (id, root, ...rest) {
        try {
          recordFiberTree(root);
        } catch {
          // ignore probe errors
        }
        if (typeof origOnCommit === "function") {
          return origOnCommit.call(this, id, root, ...rest);
        }
      };
    } else {
      window.__REACT_DEVTOOLS_GLOBAL_HOOK__ = {
        supportsFiber: true,
        renderers: new Map(),
        inject: () => 1,
        onCommitFiberRoot: (_id, root) => {
          try {
            recordFiberTree(root);
          } catch {
            // ignore probe errors
          }
        },
        onCommitFiberUnmount: () => {},
        onPostCommitFiberRoot: () => {},
      };
    }
  });
}

/**
 * Locate an untouched sibling DOM node via finderFnSource, resolve its nearest non-host
 * FunctionComponent fiber, run actionFn while recording React commits and DOM mutations,
 * and return { found, componentName, renders, mutations, totalCommits }.
 */
export async function locateComponentRenderCount(page, finderFnSource, actionFn) {
  const fnStr = typeof finderFnSource === "function" ? finderFnSource.toString() : String(finderFnSource);
  const setup = await page.evaluate((src) => {
    const finder = new Function(`return (${src})();`);
    const el = finder();
    if (!el) return { found: false, componentName: null };

    // Attach MutationObserver as a belt-and-suspenders check alongside Fiber commits
    window.__rrsiSiblingMutations = 0;
    window.__rrsiSiblingObs = new MutationObserver((list) => {
      window.__rrsiSiblingMutations += list.length;
    });
    window.__rrsiSiblingObs.observe(el, {
      childList: true,
      subtree: true,
      characterData: true,
      attributes: true,
    });

    // Walk up DOM to find __reactFiber$*
    let fiber = null;
    let domCur = el;
    while (domCur && !fiber) {
      const key = Object.keys(domCur).find((k) => k.startsWith("__reactFiber$"));
      if (key) {
        fiber = domCur[key];
        break;
      }
      domCur = domCur.parentElement;
    }

    // Collect FunctionComponent fibers up the return chain
    const fnFibers = [];
    let cur = fiber;
    while (cur) {
      if ((cur.tag === 0 || cur.tag === 11 || cur.tag === 14 || cur.tag === 15) && cur.type) {
        fnFibers.push(cur);
      }
      cur = cur.return;
    }

    // Pick the nearest component wrapping this widget (stopping before App if deeper components exist)
    const target = fnFibers[0] || null;
    window.__rrsiTargetFiberType = target ? target.type : null;
    const rawName =
      target?.type?.displayName ||
      target?.type?.name ||
      target?.type?.type?.displayName ||
      target?.type?.type?.name ||
      "Anonymous";

    window.__rrsiRenderCounts = new WeakMap();
    window.__rrsiTotalCommits = 0;
    window.__rrsiRecordingRenders = true;
    return { found: true, componentName: rawName };
  }, fnStr);

  if (!setup.found) {
    return { found: false, componentName: null, renders: 0, mutations: 0, totalCommits: 0 };
  }

  await actionFn();

  const result = await page.evaluate(() => {
    window.__rrsiRecordingRenders = false;
    if (window.__rrsiSiblingObs) {
      window.__rrsiSiblingObs.disconnect();
      window.__rrsiSiblingObs = null;
    }
    const renders = window.__rrsiTargetFiberType
      ? window.__rrsiRenderCounts.get(window.__rrsiTargetFiberType) || 0
      : 0;
    return {
      renders,
      mutations: window.__rrsiSiblingMutations || 0,
      totalCommits: window.__rrsiTotalCommits || 0,
    };
  });

  return {
    found: true,
    componentName: setup.componentName,
    ...result,
  };
}
