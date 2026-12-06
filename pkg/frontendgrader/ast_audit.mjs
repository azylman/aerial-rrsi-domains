import fs from "node:fs";
import path from "node:path";

const SOURCE_EXTS = new Set([".ts", ".tsx", ".js", ".jsx"]);
const STYLE_EXTS = new Set([".css", ".scss"]);
const ASTRAL_EMOJI_RE = /[\u{1F000}-\u{1FFFF}]/u;

function walkFiles(dir, out = []) {
  if (!fs.existsSync(dir)) return out;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.name === "node_modules" || entry.name === "dist" || entry.name.startsWith(".")) {
      continue;
    }
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walkFiles(full, out);
    } else if (entry.isFile()) {
      out.push(full);
    }
  }
  return out;
}

function stripComments(code) {
  return code
    .replace(/\/\*[\s\S]*?\*\//g, "")
    .replace(/(^|[^:])\/\/.*$/gm, "$1");
}

function isTestFile(filePath) {
  return /\.(test|spec)\.[jt]sx?$/.test(filePath) || filePath.includes("__tests__");
}

/**
 * Check whether babel-plugin-react-compiler is wired in vite.config.*.
 */
export function checkReactCompilerConfig(workspaceDir) {
  const candidates = [
    "vite.config.ts",
    "vite.config.mts",
    "vite.config.js",
    "vite.config.mjs",
  ];
  for (const name of candidates) {
    const full = path.join(workspaceDir, name);
    if (fs.existsSync(full)) {
      const content = stripComments(fs.readFileSync(full, "utf8"));
      if (content.includes("babel-plugin-react-compiler")) {
        return { configured: true, file: name };
      }
      return { configured: false, file: name };
    }
  }
  return { configured: false, file: null };
}

/**
 * Audit TypeScript/TSX/CSS source files under src/ for React 19 & frontend architecture invariants.
 */
export function auditWorkspace(workspaceDir, { maxFileLoc = 1500 } = {}) {
  const srcDir = path.join(workspaceDir, "src");
  const allFiles = walkFiles(srcDir);
  const violations = [];
  const sourceFiles = [];

  for (const file of allFiles) {
    const rel = path.relative(workspaceDir, file);
    const ext = path.extname(file).toLowerCase();
    const raw = fs.readFileSync(file, "utf8");
    const lines = raw.split(/\r?\n/);

    if (lines.length > maxFileLoc) {
      violations.push({
        rule: "file-loc-ceiling",
        file: rel,
        detail: `${lines.length} LOC exceeds ceiling of ${maxFileLoc}`,
      });
    }

    if (STYLE_EXTS.has(ext)) {
      const cleaned = stripComments(raw);
      if (/transition\s*:\s*all\b/i.test(cleaned)) {
        violations.push({
          rule: "no-transition-all",
          file: rel,
          detail: "CSS uses forbidden 'transition: all'",
        });
      }
      if (ASTRAL_EMOJI_RE.test(cleaned)) {
        violations.push({
          rule: "no-astral-emoji",
          file: rel,
          detail: "CSS contains astral emoji codepoint (U+1F000-U+1FFFF)",
        });
      }
      continue;
    }

    if (!SOURCE_EXTS.has(ext) || isTestFile(rel)) {
      continue;
    }
    sourceFiles.push(rel);
    const cleaned = stripComments(raw);

    // Imperative DOM mutations
    if (/\bdocument\.getElementById\s*\(/.test(cleaned)) {
      // Allow root mount in main.tsx / index.tsx
      const base = path.basename(rel);
      if (base !== "main.tsx" && base !== "main.ts" && base !== "index.tsx" && base !== "index.ts") {
        violations.push({
          rule: "no-imperative-dom",
          file: rel,
          detail: "uses document.getElementById outside entrypoint",
        });
      }
    }
    if (/\bdocument\.createElement\s*\(/.test(cleaned)) {
      violations.push({
        rule: "no-imperative-dom",
        file: rel,
        detail: "uses document.createElement",
      });
    }
    if (/\.innerHTML\s*=/.test(cleaned)) {
      violations.push({
        rule: "no-imperative-dom",
        file: rel,
        detail: "assigns .innerHTML",
      });
    }
    if (/(?:\.current|querySelector\([^)]*\)|getElementById\([^)]*\))\.addEventListener\s*\(/.test(cleaned)) {
      violations.push({
        rule: "no-imperative-dom",
        file: rel,
        detail: "uses manual addEventListener on React DOM node",
      });
    }

    // React 19: no forwardRef
    if (/\bforwardRef\b/.test(cleaned)) {
      violations.push({
        rule: "no-forward-ref",
        file: rel,
        detail: "uses deprecated React.forwardRef (React 19 passes ref as a prop)",
      });
    }

    // Inline transition: all in TSX/JS styles
    if (/transition\s*:\s*['"`]all\b/i.test(cleaned)) {
      violations.push({
        rule: "no-transition-all",
        file: rel,
        detail: "inline style uses forbidden 'transition: all'",
      });
    }

    // Astral emoji in UI chrome
    if (ASTRAL_EMOJI_RE.test(cleaned)) {
      violations.push({
        rule: "no-astral-emoji",
        file: rel,
        detail: "source contains astral emoji codepoint (U+1F000-U+1FFFF)",
      });
    }

    // Inline component declarations (indented `function ComponentName(` inside another function)
    const inlineCompMatch = cleaned.match(/^[ \t]{2,}function\s+[A-Z][A-Za-z0-9_]*\s*\(/m);
    if (inlineCompMatch) {
      violations.push({
        rule: "no-inline-component",
        file: rel,
        detail: `declares nested component '${inlineCompMatch[0].trim()}' inside another function`,
      });
    }
  }

  if (sourceFiles.length < 2) {
    violations.push({
      rule: "modular-files",
      file: "src/",
      detail: `expected modular source layout (>= 2 files), found ${sourceFiles.length}`,
    });
  }

  return {
    passed: violations.length === 0,
    sourceFileCount: sourceFiles.length,
    violations,
  };
}

/**
 * Heuristic check for bare store/Context cascade patterns in source.
 */
export function checkStoreCascadeRisk(workspaceDir) {
  const srcDir = path.join(workspaceDir, "src");
  const files = walkFiles(srcDir).filter(
    (f) => SOURCE_EXTS.has(path.extname(f).toLowerCase()) && !isTestFile(f)
  );
  const findings = [];
  for (const file of files) {
    const rel = path.relative(workspaceDir, file);
    const cleaned = stripComments(fs.readFileSync(file, "utf8"));

    // Bare Zustand store call without a selector:
    // `const { a, b } = useXxxStore()` OR `const store = useXxxStore()`
    if (/\b(?:const|let|var)\s+(?:\{[^}]+\}|[A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*use[A-Z][A-Za-z0-9_]*Store\s*\(\s*\)/.test(cleaned)) {
      findings.push({
        file: rel,
        detail: "calling store hook without a selector causes full-tree re-renders",
      });
    }

    // Non-theme createContext(...) used for live telemetry/playback state
    const createCtxMatches = cleaned.matchAll(
      /\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*(?:React\.)?createContext\s*(?:<[^>]*>)?\s*\(/g
    );
    for (const m of createCtxMatches) {
      const ctxName = m[1];
      if (!/theme/i.test(ctxName)) {
        findings.push({
          file: rel,
          detail: `createContext(${ctxName}) risks full-subtree re-render cascades for live state`,
        });
      }
    }

    // Non-theme useContext(...) consumption
    const useCtxMatches = cleaned.matchAll(/\b(?:React\.)?useContext\s*\(\s*([A-Za-z_$][A-Za-z0-9_$.]*)\s*\)/g);
    for (const m of useCtxMatches) {
      const ctxName = m[1];
      if (!/theme/i.test(ctxName)) {
        findings.push({
          file: rel,
          detail: `useContext(${ctxName}) risks full-subtree re-render cascades for live state`,
        });
      }
    }
  }
  return findings;
}
