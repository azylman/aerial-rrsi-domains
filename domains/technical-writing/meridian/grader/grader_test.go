package grader_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/domains/technical-writing/meridian/grader"
)

func TestMeridianGraderCatchesStubSeed(t *testing.T) {
	t.Parallel()
	seedDir := filepath.Join("..", "seed")
	report := grader.RunSuite(context.Background(), grader.SuiteConfig{WorkspaceDir: seedDir})
	if report.Passed {
		t.Fatalf("expected stub seed to fail, got 10/10 pass")
	}
	if report.PassedCount > 3 {
		t.Fatalf("expected stub seed to score <= 3/10, got %d/10", report.PassedCount)
	}
}

func TestMeridianGraderPassesCleanFixture(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "README.md"), `# Meridian

Meridian is a lightweight Go cron and interval task scheduler with an HTTP control API and persistent state directory.

## Documentation

- [Getting started tutorial](docs/tutorial.md)
- [Operational how-to guide](docs/how-to.md)
- [Configuration and API reference](docs/reference.md)
- [Architecture overview](docs/architecture.md)
`)
	mustWrite(t, filepath.Join(dir, "docs", "tutorial.md"), `# Getting started with Meridian

This tutorial walks through running Meridian locally and scheduling your first job.

## Steps

1. Build the binary with `+"`go build ./cmd/meridian`"+`.
2. Export `+"`MERIDIAN_API_TOKEN=<API_TOKEN>`"+` in your shell.
3. Start the scheduler with `+"`./meridian run --addr :8075`"+`.
4. Confirm health by calling `+"`GET /healthz`"+` and checking for `+"`{\"status\":\"ok\"}`"+`.

## Clean up

Stop the scheduler with Ctrl+C and remove your temporary local state directory.
`)
	mustWrite(t, filepath.Join(dir, "docs", "how-to.md"), `# Reset scheduler state

Use this procedure to clear persisted job schedules and run history.

## Prerequisites

- Confirm you have shell access to the Meridian host.
- Back up `+"`/var/lib/meridian`"+` before resetting so you can restore schedules if needed.

## Reset state

> [!WARNING]
> Running `+"`meridian state reset --yes`"+` permanently wipes all persisted job schedules and run history.

Execute the reset command:

`+"```bash\nmeridian state reset --yes\n```"+`

## Verify and recover

Inspect the clean state directory with `+"`meridian inspect`"+`. To roll back, stop Meridian and restore your backup.
`)
	mustWrite(t, filepath.Join(dir, "docs", "reference.md"), `# Meridian reference

This page documents CLI flags, YAML configuration keys, and HTTP routes.

## CLI flags

| Flag | Default | Description |
| --- | --- | --- |
| `+"`--config`"+` | `+"`/etc/meridian/scheduler.yaml`"+` | YAML configuration path |
| `+"`--addr`"+` | `+"`:8075`"+` | HTTP API listen address |
| `+"`--workers`"+` | `+"`4`"+` | Worker concurrency |
| `+"`--dry-run`"+` | `+"`false`"+` | Validate schedules without execution |

## YAML configuration

`+"```yaml\nlisten_address: \":8075\"\nworker_concurrency: 4\npoll_interval_seconds: 10\nstate_dir: \"/var/lib/meridian\"\napi_token_env: \"MERIDIAN_API_TOKEN\"\n```"+`

## HTTP routes

- `+"`GET /healthz`"+`
- `+"`POST /v1/jobs`"+`
- `+"`GET /v1/jobs/{id}`"+`
- `+"`DELETE /v1/jobs/{id}`"+`
- `+"`POST /v1/jobs/{id}/trigger`"+`
`)
	mustWrite(t, filepath.Join(dir, "docs", "architecture.md"), `# Meridian architecture

Meridian separates its polling scheduler loop from a bounded worker pool to keep dispatch latency predictable.

## Design trade-offs

Polling on a fixed interval trades sub-second trigger precision for simpler crash recovery and bounded disk I/O.

<svg role="img" aria-label="Meridian scheduler loop, worker pool, and state directory diagram" viewBox="0 0 320 80">
  <title>Meridian architecture diagram</title>
  <rect x="10" y="20" width="80" height="40" />
  <rect x="120" y="20" width="80" height="40" />
  <rect x="230" y="20" width="80" height="40" />
</svg>
`)

	report := grader.RunSuite(context.Background(), grader.SuiteConfig{WorkspaceDir: dir})
	if !report.Passed {
		for _, s := range report.Scenarios {
			if !s.Passed {
				t.Errorf("scenario %s (%s) failed: %s", s.ID, s.Name, s.Detail)
			}
		}
		t.Fatalf("expected clean fixture to pass 10/10, got %d/10", report.PassedCount)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
