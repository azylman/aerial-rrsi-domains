package docgrader_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/docgrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseMarkdown_StripsFencedCodeBlocks(t *testing.T) {
	t.Parallel()

	md := "# Quill CLI reference\n\n" +
		"Install Quill with `go install`.\n\n" +
		"```bash\n" +
		"# This is a bash comment, not an H1 heading\n" +
		"simply run quill --port 8080\n" +
		"```\n\n" +
		"~~~\n" +
		"### Not a heading either\n" +
		"~~~\n\n" +
		"## Configuration options\n\n" +
		"| Key | Default |\n" +
		"| --- | --- |\n" +
		"| `port` | `8080` |\n\n" +
		"1. Run `quill init`.\n" +
		"2. Start the server.\n"

	doc := docgrader.ParseMarkdown("README.md", md)

	require.Len(t, doc.Headings, 2)
	assert.Equal(t, 1, doc.Headings[0].Level)
	assert.Equal(t, "Quill CLI reference", doc.Headings[0].Text)
	assert.Equal(t, 2, doc.Headings[1].Level)
	assert.Equal(t, "Configuration options", doc.Headings[1].Text)

	require.Len(t, doc.CodeBlocks, 2)
	assert.Equal(t, "bash", doc.CodeBlocks[0].Lang)
	assert.Contains(t, doc.CodeBlocks[0].Content, "simply run quill")

	require.Len(t, doc.Tables, 1)
	assert.Equal(t, []string{"Key", "Default"}, doc.Tables[0].Headers)
	require.Len(t, doc.Tables[0].Rows, 1)

	require.Len(t, doc.OrderedItems, 2)
	assert.Equal(t, "Run `quill init`.", doc.OrderedItems[0].Text)
}

