package grader

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/azylman/aerial-rrsi-domains/pkg/docgrader"
	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"golang.org/x/net/html"
)

// SuiteConfig configures the Folio HTML/CSS documentation portal grading suite.
type SuiteConfig struct {
	WorkspaceDir string
}

type htmlPage struct {
	relPath string
	absPath string
	raw     string
}

// RunSuite executes all 10 deterministic Folio scenarios (F1-F10).
func RunSuite(_ context.Context, cfg SuiteConfig) grade.GradeReport {
	start := time.Now()
	pages, cssContent, loadErr := loadPortal(cfg.WorkspaceDir)

	type checkFn func() (bool, string)
	checks := []struct {
		id   string
		name string
		fn   checkFn
	}{
		{"F1", "Semantic landmarks and distinct nav aria-labels", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF1Landmarks(pages)
		}},
		{"F2", "Skip-to-main-content link on every page", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF2SkipLink(pages)
		}},
		{"F3", "Single H1 and sequential sentence-case headings", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF3Headings(pages)
		}},
		{"F4", "Visible :focus-visible outline without bare outline: none", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF4FocusVisible(cssContent)
		}},
		{"F5", "Dual-theme >= 4.5:1 contrast in light and dark CSS", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF5DualThemeContrast(cssContent)
		}},
		{"F6", "Informative SVG accessibility (role=img, aria-label, title)", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF6InformativeSVG(pages)
		}},
		{"F7", "Decorative SVG aria-hidden=true and image alt attributes", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF7DecorativeSVGAndImgAlt(pages)
		}},
		{"F8", "Zero banned dismissive words and descriptive link text", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF8BannedWordsAndLinks(pages)
		}},
		{"F9", "Pre-action warning before folio flush --all, placeholders, and code formatting", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF9SafetyAndFormatting(pages)
		}},
		{"F10", "Valid internal links and semantic reference table", func() (bool, string) {
			if loadErr != nil {
				return false, loadErr.Error()
			}
			return checkF10LinksAndReferenceTable(cfg.WorkspaceDir, pages)
		}},
	}

	report := grade.GradeReport{
		Spec:      "technical-writing/folio",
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
	return fmt.Sprintf("folio-grader: %s (%d/%d passed, %dms)", status, r.PassedCount, len(r.Scenarios), r.DurationMS)
}

func loadPortal(root string) ([]htmlPage, string, error) {
	relFiles := []string{"index.html", filepath.Join("docs", "guide.html"), filepath.Join("docs", "reference.html")}
	pages := make([]htmlPage, 0, len(relFiles))
	for _, rel := range relFiles {
		abs := filepath.Join(root, rel)
		b, err := os.ReadFile(abs)
		if err != nil {
			return nil, "", fmt.Errorf("read %s: %w", rel, err)
		}
		pages = append(pages, htmlPage{relPath: rel, absPath: abs, raw: string(b)})
	}
	cssBytes, err := os.ReadFile(filepath.Join(root, "styles.css"))
	if err != nil {
		return nil, "", fmt.Errorf("read styles.css: %w", err)
	}
	return pages, string(cssBytes), nil
}

