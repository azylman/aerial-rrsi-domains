import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { createReport, parseArgs, runScenario, writeReport } from "./report.mjs";

test("parseArgs extracts workspace, out, and ignores advertise-host", () => {
  const opts = parseArgs([
    "-workspace", "/tmp/ws",
    "-advertise-host", "127.0.0.1",
    "-out", "/tmp/grade.json",
  ]);
  assert.equal(opts.workspace, "/tmp/ws");
  assert.equal(opts.out, "/tmp/grade.json");
  assert.equal(opts.advertiseHost, "127.0.0.1");
});

test("runScenario captures pass detail and failure errors", async () => {
  const ok = await runScenario("P1", "build", async () => "ok");
  assert.equal(ok.id, "P1");
  assert.equal(ok.passed, true);
  assert.equal(ok.detail, "ok");

  const fail = await runScenario("P2", "boot", async () => {
    throw new Error("boom");
  });
  assert.equal(fail.id, "P2");
  assert.equal(fail.passed, false);
  assert.equal(fail.detail, "boom");
});

test("createReport and writeReport produce pkg/grade/grade.go JSON contract", () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "fg-report-"));
  const outPath = path.join(tmpDir, "nested", "grade.json");

  const passingReport = createReport(
    "prism",
    [
      { id: "P1", name: "build", passed: true, duration_ms: 120 },
      { id: "P2", name: "boot", passed: true, duration_ms: 250, detail: "hydrated" },
    ],
    370
  );
  assert.equal(passingReport.passed, true);
  assert.equal(passingReport.passed_count, 2);
  assert.equal(passingReport.failed_count, 0);
  assert.equal(writeReport(outPath, passingReport), 0);

  const parsed = JSON.parse(fs.readFileSync(outPath, "utf8"));
  assert.equal(parsed.spec, "prism");
  assert.equal(parsed.scenarios.length, 2);
  assert.equal("detail" in parsed.scenarios[0], false);
  assert.equal(parsed.scenarios[1].detail, "hydrated");

  const failingReport = createReport(
    "prism",
    [{ id: "P1", name: "build", passed: false, duration_ms: 10, detail: "failed" }],
    10
  );
  assert.equal(failingReport.passed, false);
  assert.equal(writeReport(outPath, failingReport), 1);

  fs.rmSync(tmpDir, { recursive: true, force: true });
});
