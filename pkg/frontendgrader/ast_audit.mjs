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

/**
 * Strip JSONC comments and trailing commas so tsconfig.json can be parsed with JSON.parse.
 */
function parseJsonc(raw) {
  const cleaned = stripComments(raw).replace(/,\s*([}\]])/g, "$1");
  return JSON.parse(cleaned);
}

/**
 * Verify tsconfig.json enables strict TypeScript compiler flags for Vite + React apps.
 */
export function checkStrictTsConfig(workspaceDir) {
  const required = [
    "strict",
    "noUncheckedIndexedAccess",
    "exactOptionalPropertyTypes",
    "verbatimModuleSyntax",
    "moduleResolution",
  ];
  const full = path.join(workspaceDir, "tsconfig.json");
  if (!fs.existsSync(full)) {
    return { passed: false, file: null, missing: required };
  }

  let parsed;
  try {
    parsed = parseJsonc(fs.readFileSync(full, "utf8"));
  } catch {
    return { passed: false, file: "tsconfig.json", missing: ["invalid-json"] };
  }

  const opts = (parsed && typeof parsed === "object" && parsed.compilerOptions) || {};
  const missing = [];
  if (opts.strict !== true) missing.push("strict");
  if (opts.noUncheckedIndexedAccess !== true) missing.push("noUncheckedIndexedAccess");
  if (opts.exactOptionalPropertyTypes !== true) missing.push("exactOptionalPropertyTypes");
  if (opts.verbatimModuleSyntax !== true) missing.push("verbatimModuleSyntax");
  if (String(opts.moduleResolution || "").toLowerCase() !== "bundler") {
    missing.push("moduleResolution");
  }

  return {
    passed: missing.length === 0,
    file: "tsconfig.json",
    missing,
  };
}

const TS_EXTS = new Set([".ts", ".tsx"]);
const EXPLICIT_ANY_RE =
  /:\s*any\b|<any>|,\s*any\b|\bany\[\]|Array<any>|Promise<any>|\bas\s+any\b/;
const DIRECT_UNSAFE_CAST_RE =
  /(?:\b(?:await\s+)?[A-Za-z0-9_.$]+\.json\(\)|JSON\.parse\([^)]*\))\s*\)?\s*as\s+(?!unknown\b|const\b)[A-Za-z_]/;
const TYPED_UNTRUSTED_ASSIGN_RE =
  /\b(?:const|let|var)\s+[A-Za-z_$][A-Za-z0-9_$]*\s*:\s*(?!unknown\b)[A-Za-z_][A-Za-z0-9_<>,\s\[\]|&]*=\s*(?:await\s+)?(?:[A-Za-z0-9_.$]+\.json\(\)|JSON\.parse\()/;
const DOUBLE_CAST_RE = /\bas\s+unknown\s+as\b/;
const UNTRUSTED_VAR_ASSIGN_RE =
  /\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)(?:\s*:\s*[^=]+)?\s*=\s*(?:await\s+)?(?:[A-Za-z0-9_.$]+\.json\(\)|JSON\.parse\()/g;
const USE_STATE_DECL_RE =
  /\b(?:const|let|var)\s*\[\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:,\s*[A-Za-z_$][A-Za-z0-9_$]*)?\s*\]\s*=\s*(?:React\.)?useState\b/g;
const VITE_CLIENT_SECRET_SRC_RE =
  /\bimport\.meta\.env\.VITE_[A-Z0-9_]*(?:SECRET|TOKEN|PRIVATE_KEY|PASSWORD|API_KEY)\b/;
const VITE_CLIENT_SECRET_ENV_RE =
  /^\s*VITE_[A-Z0-9_]*(?:SECRET|TOKEN|PRIVATE_KEY|PASSWORD|API_KEY)\s*=/m;

