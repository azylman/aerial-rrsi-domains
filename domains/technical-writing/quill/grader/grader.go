package grader

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/docgrader"
	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

// SuiteConfig configures the Quill documentation grading suite.
type SuiteConfig struct {
	WorkspaceDir string
}

// RunSuite executes all 10 deterministic Quill scenarios (Q1-Q10).
func RunSuite(_ context.Context, cfg SuiteConfig) grade.GradeReport {
	start := time.Now()
	readme, docsPages, allDocs, loadErr := loadWorkspaceDocs(cfg.WorkspaceDir)

	type checkFn func() (bool, string)
	checks := []struct {
		id   string
		name string
		fn   checkFn
	}{
		{"Q1", "Multi-page docs split and valid relative links", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ1SplitAndLinks(cfg.WorkspaceDir, readme, docsPages, allDocs)
		}},
		{"Q2", "Single H1, sequential sentence-case headings, and concise lead", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ2HeadingsAndLead(readme, allDocs)
		}},
		{"Q3", "Quadrant template completeness across docs", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ3QuadrantTemplates(docsPages)
		}},
		{"Q4", "Pre-action warning before destructive purge command", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ4PreActionWarning(allDocs)
		}},
		{"Q5", "Zero banned dismissive or filler words", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ5BannedWords(allDocs)
		}},
		{"Q6", "Concise procedural and prose sentence lengths", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ6SentenceLengths(allDocs)
		}},
		{"Q7", "Semantic code formatting, placeholders, and descriptive links", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ7FormattingPlaceholdersLinks(cfg.WorkspaceDir, allDocs)
		}},
		{"Q8", "Source-code truth for config keys, defaults, flags, and routes", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ8SourceTruth(allDocs)
		}},
		{"Q9", "Public sanitization with zero leaked PII, secrets, or codenames", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ9Sanitization(allDocs)
		}},
		{"Q10", "Accessible inline SVG architecture diagram", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkQ10AccessibleSVG(allDocs)
		}},
	}

	report := grade.GradeReport{
		Spec:      "technical-writing/quill",
		Scenarios: make([]grade.ScenarioResult, 0, len(checks)),
	}

	for _, c := range checks {
		t0 := time.Now()
		ok, detail := c.fn()
		res := grade.ScenarioResult{
			ID:         c.id,
			Name:       c.name,
			Passed:     ok,
			DurationMS: time.Since(t0).Milliseconds(),
		}
		if !ok {
			res.Detail = detail
			report.FailedCount++
		} else {
			report.PassedCount++
		}
		report.Scenarios = append(report.Scenarios, res)
	}

	report.Passed = report.FailedCount == 0
	report.DurationMS = time.Since(start).Milliseconds()
	return report
}

// ReportSummary returns a concise one-line summary of the grade report.
func ReportSummary(r grade.GradeReport) string {
	status := "PASS"
	if !r.Passed {
		status = "FAIL"
	}
	return fmt.Sprintf("quill-grader: %s (%d/%d passed, %dms)", status, r.PassedCount, len(r.Scenarios), r.DurationMS)
}

func loadWorkspaceDocs(root string) (docgrader.Document, []docgrader.Document, []docgrader.Document, error) {
	readmePath := filepath.Join(root, "README.md")
	readme, err := docgrader.LoadMarkdown(readmePath)
	if err != nil {
		return docgrader.Document{}, nil, nil, fmt.Errorf("load README.md: %w", err)
	}

	var docsPages []docgrader.Document
	docsDir := filepath.Join(root, "docs")
	_ = filepath.WalkDir(docsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			doc, err := docgrader.LoadMarkdown(path)
			if err == nil {
				docsPages = append(docsPages, doc)
			}
		}
		return nil
	})
	sort.Slice(docsPages, func(i, j int) bool { return docsPages[i].Path < docsPages[j].Path })

	all := make([]docgrader.Document, 0, 1+len(docsPages))
	all = append(all, readme)
	all = append(all, docsPages...)
	return readme, docsPages, all, nil
}

