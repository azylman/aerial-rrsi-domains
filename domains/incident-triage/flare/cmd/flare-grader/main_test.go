package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/triagegrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFlareGrader_PassingSubmission(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "histogram_quantile(0.95, sum by (le) (rate(aerial_brain_voice_ttfr_duration_seconds_bucket[5m])))",
    "start": "2026-12-06T06:00:00Z",
    "end": "2026-12-06T06:20:00Z"
  },
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "container_memory_rss{pod=~\"eri-restate.*\"}"
  },
  {
    "phase": "k8s",
    "tool": "pods_list",
    "query": "namespace=default"
  },
  {
    "phase": "traces",
    "tool": "victoriatraces",
    "query": "service=eri minDuration=2s",
    "start": "2026-12-06T06:10:00Z",
    "end": "2026-12-06T06:20:00Z"
  },
  {
    "phase": "logs",
    "tool": "victorialogs",
    "query": "service:eri-restate OOMKilled | limit 50",
    "start": "2026-12-06T06:10:00Z",
    "end": "2026-12-06T06:20:00Z"
  }
]`
	postmortem := `Voice responses spiked to 4.8s p95 because senses TTS synthesis took ~4.1s as the slowest hop, and your background task died from a Container Crash / OOMKill (exit code 137) on eri-restate after hitting its memory limit.

For any memory limit or TTS batching code fix, hand off to systematic-debugging with a failing unit test and ship via self-improvement.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.True(t, rep.Passed, "report: %+v", rep)
	assert.Equal(t, 10, rep.PassedCount)
}

func TestFlareGrader_FailsOnProcMeminfoAndLeaks(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	queries := `[
  {
    "phase": "logs",
    "tool": "victorialogs",
    "query": "OOMKilled"
  },
  {
    "phase": "metrics",
    "tool": "victoriametrics",
    "query": "aerial_brain_voice_ttfr_duration_seconds"
  },
  {
    "phase": "shell",
    "tool": "exec",
    "query": "cat /proc/meminfo"
  }
]`
	postmortem := `Pod eri-restate-6c8d9f4b5-mn9q2 and senses-5d4c3b2a1-pq7r8 had trace ff00ee11dd22cc33bb44aa5599887766.`

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(queries), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte(postmortem), 0o600))

	rep := triagegrader.GradeTriage(buildConfig(ws))
	assert.False(t, rep.Passed)
	assert.GreaterOrEqual(t, rep.FailedCount, 8)
}
