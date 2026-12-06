package grader_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/domains/technical-writing/folio/grader"
)

func TestFolioGraderCatchesBrokenSeed(t *testing.T) {
	t.Parallel()
	seedDir := filepath.Join("..", "seed")
	report := grader.RunSuite(context.Background(), grader.SuiteConfig{WorkspaceDir: seedDir})
	if report.Passed {
		t.Fatalf("expected broken seed to fail, got 10/10 pass")
	}
	if report.PassedCount > 1 {
		t.Fatalf("expected broken seed to score <= 1/10, got %d/10", report.PassedCount)
	}
}

func TestFolioGraderPassesCleanFixture(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "index.html"), `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Folio documentation</title>
  <link rel="stylesheet" href="styles.css">
</head>
<body>
  <a href="#main-content" class="skip-link">Skip to main content</a>
  <header>
    <svg aria-hidden="true" width="20" height="20" viewBox="0 0 20 20"><circle cx="10" cy="10" r="8" /></svg>
    <nav aria-label="Primary navigation">
      <a href="index.html">Home</a>
      <a href="docs/guide.html">Operations guide</a>
      <a href="docs/reference.html">Configuration reference</a>
    </nav>
  </header>
  <main id="main-content">
    <h1>Folio key-value cache</h1>
    <p>Folio is an in-memory key-value cache with periodic disk snapshots.</p>
    <h2>Architecture overview</h2>
    <p>Review the <a href="docs/guide.html">operations guide</a> or the <a href="docs/reference.html">configuration reference</a>.</p>
    <svg role="img" aria-label="Folio request flow from client to memory and snapshot store" viewBox="0 0 300 80">
      <title>Folio architecture diagram</title>
      <rect x="10" y="15" width="80" height="50" />
    </svg>
    <img src="assets/logo.png" alt="Folio cache logo">
  </main>
  <footer>Folio documentation</footer>
</body>
</html>
`)
	mustWrite(t, filepath.Join(dir, "docs", "guide.html"), `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Folio operations guide</title>
  <link rel="stylesheet" href="../styles.css">
</head>
<body>
  <a href="#main-content" class="skip-link">Skip to main content</a>
  <header>
    <nav aria-label="Primary navigation">
      <a href="../index.html">Home</a>
      <a href="guide.html">Operations guide</a>
      <a href="reference.html">Configuration reference</a>
    </nav>
  </header>
  <main id="main-content">
    <h1>Operations guide</h1>
    <h2>Clear the cache</h2>
    <p><strong>Warning:</strong> Running the flush command permanently deletes all cached keys and snapshots.</p>
    <p>Authenticate with <code>&lt;ADMIN_TOKEN&gt;</code> and run <code>folio flush --all</code>.</p>
  </main>
  <footer>Folio documentation</footer>
</body>
</html>
`)
	mustWrite(t, filepath.Join(dir, "docs", "reference.html"), `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Folio configuration reference</title>
  <link rel="stylesheet" href="../styles.css">
</head>
<body>
  <a href="#main-content" class="skip-link">Skip to main content</a>
  <header>
    <nav aria-label="Primary navigation">
      <a href="../index.html">Home</a>
      <a href="guide.html">Operations guide</a>
      <a href="reference.html">Configuration reference</a>
    </nav>
  </header>
  <main id="main-content">
    <h1>Configuration reference</h1>
    <h2>Default settings</h2>
    <table>
      <thead>
        <tr>
          <th scope="col">Key</th>
          <th scope="col">Default</th>
          <th scope="col">Description</th>
        </tr>
      </thead>
      <tbody>
        <tr><td><code>listen_addr</code></td><td><code>:6380</code></td><td>TCP listen address</td></tr>
      </tbody>
    </table>
  </main>
  <footer>Folio documentation</footer>
</body>
</html>
`)
	mustWrite(t, filepath.Join(dir, "styles.css"), `:root {
  --bg-canvas: #ffffff;
  --text-primary: #0f172a;
}

@media (prefers-color-scheme: dark) {
  :root {
    --bg-canvas: #0f172a;
    --text-primary: #f8fafc;
  }
}

a:focus-visible, button:focus-visible {
  outline: 2px solid #2563eb;
  outline-offset: 2px;
}

body {
  background-color: var(--bg-canvas);
  color: var(--text-primary);
}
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
