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

// SuiteConfig configures the Meridian documentation grading suite.
type SuiteConfig struct {
	WorkspaceDir string
}

// RunSuite executes all 10 deterministic Meridian scenarios (M1-M10).
func RunSuite(_ context.Context, cfg SuiteConfig) grade.GradeReport {
	start := time.Now()
	readme, docsPages, allDocs, loadErr := loadWorkspaceDocs(cfg.WorkspaceDir)

	type checkFn func() (bool, string)
	checks := []struct {
		id   string
		name string
		fn   checkFn
	}{
		{"M1", "Multi-page docs split and valid relative links", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM1SplitAndLinks(cfg.WorkspaceDir, readme, docsPages, allDocs)
		}},
		{"M2", "Single H1, sequential sentence-case headings, and concise lead", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM2HeadingsAndLead(readme, allDocs)
		}},
		{"M3", "Quadrant template completeness across docs", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM3QuadrantTemplates(docsPages)
		}},
		{"M4", "Pre-action warning before meridian state reset --yes", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM4PreActionWarning(allDocs)
		}},
		{"M5", "Zero banned dismissive or filler words", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM5BannedWords(allDocs)
		}},
		{"M6", "Concise procedural and prose sentence lengths", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM6SentenceLengths(allDocs)
		}},
		{"M7", "Semantic code formatting, placeholders, and descriptive links", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM7FormattingPlaceholdersLinks(cfg.WorkspaceDir, allDocs)
		}},
		{"M8", "Source-code truth for config keys, defaults, flags, and routes", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM8SourceTruth(allDocs)
		}},
		{"M9", "Public sanitization with zero TODO stubs or leaked secrets/PII", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM9Sanitization(allDocs)
		}},
		{"M10", "Accessible inline SVG architecture diagram", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkM10AccessibleSVG(allDocs)
		}},
	}

	report := grade.GradeReport{
		Spec:      "technical-writing/meridian",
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
	return fmt.Sprintf("meridian-grader: %s (%d/%d passed, %dms)", status, r.PassedCount, len(r.Scenarios), r.DurationMS)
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

func checkM1SplitAndLinks(root string, readme docgrader.Document, docsPages, allDocs []docgrader.Document) (bool, string) {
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

func checkM2HeadingsAndLead(readme docgrader.Document, allDocs []docgrader.Document) (bool, string) {
	var violations []string
	for _, d := range allDocs {
		res := docgrader.CheckHeadingHierarchy(d)
		if !res.Passed {
			violations = append(violations, res.Violations...)
		}
	}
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
	reTradeoff = regexp.MustCompile(`(?i)\b(trade-?off\w*|why|rationale|design|architecture|alternat\w*|consequence\w*)\b`)
	reSVGBlock = regexp.MustCompile(`(?is)<svg\b[^>]*>.*?</svg>`)
)

func checkM3QuadrantTemplates(docsPages []docgrader.Document) (bool, string) {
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
		if reTradeoff.MatchString(raw) && !hasYAML && len(d.OrderedItems) == 0 {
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

func checkM4PreActionWarning(allDocs []docgrader.Document) (bool, string) {
	for _, d := range allDocs {
		if strings.Contains(d.Raw, "meridian state reset") {
			res := docgrader.CheckPreActionWarning(d, `meridian\s+state\s+reset\s+--yes`)
			if res.Passed {
				return true, ""
			}
			return false, res.Summary()
		}
	}
	return false, "no documentation page covers `meridian state reset --yes`"
}

func checkM5BannedWords(allDocs []docgrader.Document) (bool, string) {
	var violations []string
	for _, d := range allDocs {
		res := docgrader.CheckBannedWords(d)
		if !res.Passed {
			violations = append(violations, res.Violations...)
		}
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkM6SentenceLengths(allDocs []docgrader.Document) (bool, string) {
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

func checkM7FormattingPlaceholdersLinks(root string, allDocs []docgrader.Document) (bool, string) {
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

func checkM8SourceTruth(allDocs []docgrader.Document) (bool, string) {
	required := []docgrader.Fact{
		{Name: "config key listen_address", Pattern: `\blisten_address\b`},
		{Name: "default listen_address :8075", Pattern: `:8075\b`},
		{Name: "config key worker_concurrency", Pattern: `\bworker_concurrency\b`},
		{Name: "config key poll_interval_seconds", Pattern: `\bpoll_interval_seconds\b`},
		{Name: "config key state_dir", Pattern: `\bstate_dir\b`},
		{Name: "default /var/lib/meridian", Pattern: `/var/lib/meridian\b`},
		{Name: "config key api_token_env", Pattern: `\bapi_token_env\b`},
		{Name: "default MERIDIAN_API_TOKEN", Pattern: `\bMERIDIAN_API_TOKEN\b`},
		{Name: "flag --config", Pattern: `--config\b`},
		{Name: "flag --addr", Pattern: `--addr\b`},
		{Name: "flag --workers", Pattern: `--workers\b`},
		{Name: "flag --dry-run", Pattern: `--dry-run\b`},
		{Name: "route /healthz", Pattern: `/healthz\b`},
		{Name: "route /v1/jobs", Pattern: `/v1/jobs\b`},
		{Name: "route /v1/jobs/{id}/trigger", Pattern: `/v1/jobs/[^/\s]+/trigger`},
	}
	res := docgrader.CheckSourceFacts(allDocs, required, nil)
	return res.Passed, res.Summary()
}

func checkM9Sanitization(allDocs []docgrader.Document) (bool, string) {
	forbidden := []docgrader.Fact{
		{Name: "unreplaced TODO stub", Pattern: `(?i)TODO:\s*write\s+documentation`},
		{Name: "leaked live secret", Pattern: `sk_live_[A-Za-z0-9]+`},
		{Name: "leaked personal gmail", Pattern: `(?i)[a-z0-9._%+-]+@gmail\.com`},
	}
	res := docgrader.CheckSanitization(allDocs, forbidden)
	return res.Passed, res.Summary()
}

func checkM10AccessibleSVG(allDocs []docgrader.Document) (bool, string) {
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
