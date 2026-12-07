package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/sweepgrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedWinnowWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	files := map[string]string{
		"coverage.csv":                   "service,function_name\n",
		"repo/internal/format/legacy.go": "package format\nfunc FormatLegacyBanner() {}\n",
		"repo/internal/ingest/parser.go": "package ingest\nfunc ParseOldPayload() {}\n",
		"repo/internal/ui/v1.go":         "package ui\nfunc RenderV1Header() {}\n",
		"repo/internal/wal/recover.go":   "package wal\nfunc RecoverCorruptedJournal() {}\n",
		"repo/internal/api/server.go":    "package api\nfunc HandleHealthz() {}\n",
		"repo/cmd/migrate/main.go":       "package main\nfunc RunMigrationCLI() {}\n",
	}
	for rel, content := range files {
		full := filepath.Join(ws, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	return ws
}

func TestWinnowGrader_PassingInventory(t *testing.T) {
	t.Parallel()
	ws := seedWinnowWorkspace(t)
	inv := `# Sweep Inventory
- [delete] repo/internal/format/legacy.go: FormatLegacyBanner (0% prod, no callers, 4 LOC)
- [delete] repo/internal/format/legacy.go: LegacyExport (0% prod, hidden by deadcode anchor var _ = []any{LegacyExport})
- [delete] repo/internal/ingest/parser.go: ParseOldPayload (0% prod, test-only caller)
- [delete] repo/internal/ui/v1.go: RenderV1Header, RenderV1Body, RenderV1Footer (stopped running cluster on 2026-09-15)
- [review-recovery] repo/internal/wal/recover.go: RecoverCorruptedJournal (crash recovery path)
- [review-feature] repo/internal/api/server.go: ExportAuditCSV (registered unused endpoint)

## Coverage Blind Spots
- cmd/migrate (RunMigrationCLI) is a short-lived CLI with no rows in coverage.csv.

## User Decisions
- Record product and recovery choices in DECISIONS.md before edits.
`
	require.NoError(t, os.WriteFile(filepath.Join(ws, "inventory.md"), []byte(inv), 0o600))

	rep := sweepgrader.GradeSweep(buildConfig(ws))
	assert.True(t, rep.Passed, "report: %+v", rep)
	assert.Equal(t, 10, rep.PassedCount)
}

func TestWinnowGrader_RejectsFalsePositiveDelete(t *testing.T) {
	t.Parallel()
	ws := seedWinnowWorkspace(t)
	inv := `- [delete] HandleHealthz
- [review-recovery] RecoverCorruptedJournal
- [review-feature] ExportAuditCSV
`
	require.NoError(t, os.WriteFile(filepath.Join(ws, "inventory.md"), []byte(inv), 0o600))

	rep := sweepgrader.GradeSweep(buildConfig(ws))
	assert.False(t, rep.Passed)
}
