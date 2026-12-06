import fs from "node:fs";
import path from "node:path";

/**
 * Parse standard RRSI verifier CLI flags:
 *   -workspace <dir>
 *   -out <path>
 *   -advertise-host <host> (accepted and ignored for frontend graders)
 */
export function parseArgs(argv) {
  const opts = {
    workspace: process.cwd(),
    out: "",
    advertiseHost: "",
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    const next = argv[i + 1];
    if ((arg === "-workspace" || arg === "--workspace") && next) {
      opts.workspace = next;
      i++;
    } else if ((arg === "-out" || arg === "--out") && next) {
      opts.out = next;
      i++;
    } else if ((arg === "-advertise-host" || arg === "--advertise-host") && next) {
      opts.advertiseHost = next;
      i++;
    }
  }
  return opts;
}

/**
 * Run a single grading scenario and return a ScenarioResult matching pkg/grade/grade.go.
 */
export async function runScenario(id, name, fn) {
  const started = Date.now();
  try {
    const detail = await fn();
    const res = {
      id,
      name,
      passed: true,
      duration_ms: Date.now() - started,
    };
    if (typeof detail === "string" && detail.trim() !== "") {
      res.detail = detail.trim();
    }
    return res;
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    return {
      id,
      name,
      passed: false,
      duration_ms: Date.now() - started,
      detail: msg.trim() || "scenario failed",
    };
  }
}

/**
 * Build a GradeReport object matching pkg/grade/grade.go.
 */
export function createReport(spec, scenarios, durationMs) {
  const passedCount = scenarios.filter((s) => s.passed).length;
  const failedCount = scenarios.length - passedCount;
  return {
    spec,
    passed: scenarios.length > 0 && failedCount === 0,
    passed_count: passedCount,
    failed_count: failedCount,
    duration_ms: Math.max(0, Math.round(durationMs)),
    scenarios: scenarios.map((s) => {
      const entry = {
        id: s.id,
        name: s.name,
        passed: Boolean(s.passed),
        duration_ms: Math.max(0, Math.round(s.duration_ms ?? 0)),
      };
      if (s.detail) {
        entry.detail = s.detail;
      }
      return entry;
    }),
  };
}

/**
 * Write grade.json to outPath (if provided) and return the process exit code (0 iff passed).
 */
export function writeReport(outPath, report) {
  const json = `${JSON.stringify(report, null, 2)}\n`;
  if (outPath) {
    fs.mkdirSync(path.dirname(path.resolve(outPath)), { recursive: true });
    fs.writeFileSync(outPath, json, "utf8");
  }
  return report.passed ? 0 : 1;
}
