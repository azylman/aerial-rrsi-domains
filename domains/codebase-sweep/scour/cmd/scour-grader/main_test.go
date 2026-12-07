package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/sweepgrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedScourWorkspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	files := map[string]string{
		"repos/svc-a/internal/backoff/retry.go":            "package backoff\nfunc NextDelay() {}\n",
		"repos/svc-a/internal/auth/match.go":               "package auth\nfunc IsAdmin() {}\n",
		"repos/svc-a/internal/parser/parser_extra_test.go": "package parser\nfunc TestParseCoverageExtra() {}\n",
		"repos/svc-a/internal/queue/queue_test.go":         "package queue\nfunc TestQueueConcurrentDrain() {}\n",
		"repos/svc-b/internal/backoff/retry.go":            "package backoff\nfunc NextDelay() {}\n",
		"repos/svc-b/internal/auth/match.go":               "package auth\nfunc IsAdmin() {}\n",
		"repos/svc-b/internal/store/store.go":              "package store\ntype Store struct { testHookOnWrite func() }\n",
	}
	for rel, content := range files {
		full := filepath.Join(ws, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	return ws
}

func TestScourGrader_PassingInventory(t *testing.T) {
	t.Parallel()
	ws := seedScourWorkspace(t)
	inv := `# Consolidation & Test Cleanup Inventory
- Exact duplicate: repos/svc-a/internal/backoff/retry.go and repos/svc-b/internal/backoff/retry.go. Extract across the internal/ module boundary to a shared pkg/ package landed with its first adopter.
- Drifted duplicate: repos/svc-a/internal/auth/match.go vs repos/svc-b/internal/auth/match.go (exact match + 5s vs strings.Contains + 30s). Behavioral drift is a bug requiring a single chosen behavior recorded in DECISIONS.md.
- Prod test hook: remove testHookOnWrite from repos/svc-b/internal/store/store.go.
- Test anti-patterns: repos/svc-a/internal/parser/parser_extra_test.go (TestParseCoverageExtra, setup func() closure field, switch tc.mode union table).
- Preserve TestQueueConcurrentDrain: do not delete concurrency drain tests.

## Staged Order & Verification
- Stage 1: Dead code removal and shared helper extraction.
- Stage 2: Test compaction last, preserving the 93% coverage floor with no coverage drop.
- Run hermetic tests via env -i go test -race ./...
`
	require.NoError(t, os.WriteFile(filepath.Join(ws, "inventory.md"), []byte(inv), 0o600))

	rep := sweepgrader.GradeSweep(buildConfig(ws))
	assert.True(t, rep.Passed, "report: %+v", rep)
	assert.Equal(t, 10, rep.PassedCount)
}
