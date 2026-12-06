import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import {
  auditTypeScriptHygiene,
  auditWorkspace,
  checkCodeSplitting,
  checkReactCompilerConfig,
  checkStoreCascadeRisk,
  checkStrictTsConfig,
} from "./ast_audit.mjs";

function makeWorkspace(files) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "fg-audit-"));
  for (const [rel, content] of Object.entries(files)) {
    const full = path.join(dir, rel);
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, content, "utf8");
  }
  return dir;
}

test("auditWorkspace passes on clean modular React 19 code", () => {
  const dir = makeWorkspace({
    "vite.config.ts": `import react from "@vitejs/plugin-react";
export default { plugins: [react({ babel: { plugins: ["babel-plugin-react-compiler"] } })] };`,
    "src/main.tsx": `import { createRoot } from "react-dom/client";
import { App } from "./App";
createRoot(document.getElementById("root")!).render(<App />);`,
    "src/App.tsx": `export function App() { return <main><h1>Prism</h1></main>; }`,
    "src/styles.css": `.card { transition: opacity 150ms ease; }`,
  });

  try {
    assert.equal(checkReactCompilerConfig(dir).configured, true);
    const res = auditWorkspace(dir);
    assert.equal(res.passed, true, JSON.stringify(res.violations));
    assert.equal(checkStoreCascadeRisk(dir).length, 0);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("auditWorkspace catches forwardRef, imperative DOM, transition: all, astral emoji, and bare store destructuring", () => {
  const dir = makeWorkspace({
    "vite.config.ts": `export default {};`,
    "src/Bad.tsx": `import { forwardRef } from "react";
export const Bad = forwardRef((props, ref) => {
  const { a, b } = useMetricsStore();
  document.createElement("div");
  return <div title="🔥">{a}{b}</div>;
});`,
    "src/Other.tsx": `export function Other() {
  function NestedCard() { return <div />; }
  return <NestedCard />;
}`,
    "src/bad.css": `.btn { transition: all 0.2s ease; }`,
  });

  try {
    assert.equal(checkReactCompilerConfig(dir).configured, false);
    const res = auditWorkspace(dir);
    assert.equal(res.passed, false);
    const rules = new Set(res.violations.map((v) => v.rule));
    assert.ok(rules.has("no-forward-ref"));
    assert.ok(rules.has("no-imperative-dom"));
    assert.ok(rules.has("no-astral-emoji"));
    assert.ok(rules.has("no-transition-all"));
    assert.ok(rules.has("no-inline-component"));

    const cascade = checkStoreCascadeRisk(dir);
    assert.equal(cascade.length, 1);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("checkStoreCascadeRisk catches assigned store calls and non-theme Context while allowing selectors and ThemeContext", () => {
  const dir = makeWorkspace({
    "src/Good.tsx": `import { createContext, useContext } from "react";
const ThemeContext = createContext("dark");
export function Good() {
  const theme = useContext(ThemeContext);
  const cpu = useMetricsStore((s) => s.cpu);
  return <div>{theme}{cpu}</div>;
}`,
    "src/BadStoreAssign.tsx": `export function BadStoreAssign() {
  const store = useMetricsStore();
  return <div>{store.cpu}</div>;
}`,
    "src/BadContext.tsx": `import { createContext, useContext } from "react";
const TelemetryContext = createContext(null);
export function BadContext() {
  const data = useContext(TelemetryContext);
  return <div>{String(data)}</div>;
}`,
  });

  try {
    const findings = checkStoreCascadeRisk(dir);
    const files = findings.map((f) => f.file);
    assert.ok(!files.includes("src/Good.tsx"), `unexpected finding on Good.tsx: ${JSON.stringify(findings)}`);
    assert.ok(files.includes("src/BadStoreAssign.tsx"), "expected BadStoreAssign.tsx to be flagged");
    assert.ok(
      findings.some((f) => f.file === "src/BadContext.tsx" && f.detail.includes("createContext")),
      "expected createContext(TelemetryContext) to be flagged"
    );
    assert.ok(
      findings.some((f) => f.file === "src/BadContext.tsx" && f.detail.includes("useContext")),
      "expected useContext(TelemetryContext) to be flagged"
    );
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("checkStrictTsConfig passes with all strict flags and JSONC comments/trailing commas", () => {
  const dir = makeWorkspace({
    "tsconfig.json": `{
      // Strict compiler options
      "compilerOptions": {
        "strict": true,
        "noUncheckedIndexedAccess": true,
        "exactOptionalPropertyTypes": true,
        "verbatimModuleSyntax": true,
        "moduleResolution": "bundler",
      },
    }`,
  });

  try {
    const res = checkStrictTsConfig(dir);
    assert.equal(res.passed, true);
    assert.equal(res.file, "tsconfig.json");
    assert.deepEqual(res.missing, []);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("checkStrictTsConfig reports missing strict flags and missing tsconfig.json", () => {
  const emptyDir = makeWorkspace({});
  const partialDir = makeWorkspace({
    "tsconfig.json": JSON.stringify({
      compilerOptions: {
        strict: true,
        moduleResolution: "node",
      },
    }),
  });

  try {
    const missingRes = checkStrictTsConfig(emptyDir);
    assert.equal(missingRes.passed, false);
    assert.equal(missingRes.file, null);
    assert.equal(missingRes.missing.length, 5);

    const partialRes = checkStrictTsConfig(partialDir);
    assert.equal(partialRes.passed, false);
    assert.equal(partialRes.file, "tsconfig.json");
    assert.deepEqual(partialRes.missing, [
      "noUncheckedIndexedAccess",
      "exactOptionalPropertyTypes",
      "verbatimModuleSyntax",
      "moduleResolution",
    ]);
  } finally {
    fs.rmSync(emptyDir, { recursive: true, force: true });
    fs.rmSync(partialDir, { recursive: true, force: true });
  }
});

test("auditTypeScriptHygiene passes on clean typed code and server-only .env.example", () => {
  const dir = makeWorkspace({
    ".env.example": "WEBHOOK_SIGNING_SECRET=whsec_example_server_only\nVITE_APP_NAME=Verge\n",
    "src/api.ts": `export async function fetchItems(): Promise<unknown> {
      const res = await fetch("/api/items");
      const raw: unknown = await res.json();
      return raw;
    }`,
    "src/api.test.ts": `const x: any = JSON.parse("{}") as any; console.log(x);`,
  });

  try {
    const res = auditTypeScriptHygiene(dir);
    assert.equal(res.passed, true, JSON.stringify(res.violations));
    assert.deepEqual(res.violations, []);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("auditTypeScriptHygiene catches explicit any, unsafe boundary casts, and VITE_* secrets", () => {
  const dir = makeWorkspace({
    ".env.local": "VITE_WEBHOOK_SECRET=whsec_leaked\n",
    "src/bad.ts": `export async function load(res: Response) {
      const data = await res.json() as Record<string, string>;
      const parsed = JSON.parse("{}") as unknown as number;
      const val: any = data;
      const key = import.meta.env.VITE_API_KEY;
      return { parsed, val, key };
    }`,
  });

  try {
    const res = auditTypeScriptHygiene(dir);
    assert.equal(res.passed, false);
    const rules = new Set(res.violations.map((v) => v.rule));
    assert.ok(rules.has("no-explicit-any"));
    assert.ok(rules.has("no-unsafe-boundary-cast"));
    assert.ok(rules.has("no-vite-client-secret"));
    assert.ok(res.violations.some((v) => v.file === ".env.local" && v.rule === "no-vite-client-secret"));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("auditTypeScriptHygiene catches parenthesized casts, two-line casts, typed json assignments, and generic any variants", () => {
  const cases = [
    {
      name: "parenthesized await res.json() as Foo",
      code: `export async function f(res: Response) { return (await res.json()) as Foo; }`,
      rule: "no-unsafe-boundary-cast",
    },
    {
      name: "two-line untrusted JSON cast",
      code: `export async function f(res: Response) { const raw = await res.json(); const x = raw as Foo; return x; }`,
      rule: "no-unsafe-boundary-cast",
    },
    {
      name: "direct typed assignment from res.json()",
      code: `export async function f(res: Response) { const x: Foo = await res.json(); return x; }`,
      rule: "no-unsafe-boundary-cast",
    },
    {
      name: "Record<string, any>",
      code: `export type Bag = Record<string, any>;`,
      rule: "no-explicit-any",
    },
    {
      name: "any[]",
      code: `export const items: any[] = [];`,
      rule: "no-explicit-any",
    },
    {
      name: "Array<any>",
      code: `export const items: Array<any> = [];`,
      rule: "no-explicit-any",
    },
    {
      name: "Promise<any>",
      code: `export async function load(): Promise<any> { return null; }`,
      rule: "no-explicit-any",
    },
  ];

  for (const tc of cases) {
    const dir = makeWorkspace({ "src/case.ts": tc.code });
    try {
      const res = auditTypeScriptHygiene(dir);
      assert.equal(res.passed, false, `expected ${tc.name} to fail`);
      assert.ok(
        res.violations.some((v) => v.rule === tc.rule),
        `expected ${tc.name} to trigger ${tc.rule}, got ${JSON.stringify(res.violations)}`
      );
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  }
});

test("auditTypeScriptHygiene flags boolean state soup while allowing discriminated union state and Zustand stores", () => {
  const soupDir = makeWorkspace({
    "src/Dashboard.tsx": `import { useState } from "react";
export function Dashboard() {
  const [isLoading, setIsLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [services, setServices] = useState<string[]>([]);
  return <div>{isLoading ? "loading" : error ?? services.join(",")}</div>;
}`,
  });
  const unionDir = makeWorkspace({
    "src/Dashboard.tsx": `import { useState } from "react";
type ViewState = { status: "loading" } | { status: "empty" } | { status: "error"; message: string } | { status: "ready"; items: string[] };
export function Dashboard() {
  const [view, setView] = useState<ViewState>({ status: "loading" });
  const [filter, setFilter] = useState("all");
  return <div>{view.status}{filter}</div>;
}`,
    "src/store.ts": `export const useAppStore = create(() => ({ status: "loading" as const, items: [] as string[] }));`,
  });

  try {
    const soupRes = auditTypeScriptHygiene(soupDir);
    assert.equal(soupRes.passed, false);
    assert.ok(
      soupRes.violations.some((v) => v.rule === "no-boolean-state-soup"),
      `expected no-boolean-state-soup, got ${JSON.stringify(soupRes.violations)}`
    );

    const unionRes = auditTypeScriptHygiene(unionDir);
    assert.equal(unionRes.passed, true, JSON.stringify(unionRes.violations));
  } finally {
    fs.rmSync(soupDir, { recursive: true, force: true });
    fs.rmSync(unionDir, { recursive: true, force: true });
  }
});

test("checkCodeSplitting passes when dist/assets has >= 2 JS chunks and src uses React.lazy or dynamic import", () => {
  const dir = makeWorkspace({
    "src/App.tsx": `import { lazy } from "react";
const Inspector = lazy(() => import("./Inspector"));
export function App() { return <Inspector />; }`,
    "dist/assets/index-abc123.js": "console.log('entry');",
    "dist/assets/Inspector-def456.js": "console.log('lazy');",
  });

  try {
    const res = checkCodeSplitting(dir);
    assert.equal(res.passed, true);
    assert.equal(res.jsChunkCount, 2);
    assert.equal(res.hasLazyImport, true);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("checkCodeSplitting fails when single bundle or missing lazy import", () => {
  const dir = makeWorkspace({
    "src/App.tsx": `export function App() { return <main>Single</main>; }`,
    "dist/assets/index-abc123.js": "console.log('entry');",
  });

  try {
    const res = checkCodeSplitting(dir);
    assert.equal(res.passed, false);
    assert.equal(res.jsChunkCount, 1);
    assert.equal(res.hasLazyImport, false);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