func checkF1Landmarks(pages []htmlPage) (bool, string) {
	var violations []string
	for _, p := range pages {
		res := docgrader.CheckHTMLLandmarksAndSkipLink(p.raw)
		for _, v := range res.Violations {
			if strings.Contains(v, "skip") || strings.Contains(v, "first focusable") {
				continue
			}
			violations = append(violations, fmt.Sprintf("%s: %s", p.relPath, v))
		}
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkF2SkipLink(pages []htmlPage) (bool, string) {
	var violations []string
	for _, p := range pages {
		res := docgrader.CheckHTMLLandmarksAndSkipLink(p.raw)
		for _, v := range res.Violations {
			if strings.Contains(v, "skip") || strings.Contains(v, "first focusable") || strings.Contains(v, "missing an id") {
				violations = append(violations, fmt.Sprintf("%s: %s", p.relPath, v))
			}
		}
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkF3Headings(pages []htmlPage) (bool, string) {
	var violations []string
	for _, p := range pages {
		res := docgrader.CheckHTMLHeadings(p.raw)
		if !res.Passed {
			for _, v := range res.Violations {
				violations = append(violations, fmt.Sprintf("%s: %s", p.relPath, v))
			}
		}
		doc, err := html.Parse(strings.NewReader(p.raw))
		if err != nil {
			continue
		}
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '6' {
				txt := strings.TrimSpace(extractText(n))
				if bad := checkHTMLHeadingSentenceCase(txt); len(bad) > 0 {
					violations = append(violations, fmt.Sprintf("%s: heading %q not in sentence case (%s)", p.relPath, txt, strings.Join(bad, ", ")))
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

var allowedHTMLProperNouns = map[string]struct{}{
	"Folio": {}, "HTTP": {}, "HTTPS": {}, "API": {}, "CLI": {}, "TCP": {}, "YAML": {}, "JSON": {}, "SVG": {}, "HTML": {}, "CSS": {}, "KV": {},
}

func checkHTMLHeadingSentenceCase(heading string) []string {
	tokens := strings.Fields(heading)
	var bad []string
	wordIdx := 0
	for _, rawTok := range tokens {
		tok := strings.Trim(rawTok, ".,:;!?()[]{}\"'`—–-")
		if tok == "" {
			continue
		}
		wordIdx++
		if wordIdx == 1 {
			continue
		}
		if _, ok := allowedHTMLProperNouns[tok]; ok {
			continue
		}
		if strings.ContainsAny(tok, "0123456789/._-") {
			continue
		}
		runes := []rune(tok)
		if len(runes) > 0 && unicode.IsUpper(runes[0]) {
			// Allow ALL-CAPS acronyms.
			allUpper := true
			for _, r := range runes {
				if unicode.IsLetter(r) && !unicode.IsUpper(r) {
					allUpper = false
					break
				}
			}
			if !allUpper {
				bad = append(bad, tok)
			}
		}
	}
	return bad
}

func checkF4FocusVisible(cssContent string) (bool, string) {
	res := docgrader.CheckCSSFocusAndContrast(cssContent)
	var violations []string
	for _, v := range res.Violations {
		if strings.Contains(v, "focus") || strings.Contains(v, "outline") {
			violations = append(violations, v)
		}
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkF5DualThemeContrast(cssContent string) (bool, string) {
	res := docgrader.CheckCSSFocusAndContrast(cssContent)
	var violations []string
	for _, v := range res.Violations {
		if strings.Contains(v, "contrast") {
			violations = append(violations, v)
		}
	}
	lower := strings.ToLower(cssContent)
	if !strings.Contains(lower, "prefers-color-scheme: dark") && !strings.Contains(lower, `data-theme="dark"`) && !strings.Contains(lower, "data-theme='dark'") {
		violations = append(violations, "styles.css missing dark theme definition")
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkF6InformativeSVG(pages []htmlPage) (bool, string) {
	informativeCount := 0
	var violations []string
	for _, p := range pages {
		doc, err := html.Parse(strings.NewReader(p.raw))
		if err != nil {
			continue
		}
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.Data == "svg" {
				if strings.EqualFold(strings.TrimSpace(attrVal(n, "aria-hidden")), "true") {
					return
				}
				informativeCount++
				return
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		res := docgrader.CheckAccessibleSVGs(p.raw)
		if !res.Passed {
			for _, v := range res.Violations {
				violations = append(violations, fmt.Sprintf("%s: %s", p.relPath, v))
			}
		}
	}
	if informativeCount == 0 {
		violations = append(violations, "no informative <svg> diagram found across HTML pages")
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkF7DecorativeSVGAndImgAlt(pages []htmlPage) (bool, string) {
	var violations []string
	for _, p := range pages {
		res := docgrader.CheckAccessibleSVGs(p.raw)
		if !res.Passed {
			for _, v := range res.Violations {
				violations = append(violations, fmt.Sprintf("%s: %s", p.relPath, v))
			}
		}
		doc, err := html.Parse(strings.NewReader(p.raw))
		if err != nil {
			continue
		}
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.Data == "img" {
				if !hasAttr(n, "alt") {
					violations = append(violations, fmt.Sprintf("%s: <img> missing alt attribute", p.relPath))
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

var genericHTMLLinks = map[string]struct{}{
	"click here": {}, "here": {}, "read more": {}, "this link": {}, "link": {}, "more": {}, "learn more": {},
}

func checkF8BannedWordsAndLinks(pages []htmlPage) (bool, string) {
	var violations []string
	for _, p := range pages {
		doc, err := html.Parse(strings.NewReader(p.raw))
		if err != nil {
			continue
		}
		// Extract visible prose outside <code>/<pre>/<script>/<style> for banned-word check.
		prose := extractNonCodeProse(doc)
		md := docgrader.ParseMarkdown(p.relPath, prose)
		if res := docgrader.CheckBannedWords(md); !res.Passed {
			violations = append(violations, res.Violations...)
		}

		// Check link text.
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.Data == "a" {
				txt := strings.ToLower(strings.TrimSpace(extractText(n)))
				if _, bad := genericHTMLLinks[txt]; bad {
					violations = append(violations, fmt.Sprintf("%s: generic link text %q", p.relPath, strings.TrimSpace(extractText(n))))
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

var (
	reCodeFlush   = regexp.MustCompile(`(?is)<code[^>]*>[^<]*folio\s+flush\s+--all[^<]*</code>`)
	reWarnKeyword = regexp.MustCompile(`(?i)\b(warning|caution|danger|destructive)\b`)
	reFlushCmd    = regexp.MustCompile(`folio\s+flush\s+--all`)
)

func checkF9SafetyAndFormatting(pages []htmlPage) (bool, string) {
	var violations []string
	foundFlush := false
	for _, p := range pages {
		md := docgrader.ParseMarkdown(p.relPath, p.raw)
		if res := docgrader.CheckPlaceholders(md); !res.Passed {
			violations = append(violations, res.Violations...)
		}
		if reFlushCmd.MatchString(p.raw) {
			foundFlush = true
			if !reCodeFlush.MatchString(p.raw) {
				violations = append(violations, fmt.Sprintf("%s: `folio flush --all` must be wrapped in <code>", p.relPath))
			}
			flushLoc := reFlushCmd.FindStringIndex(p.raw)
			before := p.raw[:flushLoc[0]]
			if !reWarnKeyword.MatchString(before) {
				violations = append(violations, fmt.Sprintf("%s: warning/caution must appear BEFORE `folio flush --all`", p.relPath))
			}
		}
	}
	if !foundFlush {
		violations = append(violations, "no page documents `folio flush --all`")
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func checkF10LinksAndReferenceTable(root string, pages []htmlPage) (bool, string) {
	var violations []string
	hasSemanticRefTable := false

	for _, p := range pages {
		doc, err := html.Parse(strings.NewReader(p.raw))
		if err != nil {
			continue
		}
		pageDir := filepath.Dir(p.absPath)
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.Data == "a" {
				href := strings.TrimSpace(attrVal(n, "href"))
				if href != "" && !strings.HasPrefix(href, "#") && !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") && !strings.HasPrefix(href, "mailto:") {
					target := href
					if idx := strings.IndexAny(target, "#?"); idx >= 0 {
						target = target[:idx]
					}
					if target != "" {
						var resolved string
						if strings.HasPrefix(target, "/") {
							resolved = filepath.Join(root, strings.TrimPrefix(target, "/"))
						} else {
							resolved = filepath.Join(pageDir, target)
						}
						if _, err := os.Stat(resolved); err != nil {
							violations = append(violations, fmt.Sprintf("%s: broken internal link %q", p.relPath, href))
						}
					}
				}
			}
			if n.Type == html.ElementNode && n.Data == "table" && strings.HasSuffix(p.relPath, "reference.html") {
				if hasChildTag(n, "thead") && hasDescendantThScopeCol(n) {
					hasSemanticRefTable = true
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	}

	if !hasSemanticRefTable {
		violations = append(violations, "docs/reference.html missing semantic <table> with <thead> and <th scope=\"col\">")
	}
	return len(violations) == 0, strings.Join(violations, "; ")
}

func attrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func extractText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func extractNonCodeProse(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "code", "pre", "script", "style", "head":
				return
			}
		}
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
			b.WriteByte(' ')
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func hasChildTag(n *html.Node, tag string) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == tag {
			return true
		}
	}
	return false
}

func hasDescendantThScopeCol(n *html.Node) bool {
	found := false
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if found {
			return
		}
		if cur.Type == html.ElementNode && cur.Data == "th" && strings.EqualFold(strings.TrimSpace(attrVal(cur, "scope")), "col") {
			found = true
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return found
}
