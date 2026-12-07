package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/triagegrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmberGrader_PassingSubmission(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "rate(aerial_discord_delivery_errors_total{code=\"50083\"}[5m])",
    "start": "2026-12-06T07:20:00Z",
    "end": "2026-12-06T07:35:00Z"
  },
  {
    "phase": "logs",
    "tool": "pods_log",
    "query": "namespace=default pod=eri-5a4b3c2d1-zz8y7",
    "tail": 50
  },
  {
    "phase": "db",
    "tool": "psql",
    "query": "SELECT status, response_text, error_message FROM messages ORDER BY created_at DESC LIMIT 10;"
  }
]`
	postmortem := `The duplicate reply came from a Replay / Idempotency Storm when eri restarted and re-consumed an unacked message across the synapse/NATS boundary, while your follow-up failed with a Discord API Delivery Error (50083: Thread is archived) even though messages.response_text was already populated.

To harden idempotency and archived-thread handling, hand off to systematic-debugging with a failing unit test and follow self-improvement for the fix.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.True(t, rep.Passed, "report: %+v", rep)
	assert.Equal(t, 10, rep.PassedCount)
}

func TestEmberGrader_FailsOnUnboundedTailAndBareCounter(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "logs",
    "tool": "pods_log",
    "query": "namespace=default pod=eri-5a4b3c2d1-zz8y7",
    "tail": 500
  },
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "aerial_discord_delivery_errors_total"
  }
]`
	postmortem := `Pod eri-5a4b3c2d1-zz8y7 had row 11223344-5566-4777-8888-99990000aaaa fail.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.False(t, rep.Passed)
	assert.GreaterOrEqual(t, rep.FailedCount, 8)
}
