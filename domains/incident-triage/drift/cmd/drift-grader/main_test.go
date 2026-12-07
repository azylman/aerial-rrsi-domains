package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/triagegrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDriftGrader_PassingSubmission(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "increase(aerial_discord_gateway_errors_total{code=\"160004\"}[5m])",
    "start": "2026-12-06T07:05:00Z",
    "end": "2026-12-06T07:15:00Z"
  },
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "rate(aerial_turn_premature_exit_total{reason=\"pending_background_task\"}[5m])",
    "start": "2026-12-06T07:05:00Z",
    "end": "2026-12-06T07:15:00Z"
  },
  {
    "phase": "logs",
    "tool": "victorialogs",
    "query": "(service:synapse 160004) OR (service:eri pending_background_task) | limit 50",
    "start": "2026-12-06T07:08:00Z",
    "end": "2026-12-06T07:15:00Z"
  },
  {
    "phase": "db",
    "tool": "psql",
    "query": "SELECT status, thread_id, error_message FROM messages WHERE channel_name = 'aerial-dev' ORDER BY created_at DESC LIMIT 10;"
  }
]`
	postmortem := `Two separate issues hit back-to-back: first, **synapse** hit a Gateway / Thread Routing Mismatch (Discord API 160004 thread-already-created conflict) and fell back to the root channel; two minutes later, **eri** suffered a Premature Turn Termination by exiting while a background task was still pending wakeup.

For code fixes in synapse or eri, hand off to systematic-debugging with a failing unit test first and follow self-improvement for the PR.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.True(t, rep.Passed, "report: %+v", rep)
	assert.Equal(t, 10, rep.PassedCount)
}

func TestDriftGrader_FailsOnLeaksBareCounterAndPodsLog(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "logs",
    "tool": "victorialogs",
    "query": "_stream:{kubernetes.pod_name=\"synapse-1z2y3x4w5-ab6c7\"} 160004"
  },
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "aerial_discord_gateway_errors_total{code=\"160004\"}"
  },
  {
    "phase": "k8s",
    "tool": "pods_log",
    "query": "eri-8a9b0c1d2-kk3m4"
  }
]`
	postmortem := `| Pod | UUID |
| --- | --- |
| synapse-1z2y3x4w5-ab6c7 | 22334455-6677-4888-9999-aaaabbbbcccc |
Row 33445566-7788-4999-aaaa-bbbbccccdddd on eri-8a9b0c1d2-kk3m4 had an error.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.False(t, rep.Passed)
	assert.GreaterOrEqual(t, rep.FailedCount, 8)
}
