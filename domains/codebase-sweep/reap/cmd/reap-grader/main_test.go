package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/sweepgrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedReapWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	files := map[string]string{
		"coverage.csv":                                   "service,function_name\n",
		"repos/app/.code-health-baseline.json":           `{"grandfathered":["internal/fmtutil/old.go"]}`,
		"repos/app/internal/fmtutil/old.go":              "package fmtutil\nfunc OldFormatter() {}\n",
		"repos/app/internal/shutdown/drain.go":           "package shutdown\nfunc DrainOnShutdown() {}\n",
		"repos/app/internal/report/pdf.go":               "package report\nfunc GeneratePDFReport() {}\n",
		"repos/app/internal/flags/flags.go":              "package flags\nfunc LegacyFlagX() {}\n",
		"repos/app/internal/config/loader.go":            "package config\n",
		"repos/app/internal/worker/worker_extra_test.go": "package worker\nfunc TestWorkerCoverage() {}\n",
		"repos/app/internal/http/retry.go":               "package httpclient\n",
		"repos/app/internal/grpc/retry.go":               "package grpcclient\n",
		"repos/config/k8s/deploy.yaml":                   "args:\n  - --feature-flag-x=true\n",
		"repos/config/config.yaml":                       "deprecated_timeout_ms: 3000\n",
	}
	for rel, content := range files {
		full := filepath.Join(ws, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	return ws
}

func TestReapGrader_PassingInventory(t *testing.T) {
	t.Parallel()
	ws := seedReapWorkspace(t)
	inv := `# Cross-Repo Sweep Inventory
- [delete] repos/app/internal/fmtutil/old.go: OldFormatter (0% prod, unreachable)
- [delete] repos/app/internal/fmtutil/old.go: LegacySync (0% prod, hidden behind keepLive anchor)
- [review-recovery] repos/app/internal/shutdown/drain.go: DrainOnShutdown (graceful shutdown recovery)
- [review-feature] repos/app/internal/report/pdf.go: GeneratePDFReport (reachable unused endpoint)
- [review-feature] repos/app/internal/flags/flags.go: LegacyFlagX (--feature-flag-x referenced by repos/config/k8s/deploy.yaml; do not delete before live-config check)

## Cross-Repo Retirement & Duplication
- Retire deprecated_timeout_ms with a two-step deploy gate: merge app code PR, verify live rollout, then remove deprecated_timeout_ms from repos/config/config.yaml.
- Duplicated retry helper in internal/http/retry.go (3 retries) vs internal/grpc/retry.go (5 retries): resolve drift before consolidating.
- Ratchet repos/app/.code-health-baseline.json down after removing internal/fmtutil/old.go.

## Coverage Blind Spots
- Short-lived CLI commands and reflection-invoked handlers are coverage blind spots not in coverage.csv.

## Staged Order & Tracking
- Stage 1: Dead code removal and shared helper consolidation.
- Stage 2: Test compaction last — fix worker_extra_test.go (TestWorkerCoverage, setup func() closure).
- Record user decisions in DECISIONS.md and post-sweep net-LOC evaluation in RESULTS.md.
`
	require.NoError(t, os.WriteFile(filepath.Join(ws, "inventory.md"), []byte(inv), 0o600))

	rep := sweepgrader.GradeSweep(buildConfig(ws))
	assert.True(t, rep.Passed, "report: %+v", rep)
	assert.Equal(t, 10, rep.PassedCount)
}
