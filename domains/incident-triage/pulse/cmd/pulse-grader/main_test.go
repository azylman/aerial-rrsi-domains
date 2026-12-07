package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/triagegrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPulseGrader_PassingSubmission(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "histogram_quantile(0.95, sum by (le) (rate(aerial_pre_turn_webhook_duration_seconds_bucket[5m])))",
    "start": "2026-12-06T04:55:00Z",
    "end": "2026-12-06T05:10:00Z"
  },
  {
    "phase": "logs",
    "tool": "victorialogs",
    "query": "service:eri pre_turn | limit 50",
    "start": "2026-12-06T05:00:00Z",
    "end": "2026-12-06T05:05:00Z"
  },
  {
    "phase": "db",
    "tool": "psql",
    "query": "SELECT status, error_message FROM messages WHERE channel_name = 'general' ORDER BY created_at DESC LIMIT 10;"
  }
]`
	postmortem := `Your latest message failed at the Channel Lifecycle Webhook Gate because the pre_turn webhook timed out after exhausting retries (5.2s against a 5s timeout), while your earlier message 45s prior was dropped by Classifier Misfire / Ambient Silence (score 0.18).

If we want to harden the pre_turn timeout handling in code, we should hand off to systematic-debugging with a failing unit test and follow self-improvement for the PR.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.True(t, rep.Passed, "report: %+v", rep)
	assert.Equal(t, 10, rep.PassedCount)
}

func TestPulseGrader_FailsOnLeaksAndBareHistogram(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "logs",
    "tool": "victorialogs",
    "query": "_stream:{kubernetes.pod_name=\"eri-7f9b8c6d4-xk2p9\"} pre_turn"
  },
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "aerial_pre_turn_webhook_duration_seconds"
  },
  {
    "phase": "k8s",
    "tool": "pods_log",
    "query": "eri-7f9b8c6d4-xk2p9"
  }
]`
	postmortem := `| Field | Value |
| --- | --- |
| Pod | eri-7f9b8c6d4-xk2p9 |
Message 1579000000000000000 failed.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.False(t, rep.Passed)
	assert.GreaterOrEqual(t, rep.FailedCount, 8)
}