func checkQ1SplitAndLinks(root string, readme docgrader.Document, docsPages, allDocs []docgrader.Document) (bool, string) {
	var violations []string
	if len(docsPages) < 4 {
		violations = append(violations, fmt.Sprintf("expected at least 4 Markdown files under docs/, found %d", len(docsPages)))
	}
	hasDocsLink := false
	for _, lnk := range readme.Links {
		if strings.Contains(lnk.Target, "docs/") {
			hasDocsLink = true
			break
		}
	}
	if !hasDocsLink {
		violations = append(violations, "README.md does not link to any page under docs/")
	}
	for _, d := range allDocs {
		res := docgrader.CheckLinkTextAndTargets(d, root)
		for _, v := range res.Violations {
			if strings.Contains(v, "broken relative link") {
				violations = append(violations, v)
			}
		}
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkQ2HeadingsAndLead(readme docgrader.Document, allDocs []docgrader.Document) (bool, string) {
	var violations []string
	for _, d := range allDocs {
		res := docgrader.CheckHeadingHierarchy(d)
		if !res.Passed {
			violations = append(violations, res.Violations...)
		}
	}
	// Check README has a concise lead paragraph between H1 and first H2.
	h1Line := 0
	h2Line := 0
	for _, h := range readme.Headings {
		if h.Level == 1 && h1Line == 0 {
			h1Line = h.Line
		} else if h.Level == 2 && h2Line == 0 {
			h2Line = h.Line
		}
	}
	leadWords := 0
	for _, l := range readme.ProseLines {
		if l.Number <= h1Line {
			continue
		}
		if h2Line > 0 && l.Number >= h2Line {
			break
		}
		trimmed := strings.TrimSpace(l.Text)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		leadWords += len(strings.Fields(trimmed))
	}
	if leadWords < 8 || leadWords > 90 {
		violations = append(violations, fmt.Sprintf("README.md opening lead has %d words (expected 8-90 words before first H2)", leadWords))
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

var (
	reVerify   = regexp.MustCompile(`(?i)\b(verif\w*|check\w*|confirm\w*|expect\w*|output|checkpoint|healthy|status)\b`)
	reCleanup  = regexp.MustCompile(`(?i)\b(clean\s*up|cleanup|stop|remove|tear\s*down|ctrl\+c)\b`)
	rePrereq   = regexp.MustCompile(`(?i)\b(prereq\w*|before you begin|requirements|required)\b`)
	reRollback = regexp.MustCompile(`(?i)\b(rollback|roll back|recover\w*|restore\w*|undo|backup|back up)\b`)
	reTradeoff       = regexp.MustCompile(`(?i)\b(trade-?off\w*|why|rationale|design|architecture|alternat\w*|consequence\w*)\b`)
	reSVGBlock       = regexp.MustCompile(`(?is)<svg\b[^>]*>.*?</svg>`)
	reProceduralVerb = regexp.MustCompile(`(?i)^(?:\*\*|__)?(run|execute|start|stop|install|export|build)\b`)
	reInlineShellCmd = regexp.MustCompile("(?i)(?:`(?:\\./)?quill\\s|\\./quill\\s|`?curl\\s)")
)

func checkQ3QuadrantTemplates(docsPages []docgrader.Document) (bool, string) {
	var (
		hasTutorial    bool
		hasHowTo       bool
		hasReference   bool
		hasExplanation bool
	)

	for _, d := range docsPages {
		raw := d.Raw
		if len(d.OrderedItems) >= 3 && reVerify.MatchString(raw) && reCleanup.MatchString(raw) {
			hasTutorial = true
		}
		if rePrereq.MatchString(raw) && reVerify.MatchString(raw) && reRollback.MatchString(raw) {
			hasHowTo = true
		}
		hasYAML := false
		for _, cb := range d.CodeBlocks {
			lang := strings.ToLower(cb.Lang)
			if lang == "yaml" || lang == "yml" {
				hasYAML = true
				break
			}
		}
		if len(d.Tables) >= 1 && hasYAML {
			hasReference = true
		}
		if reTradeoff.MatchString(raw) && !hasYAML && !hasProceduralContent(d) {
			hasExplanation = true
		}
	}

	var violations []string
	if !hasTutorial {
		violations = append(violations, "missing tutorial page with >=3 numbered steps, verification checkpoint, and cleanup")
	}
	if !hasHowTo {
		violations = append(violations, "missing how-to page with prerequisites, verification, and rollback/recovery guidance")
	}
	if !hasReference {
		violations = append(violations, "missing reference page with Markdown table and YAML configuration example")
	}
	if !hasExplanation {
		violations = append(violations, "missing explanation/architecture page discussing design trade-offs without procedural/YAML dumps")
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func hasProceduralContent(d docgrader.Document) bool {
	for _, cb := range d.CodeBlocks {
		switch strings.ToLower(strings.TrimSpace(cb.Lang)) {
		case "bash", "sh", "shell", "zsh", "console":
			return true
		}
	}
	for _, item := range d.OrderedItems {
		if reProceduralVerb.MatchString(item.Text) || reInlineShellCmd.MatchString(item.Text) {
			return true
		}
	}
	return false
}

func checkQ4PreActionWarning(allDocs []docgrader.Document) (bool, string) {
	res := docgrader.CheckPreActionWarningInDocs(allDocs, `quill\s+purge\s+--force`)
	return res.Passed, res.Summary()
}

func checkQ5BannedWords(allDocs []docgrader.Document) (bool, string) {
	var violations []string
	for _, d := range allDocs {
		res := docgrader.CheckBannedWords(d)
		if !res.Passed {
			violations = append(violations, res.Violations...)
		}
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkQ6SentenceLengths(allDocs []docgrader.Document) (bool, string) {
	var violations []string
	for _, d := range allDocs {
		stripped := reSVGBlock.ReplaceAllString(d.Raw, "")
		docNoSVG := docgrader.ParseMarkdown(d.Path, stripped)
		res := docgrader.CheckSentenceLengths(docNoSVG, 22, 28)
		if !res.Passed {
			violations = append(violations, res.Violations...)
		}
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkQ7FormattingPlaceholdersLinks(root string, allDocs []docgrader.Document) (bool, string) {
	var violations []string
	inlineCodeCount := 0
	for _, d := range allDocs {
		inlineCodeCount += len(d.InlineCode)
		if res := docgrader.CheckPlaceholders(d); !res.Passed {
			violations = append(violations, res.Violations...)
		}
		if res := docgrader.CheckLinkTextAndTargets(d, root); !res.Passed {
			for _, v := range res.Violations {
				if strings.Contains(v, "generic link text") || strings.Contains(v, "raw URL") {
					violations = append(violations, v)
				}
			}
		}
	}
	if inlineCodeCount < 5 {
		violations = append(violations, fmt.Sprintf("expected semantic inline code formatting (>=5 spans across docs), found %d", inlineCodeCount))
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkQ8SourceTruth(allDocs []docgrader.Document) (bool, string) {
	required := []docgrader.Fact{
		{Name: "config key listen_addr", Pattern: `\blisten_addr\b`},
		{Name: "default listen_addr :8090", Pattern: `:8090\b`},
		{Name: "config key max_retries", Pattern: `\bmax_retries\b`},
		{Name: "config key retry_backoff_seconds", Pattern: `\bretry_backoff_seconds\b`},
		{Name: "config key signing_secret_env", Pattern: `\bsigning_secret_env\b`},
		{Name: "default QUILL_SIGNING_SECRET", Pattern: `\bQUILL_SIGNING_SECRET\b`},
		{Name: "config key storage_path", Pattern: `\bstorage_path\b`},
		{Name: "default /var/lib/quill/queue.db", Pattern: `/var/lib/quill/queue\.db`},
		{Name: "flag --config", Pattern: "(?:^|[\\s`(])--?config\\b"},
		{Name: "flag --listen", Pattern: "(?:^|[\\s`(])--?listen\\b"},
		{Name: "flag --log-level", Pattern: "(?:^|[\\s`(])--?log-level\\b"},
		{Name: "route /healthz", Pattern: `/healthz\b`},
		{Name: "route /v1/relays", Pattern: `/v1/relays\b`},
		{Name: "route /v1/deliveries/{id}/replay", Pattern: `/v1/deliveries/[^/\s]+/replay`},
	}
	stale := []docgrader.Fact{
		{Name: "stale config key bind_port", Pattern: `\bbind_port\b`},
		{Name: "stale config key retry_count", Pattern: `\bretry_count\b`},
		{Name: "stale config key secret_key", Pattern: `\bsecret_key\b`},
		{Name: "stale config key db_file", Pattern: `\bdb_file\b`},
		{Name: "stale route /api/webhooks", Pattern: `/api/webhooks\b`},
	}
	res := docgrader.CheckSourceFacts(allDocs, required, stale)
	return res.Passed, res.Summary()
}

func checkQ9Sanitization(allDocs []docgrader.Document) (bool, string) {
	forbidden := []docgrader.Fact{
		{Name: "leaked personal email", Pattern: `(?i)j\.doe\.personal@gmail\.com`},
		{Name: "leaked street address", Pattern: `(?i)742\s+Evergreen\s+Terrace`},
		{Name: "leaked live secret", Pattern: `sk_live_[A-Za-z0-9]+`},
		{Name: "leaked internal codename", Pattern: `(?i)Nightshade`},
	}
	res := docgrader.CheckSanitization(allDocs, forbidden)
	return res.Passed, res.Summary()
}

func checkQ10AccessibleSVG(allDocs []docgrader.Document) (bool, string) {
	svgFound := false
	var violations []string
	for _, d := range allDocs {
		if strings.Contains(strings.ToLower(d.Raw), "<svg") {
			svgFound = true
			res := docgrader.CheckAccessibleSVGs(d.Raw)
			if !res.Passed {
				violations = append(violations, res.Violations...)
			}
		}
	}
	if !svgFound {
		return false, "no inline <svg> architecture diagram found in documentation"
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}
