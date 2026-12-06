import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import {
  auditWorkspace,
  checkReactCompilerConfig,
  checkStoreCascadeRisk,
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