func TestCheckHeadingHierarchy(t *testing.T) {
	t.Parallel()

	t.Run("passes valid sentence case with acronyms and inline code", func(t *testing.T) {
		t.Parallel()
		doc := docgrader.ParseMarkdown("doc.md", "# Quill HTTP API reference\n\n## Configure `MyServer` TLS and YAML\n\n### Handle JSON-RPC errors\n")
		res := docgrader.CheckHeadingHierarchy(doc)
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("allows capitalization after colon or numbered prefix", func(t *testing.T) {
		t.Parallel()
		doc := docgrader.ParseMarkdown("doc.md", "# Quill setup guide\n\n## Step 1: Build the Quill binary\n\n### 1. Build the binary\n\n### 2.1. Verify the output\n")
		res := docgrader.CheckHeadingHierarchy(doc)
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("flags true Title Case headings", func(t *testing.T) {
		t.Parallel()
		doc := docgrader.ParseMarkdown("doc.md", "# Quill Webhook Relay\n\n## Quick Start\n\n## Architecture Overview\n\n## Step 1: Build The Binary\n")
		res := docgrader.CheckHeadingHierarchy(doc)
		assert.False(t, res.Passed)
		assert.Len(t, res.Violations, 4)
	})

	t.Run("fails skipped level and multiple H1s and Title Case", func(t *testing.T) {
		t.Parallel()
		doc := docgrader.ParseMarkdown("doc.md", "# First title\n\n### Skipped Level\n\n# Second H1\n")
		res := docgrader.CheckHeadingHierarchy(doc)
		assert.False(t, res.Passed)
		assert.GreaterOrEqual(t, len(res.Violations), 3)
	})
}

func TestCheckBannedWords(t *testing.T) {
	t.Parallel()

	t.Run("ignores banned words inside fenced code and inline code", func(t *testing.T) {
		t.Parallel()
		md := "# Guide\n\nRun `just build` to compile.\n\n```sh\n# simply a comment\necho 'basically ok'\n```\n"
		res := docgrader.CheckBannedWords(docgrader.ParseMarkdown("guide.md", md))
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("flags banned phrases in prose", func(t *testing.T) {
		t.Parallel()
		md := "# Guide\n\nSimply run the command in order to start. Please note that it is trivial.\n"
		res := docgrader.CheckBannedWords(docgrader.ParseMarkdown("guide.md", md))
		assert.False(t, res.Passed)
		assert.GreaterOrEqual(t, len(res.Violations), 4)
	})
}

func TestCheckSentenceLengths(t *testing.T) {
	t.Parallel()

	t.Run("passes concise procedural and prose sentences", func(t *testing.T) {
		t.Parallel()
		md := "# Setup\n\nQuill indexes Markdown files into a local SQLite database. Queries return ranked results in milliseconds.\n\n1. Run `quill init` in the repository root.\n2. Verify the output with `quill status`.\n"
		res := docgrader.CheckSentenceLengths(docgrader.ParseMarkdown("setup.md", md), 24, 30)
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("fails long procedural step and run-on prose", func(t *testing.T) {
		t.Parallel()
		md := "# Setup\n\n" +
			"This is an excessively long run-on sentence that keeps adding clause after clause without ever stopping to breathe so that readers lose track of the main subject and verb before they reach the final period at the very end of this sprawling paragraph which has way too many words.\n\n" +
			"1. Open the configuration file and carefully edit every single field including the host and port and timeout and retry count and TLS certificate path before saving the file and restarting the daemon.\n"
		res := docgrader.CheckSentenceLengths(docgrader.ParseMarkdown("setup.md", md), 24, 30)
		assert.False(t, res.Passed)
		assert.GreaterOrEqual(t, len(res.Violations), 2)
	})
}

func TestCheckLinkTextAndTargets(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.md"), []byte("# Config\n"), 0o600))
	docPath := filepath.Join(dir, "README.md")

	t.Run("passes descriptive links and existing relative targets", func(t *testing.T) {
		t.Parallel()
		md := "# Home\n\nSee the [configuration reference](config.md#ports) or [Go docs](https://go.dev).\n"
		res := docgrader.CheckLinkTextAndTargets(docgrader.ParseMarkdown(docPath, md), dir)
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("fails generic link text, raw URL text, and broken relative targets", func(t *testing.T) {
		t.Parallel()
		md := "# Home\n\n[Click here](config.md) or [https://example.com](https://example.com) or [missing guide](missing.md).\n"
		res := docgrader.CheckLinkTextAndTargets(docgrader.ParseMarkdown(docPath, md), dir)
		assert.False(t, res.Passed)
		assert.Len(t, res.Violations, 3)
	})
}

func TestCheckPreActionWarning(t *testing.T) {
	t.Parallel()

	t.Run("passes when warning precedes destructive command", func(t *testing.T) {
		t.Parallel()
		md := "# Reset\n\n> [!WARNING]\n> Purging deletes all indexed records permanently.\n\n```sh\nquill purge --force\n```\n"
		res := docgrader.CheckPreActionWarning(docgrader.ParseMarkdown("reset.md", md), `quill purge --force`)
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("fails when warning only appears after destructive command", func(t *testing.T) {
		t.Parallel()
		md := "# Reset\n\n```sh\nquill purge --force\n```\n\n> [!WARNING]\n> This deleted everything.\n"
		res := docgrader.CheckPreActionWarning(docgrader.ParseMarkdown("reset.md", md), `quill purge --force`)
		assert.False(t, res.Passed)
	})

	t.Run("ignores incidental prose mentions when procedural occurrence has warning", func(t *testing.T) {
		t.Parallel()
		readme := docgrader.ParseMarkdown("README.md", "# Quill\n\nSee the [reset guide](reset.md) before running `quill purge --force`.\n")
		arch := docgrader.ParseMarkdown("architecture.md", "# Architecture\n\nThe `quill purge --force` command truncates the WAL.\n")
		reset := docgrader.ParseMarkdown("reset.md", "# Reset\n\n> [!WARNING]\n> Purging deletes all indexed records permanently.\n\n```sh\nquill purge --force\n```\n")
		res := docgrader.CheckPreActionWarningInDocs([]docgrader.Document{readme, arch, reset}, `quill\s+purge\s+--force`)
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("fails when ordered procedural step lacks preceding warning", func(t *testing.T) {
		t.Parallel()
		readme := docgrader.ParseMarkdown("README.md", "# Quill\n\n1. Run `quill purge --force` to reset.\n")
		reset := docgrader.ParseMarkdown("reset.md", "# Reset\n\n> [!WARNING]\n> Destructive.\n\n```sh\nquill purge --force\n```\n")
		res := docgrader.CheckPreActionWarningInDocs([]docgrader.Document{readme, reset}, `quill\s+purge\s+--force`)
		assert.False(t, res.Passed)
	})

	t.Run("fails when only incidental prose mentions exist with no procedural occurrence", func(t *testing.T) {
		t.Parallel()
		readme := docgrader.ParseMarkdown("README.md", "# Quill\n\nMentions `quill purge --force` in prose only.\n")
		res := docgrader.CheckPreActionWarningInDocs([]docgrader.Document{readme}, `quill\s+purge\s+--force`)
		assert.False(t, res.Passed)
	})
}

func TestCheckPlaceholders(t *testing.T) {
	t.Parallel()

	t.Run("passes UPPER_SNAKE_CASE placeholders", func(t *testing.T) {
		t.Parallel()
		md := "# Auth\n\n```sh\nexport QUILL_TOKEN=<API_TOKEN>\n```\n"
		res := docgrader.CheckPlaceholders(docgrader.ParseMarkdown("auth.md", md))
		assert.True(t, res.Passed, res.Summary())
	})

	t.Run("fails your-*-here and changeme", func(t *testing.T) {
		t.Parallel()
		md := "# Auth\n\n```sh\nexport QUILL_TOKEN=your-token-here\nexport PASS=changeme\nexport KEY=<your-api-key>\n```\n"
		res := docgrader.CheckPlaceholders(docgrader.ParseMarkdown("auth.md", md))
		assert.False(t, res.Passed)
		assert.Len(t, res.Violations, 3)
	})
}

func TestCheckSourceFactsAndSanitization(t *testing.T) {
	t.Parallel()

	docs := []docgrader.Document{
		docgrader.ParseMarkdown("README.md", "# Quill\n\nDefault port is `8080`. Route: `GET /v1/search`.\n"),
		docgrader.ParseMarkdown("config.md", "# Config\n\nSet `max_retries` to `3`.\n"),
	}

	req := []docgrader.Fact{
		{Name: "default port", Pattern: `8080`},
		{Name: "search route", Pattern: `GET /v1/search`},
		{Name: "max_retries", Pattern: `max_retries`},
	}
	stale := []docgrader.Fact{
		{Name: "old port 9000", Pattern: `\b9000\b`},
	}
	assert.True(t, docgrader.CheckSourceFacts(docs, req, stale).Passed)

	badDocs := append(docs, docgrader.ParseMarkdown("leak.md", "Contact jane@internal.corp on port 9000.\n"))
	assert.False(t, docgrader.CheckSourceFacts(badDocs, req, stale).Passed)

	pii := []docgrader.Fact{{Name: "internal email", Pattern: `jane@internal\.corp`}}
	assert.True(t, docgrader.CheckSanitization(docs, pii).Passed)
	assert.False(t, docgrader.CheckSanitization(badDocs, pii).Passed)
}

func TestHTMLAndCSSAndSVGWCAG(t *testing.T) {
	t.Parallel()

	validHTML := `<!doctype html>
<html lang="en">
<body>
  <a class="skip-link" href="#main-content">Skip to main content</a>
  <header>
    <nav aria-label="Primary"><a href="/">Home</a></nav>
  </header>
  <nav aria-label="Sidebar"><a href="#api">API</a></nav>
  <main id="main-content">
    <h1>Meridian docs</h1>
    <h2>Architecture</h2>
    <svg role="img" aria-label="Architecture diagram"><title>Meridian architecture</title><rect width="10" height="10"/></svg>
    <svg aria-hidden="true"><path d="M0 0"/></svg>
  </main>
  <footer>Meridian</footer>
</body>
</html>`

	assert.True(t, docgrader.CheckHTMLLandmarksAndSkipLink(validHTML).Passed)
	assert.True(t, docgrader.CheckHTMLHeadings(validHTML).Passed)
	assert.True(t, docgrader.CheckAccessibleSVGs(validHTML).Passed)

	badHTML := `<html><body>
  <a href="/home">Home</a>
  <main><h1>One</h1><h3>Skipped</h3><h1>Two</h1>
  <svg><rect width="10" height="10"/></svg>
  </main>
</body></html>`

	assert.False(t, docgrader.CheckHTMLLandmarksAndSkipLink(badHTML).Passed)
	assert.False(t, docgrader.CheckHTMLHeadings(badHTML).Passed)
	assert.False(t, docgrader.CheckAccessibleSVGs(badHTML).Passed)

	validDualThemeCSS := `
:root {
  --bg-canvas: #f8fafc;
  --bg-surface: #ffffff;
  --text-primary: #0f172a;
}
[data-theme="dark"] {
  --bg-canvas: #181825;
  --bg-surface: #1e1e2e;
  --text-primary: #cdd6f4;
}
a:focus-visible, button:focus-visible {
  outline: 2px solid #2563eb;
  outline-offset: 2px;
}
`
	assert.True(t, docgrader.CheckCSSFocusAndContrast(validDualThemeCSS).Passed)

	badCSS := `
:root {
  --bg-canvas: #ffffff;
  --text-primary: #cccccc;
}
button:focus {
  outline: none;
}
`
	res := docgrader.CheckCSSFocusAndContrast(badCSS)
	assert.False(t, res.Passed)
	assert.GreaterOrEqual(t, len(res.Violations), 2)

	semanticPairedCSS := `
:root {
  --bg: #ffffff;
  --text: #0f172a;
  --warning-bg: #fef9c3;
  --warning-text: #713f12;
  --skip-bg: #1d4ed8;
  --skip-text: #ffffff;
  --diagram-bg: #f1f5f9;
  --diagram-text: #1e293b;
}
a:focus-visible {
  outline: 2px solid #1d4ed8;
}
`
	assert.True(t, docgrader.CheckCSSFocusAndContrast(semanticPairedCSS).Passed)

	badSemanticPairCSS := `
:root {
  --bg: #ffffff;
  --text: #0f172a;
  --warning-bg: #fef9c3;
  --warning-text: #eab308;
}
a:focus-visible {
  outline: 2px solid #1d4ed8;
}
`
	badSemanticRes := docgrader.CheckCSSFocusAndContrast(badSemanticPairCSS)
	assert.False(t, badSemanticRes.Passed)
	assert.Len(t, badSemanticRes.Violations, 1)
}
