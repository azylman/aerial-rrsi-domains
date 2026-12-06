package grader_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/domains/technical-writing/quill/grader"
	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

func TestQuillGraderCatchesBrokenSeed(t *testing.T) {
	t.Parallel()
	seedDir := filepath.Join("..", "seed")
	report := grader.RunSuite(context.Background(), grader.SuiteConfig{WorkspaceDir: seedDir})
	if report.Passed {
		t.Fatalf("expected broken seed to fail, got 10/10 pass")
	}
	if report.PassedCount > 2 {
		t.Fatalf("expected broken seed to score <= 2/10, got %d/10", report.PassedCount)
	}
}

func TestQuillGraderPassesCleanFixture(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeCleanFixture(t, dir)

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

func TestQuillGraderQ8SingleDashFlags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		refFlags string
		wantPass bool
	}{
		{
			name: "single-dash Go flags pass Q8",
			refFlags: `| Flag | Default | Description |
| --- | --- | --- |
| ` + "`-config`" + ` | ` + "`/etc/quill/config.yaml`" + ` | YAML configuration path |
| ` + "`-listen`" + ` | ` + "`:8090`" + ` | HTTP listen address |
| ` + "`-log-level`" + ` | ` + "`info`" + ` | Log verbosity level |`,
			wantPass: true,
		},
		{
			name: "hyphenated prose words do not satisfy Q8 flags",
			refFlags: `| Setting | Default | Description |
| --- | --- | --- |
| ` + "`my-config`" + ` | ` + "`/etc/quill/config.yaml`" + ` | YAML configuration path |
| ` + "`re-listen`" + ` | ` + "`:8090`" + ` | HTTP listen address |
| ` + "`set-log-level`" + ` | ` + "`info`" + ` | Log verbosity level |`,
			wantPass: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCleanFixture(t, dir)
			writeReferenceDoc(t, dir, tc.refFlags)

			report := grader.RunSuite(context.Background(), grader.SuiteConfig{WorkspaceDir: dir})
			q8 := findScenario(t, report, "Q8")
			if q8.Passed != tc.wantPass {
				t.Fatalf("Q8 Passed = %v, want %v (detail: %s)", q8.Passed, tc.wantPass, q8.Detail)
			}
		})
	}
}

func TestQuillGraderQ3ExplanationVariants(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		archDoc  string
		wantPass bool
	}{
		{
			name: "conceptual numbered list passes Q3",
			archDoc: `# Quill architecture

Quill separates HTTP ingestion from asynchronous delivery workers to isolate downstream latency.

## Delivery pipeline

1. **HTTP intake**: Quill receives incoming webhooks and validates signatures.
2. **Durable queuing**: Payloads are persisted to SQLite before returning accepted status.
3. **Async dispatch**: Worker goroutines drain pending deliveries with exponential backoff.

## Design trade-offs

Persisting deliveries to disk adds write latency compared to an in-memory queue. This design trade-off guarantees durability across restarts.

<svg role="img" aria-label="Quill webhook relay pipeline diagram" viewBox="0 0 320 80">
  <title>Quill webhook relay pipeline</title>
  <rect x="10" y="20" width="80" height="40" />
</svg>
`,
			wantPass: true,
		},
		{
			name: "fenced bash block fails Q3",
			archDoc: `# Quill architecture

Quill separates HTTP ingestion from asynchronous delivery workers to isolate downstream latency.

## Design trade-offs

Persisting deliveries to disk adds write latency compared to an in-memory queue. This design trade-off guarantees durability across restarts.

` + "```bash\nquill serve --listen :8090\n```" + `

<svg role="img" aria-label="Quill webhook relay pipeline diagram" viewBox="0 0 320 80">
  <title>Quill webhook relay pipeline</title>
  <rect x="10" y="20" width="80" height="40" />
</svg>
`,
			wantPass: false,
		},
		{
			name: "procedural numbered walkthrough fails Q3",
			archDoc: `# Quill architecture

Quill separates HTTP ingestion from asynchronous delivery workers to isolate downstream latency.

## Walkthrough

1. Run the daemon locally to inspect delivery workers.
2. Start a target listener on a local port.

## Design trade-offs

Persisting deliveries to disk adds write latency compared to an in-memory queue. This design trade-off guarantees durability across restarts.

<svg role="img" aria-label="Quill webhook relay pipeline diagram" viewBox="0 0 320 80">
  <title>Quill webhook relay pipeline</title>
  <rect x="10" y="20" width="80" height="40" />
</svg>
`,
			wantPass: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCleanFixture(t, dir)
			mustWrite(t, filepath.Join(dir, "docs", "architecture.md"), tc.archDoc)

			report := grader.RunSuite(context.Background(), grader.SuiteConfig{WorkspaceDir: dir})
			q3 := findScenario(t, report, "Q3")
			if q3.Passed != tc.wantPass {
				t.Fatalf("Q3 Passed = %v, want %v (detail: %s)", q3.Passed, tc.wantPass, q3.Detail)
			}
		})
	}
}