function escapeRegExp(str) {
  return str.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function hasUnsafeBoundaryCast(cleaned) {
  if (
    DIRECT_UNSAFE_CAST_RE.test(cleaned) ||
    TYPED_UNTRUSTED_ASSIGN_RE.test(cleaned) ||
    DOUBLE_CAST_RE.test(cleaned)
  ) {
    return true;
  }
  for (const m of cleaned.matchAll(UNTRUSTED_VAR_ASSIGN_RE)) {
    const varName = m[1];
    const castRe = new RegExp(
      `\\b${escapeRegExp(varName)}\\s+as\\s+(?!unknown\\b|const\\b)[A-Za-z_]`
    );
    if (castRe.test(cleaned)) {
      return true;
    }
  }
  return false;
}

function hasBooleanStateSoup(cleaned) {
  let hasLoading = false;
  let hasError = false;
  let hasData = false;
  for (const m of cleaned.matchAll(USE_STATE_DECL_RE)) {
    const name = m[1];
    if (/^(?:is)?loading$|[a-z]Loading$/i.test(name)) {
      hasLoading = true;
    } else if (/^(?:err|error|hasError|isError)$|[a-z]Error$/i.test(name)) {
      hasError = true;
    } else {
      hasData = true;
    }
  }
  return hasLoading && hasError && hasData;
}

/**
 * Audit TypeScript source files and .env* files for explicit any, unsafe boundary casts,
 * boolean state soup, and client-exposed VITE_* secrets.
 */
export function auditTypeScriptHygiene(workspaceDir) {
  const violations = [];
  const srcDir = path.join(workspaceDir, "src");
  const files = walkFiles(srcDir).filter(
    (f) => TS_EXTS.has(path.extname(f).toLowerCase()) && !isTestFile(f)
  );

  for (const file of files) {
    const rel = path.relative(workspaceDir, file);
    const cleaned = stripComments(fs.readFileSync(file, "utf8"));

    if (EXPLICIT_ANY_RE.test(cleaned)) {
      violations.push({
        rule: "no-explicit-any",
        file: rel,
        detail: "uses explicit 'any' type annotation or cast",
      });
    }
    if (hasUnsafeBoundaryCast(cleaned)) {
      violations.push({
        rule: "no-unsafe-boundary-cast",
        file: rel,
        detail: "uses unsafe type assertion at JSON/response boundary",
      });
    }
    if (hasBooleanStateSoup(cleaned)) {
      violations.push({
        rule: "no-boolean-state-soup",
        file: rel,
        detail: "declares separate loading, error, and data useState hooks instead of a discriminated union",
      });
    }
    if (VITE_CLIENT_SECRET_SRC_RE.test(cleaned)) {
      violations.push({
        rule: "no-vite-client-secret",
        file: rel,
        detail: "references secret-like VITE_* environment variable in client code",
      });
    }
  }

  if (fs.existsSync(workspaceDir)) {
    for (const entry of fs.readdirSync(workspaceDir, { withFileTypes: true })) {
      if (!entry.isFile() || !entry.name.startsWith(".env")) continue;
      const raw = fs.readFileSync(path.join(workspaceDir, entry.name), "utf8");
      const nonComment = raw
        .split(/\r?\n/)
        .filter((line) => !line.trim().startsWith("#"))
        .join("\n");
      if (VITE_CLIENT_SECRET_ENV_RE.test(nonComment)) {
        violations.push({
          rule: "no-vite-client-secret",
          file: entry.name,
          detail: "defines secret-like VITE_* variable in env file",
        });
      }
    }
  }

  return {
    passed: violations.length === 0,
    violations,
  };
}

/**
 * Verify Vite production output emits >= 2 JS chunks and src/ uses React.lazy or dynamic import().
 */
export function checkCodeSplitting(workspaceDir) {
  const assetsDir = path.join(workspaceDir, "dist", "assets");
  let jsChunkCount = 0;
  if (fs.existsSync(assetsDir)) {
    jsChunkCount = fs
      .readdirSync(assetsDir, { withFileTypes: true })
      .filter((e) => e.isFile() && e.name.endsWith(".js")).length;
  }

  const srcDir = path.join(workspaceDir, "src");
  const srcFiles = walkFiles(srcDir).filter(
    (f) => SOURCE_EXTS.has(path.extname(f).toLowerCase()) && !isTestFile(f)
  );
  let hasLazyImport = false;
  for (const file of srcFiles) {
    const cleaned = stripComments(fs.readFileSync(file, "utf8"));
    if (/\b(?:React\.)?lazy\s*\(|(?<![A-Za-z0-9_.$])import\s*\(/.test(cleaned)) {
      hasLazyImport = true;
      break;
    }
  }

  const passed = jsChunkCount >= 2 && hasLazyImport;
  let detail;
  if (passed) {
    detail = `found ${jsChunkCount} JS chunks in dist/assets and lazy/dynamic import in src/`;
  } else {
    const reasons = [];
    if (jsChunkCount < 2) reasons.push(`expected >= 2 JS chunks in dist/assets, found ${jsChunkCount}`);
    if (!hasLazyImport) reasons.push("no React.lazy() or dynamic import() found in src/");
    detail = reasons.join("; ");
  }

  return {
    passed,
    jsChunkCount,
    hasLazyImport,
    detail,
  };
}