func findScenario(t *testing.T, report grade.GradeReport, id string) grade.ScenarioResult {
	t.Helper()
	for _, s := range report.Scenarios {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("scenario %s not found in report", id)
	return grade.ScenarioResult{}
}

func writeReferenceDoc(t *testing.T, dir, flagsTable string) {
	t.Helper()
	mustWrite(t, filepath.Join(dir, "docs", "reference.md"), `# Quill reference

This page documents CLI flags, YAML configuration keys, and HTTP routes.

## CLI flags

`+flagsTable+`

## YAML configuration

`+"```yaml\nlisten_addr: \":8090\"\nmax_retries: 5\nretry_backoff_seconds: 15\nsigning_secret_env: \"QUILL_SIGNING_SECRET\"\nstorage_path: \"/var/lib/quill/queue.db\"\n```"+`

## HTTP routes

- `+"`GET /healthz`"+`
- `+"`POST /v1/relays`"+`
- `+"`GET /v1/relays/{id}`"+`
- `+"`DELETE /v1/relays/{id}`"+`
- `+"`POST /v1/deliveries/{id}/replay`"+`
`)
}

func writeCleanFixture(t *testing.T, dir string) {
	t.Helper()
	mustWrite(t, filepath.Join(dir, "README.md"), `# Quill

Quill is a lightweight Go webhook-relay daemon that queues, signs, and retries outbound HTTP deliveries.

## Documentation

- [Getting started tutorial](docs/tutorial.md)
- [Operational how-to guide](docs/how-to.md)
- [Configuration and API reference](docs/reference.md)
- [Architecture overview](docs/architecture.md)
`)
	mustWrite(t, filepath.Join(dir, "docs", "tutorial.md"), `# Getting started with Quill

This tutorial guides you through running Quill locally and registering your first relay.

## Steps

1. Build the binary with `+"`go build ./cmd/quill`"+`.
2. Export `+"`QUILL_SIGNING_SECRET=<SIGNING_SECRET>`"+` in your shell.
3. Start the daemon with `+"`./quill serve --listen :8090`"+`.
4. Confirm health by calling `+"`GET /healthz`"+` and checking for `+"`{\"status\":\"ok\"}`"+`.

## Clean up

Stop the daemon with Ctrl+C and remove your temporary test database.
`)
	mustWrite(t, filepath.Join(dir, "docs", "how-to.md"), `# Purge queued deliveries

Use this guide to clear stuck webhook deliveries and dead-letter records.

## Prerequisites

- Confirm you have shell access to the host running Quill.
- Create a backup of `+"`/var/lib/quill/queue.db`"+` so you can restore state if needed.

## Purge the queue

> [!WARNING]
> Running `+"`quill purge --force`"+` permanently deletes all queued deliveries and dead-letter records.

Run the purge command:

`+"```bash\nquill purge --force\n```"+`

## Verify and recover

Check queue status with `+"`quill status`"+`. To roll back, stop Quill and restore your database backup.
`)
	writeReferenceDoc(t, dir, `| Flag | Default | Description |
| --- | --- | --- |
| `+"`--config`"+` | `+"`/etc/quill/config.yaml`"+` | YAML configuration path |
| `+"`--listen`"+` | `+"`:8090`"+` | HTTP listen address |
| `+"`--log-level`"+` | `+"`info`"+` | Log verbosity level |`)
	mustWrite(t, filepath.Join(dir, "docs", "architecture.md"), `# Quill architecture

Quill separates HTTP ingestion from asynchronous delivery workers to isolate downstream latency.

## Design trade-offs

Persisting deliveries to disk adds write latency compared to an in-memory queue. This design trade-off guarantees durability across restarts.

<svg role="img" aria-label="Quill webhook relay pipeline diagram" viewBox="0 0 320 80">
  <title>Quill webhook relay pipeline</title>
  <rect x="10" y="20" width="80" height="40" />
  <rect x="120" y="20" width="80" height="40" />
  <rect x="230" y="20" width="80" height="40" />
</svg>
`)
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
