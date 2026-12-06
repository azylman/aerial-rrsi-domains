package docgrader

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// CheckResult is the structured outcome of any deterministic docgrader check.
type CheckResult struct {
	Passed     bool
	Violations []string
}

// Summary returns a single-line human-readable summary of the check result.
func (r CheckResult) Summary() string {
	if r.Passed {
		return "passed"
	}
	return strings.Join(r.Violations, "; ")
}

// allowedHeadingProperNouns lists acronyms and proper nouns exempt from
// sentence-case lowercase requirements in Markdown headings.
var allowedHeadingProperNouns = map[string]struct{}{
	"HTTP": {}, "HTTPS": {}, "API": {}, "APIs": {}, "CLI": {}, "YAML": {}, "JSON": {},
	"SVG": {}, "SVGs": {}, "TLS": {}, "SQL": {}, "URL": {}, "URLs": {}, "ID": {}, "IDs": {},
	"WCAG": {}, "Go": {}, "README": {}, "Quill": {}, "Folio": {}, "Meridian": {},
	"HTML": {}, "CSS": {}, "DOM": {}, "ARIA": {}, "REST": {}, "gRPC": {}, "TCP": {}, "UDP": {},
	"IP": {}, "DNS": {}, "SSH": {}, "JWT": {}, "OAuth": {}, "UUID": {}, "UTF-8": {}, "ASCII": {},
	"UI": {}, "UX": {}, "SDK": {}, "EOF": {}, "TTL": {}, "LRU": {}, "FIFO": {}, "POSIX": {},
	"Linux": {}, "macOS": {}, "Windows": {}, "Docker": {}, "Kubernetes": {}, "PostgreSQL": {},
	"Postgres": {}, "SQLite": {}, "NATS": {}, "GitHub": {}, "Markdown": {}, "CommonMark": {},
	"GFM": {}, "RFC": {}, "ISO": {}, "UTC": {}, "PT": {}, "PST": {}, "PDT": {}, "OK": {},
	"GET": {}, "POST": {}, "PUT": {}, "PATCH": {}, "DELETE": {}, "HEAD": {}, "OPTIONS": {},
	"MCP": {}, "RRSI": {}, "SSE": {}, "WebSocket": {}, "Cron": {}, "Prometheus": {},
	"OpenTelemetry": {}, "OTLP": {}, "SLA": {}, "SLO": {}, "SLI": {}, "RBAC": {}, "CORS": {},
	"CSRF": {}, "XSS": {}, "CSP": {}, "CRUD": {}, "CI": {}, "CD": {}, "PR": {}, "PRs": {},
	"DB": {}, "ORM": {}, "GC": {}, "CPU": {}, "GPU": {}, "RAM": {}, "NVMe": {}, "I/O": {},
	"OS": {}, "VM": {}, "PID": {}, "MIME": {}, "PEM": {}, "RSA": {}, "HMAC": {}, "SHA": {},
	"AES": {}, "MD5": {}, "Base64": {}, "FAQ": {}, "CHANGELOG": {}, "LICENSE": {},
	"Makefile": {}, "Dockerfile": {}, "NixOS": {}, "Flux": {}, "Restate": {}, "Redis": {},
	"Valkey": {}, "Nginx": {}, "Grafana": {}, "JSON-RPC": {}, "OpenAPI": {}, "GraphQL": {},
}

// CheckHeadingHierarchy verifies:
//   - exactly one H1 heading,
//   - zero skipped heading levels (e.g. H1 -> H3),
//   - sentence-case headings (allowing proper nouns, acronyms, and inline code).
func CheckHeadingHierarchy(doc Document) CheckResult {
	var violations []string

	h1Count := 0
	prevLevel := 0
	for _, h := range doc.Headings {
		if h.Level == 1 {
			h1Count++
		}
		if prevLevel > 0 && h.Level > prevLevel+1 {
			violations = append(violations, fmt.Sprintf("%s:%d skipped heading level H%d -> H%d (%q)", doc.Path, h.Line, prevLevel, h.Level, h.Text))
		}
		prevLevel = h.Level

		if badWords := checkSentenceCase(h.Text); len(badWords) > 0 {
			violations = append(violations, fmt.Sprintf("%s:%d heading not in sentence case (%q: unexpected capitalization on %s)", doc.Path, h.Line, h.Text, strings.Join(badWords, ", ")))
		}
	}

	if h1Count != 1 {
		violations = append(violations, fmt.Sprintf("%s: expected exactly 1 H1 heading, found %d", doc.Path, h1Count))
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

var numberedPrefixRe = regexp.MustCompile(`^\d+(?:\.\d+)*[.):]$`)

func checkSentenceCase(heading string) []string {
	// Strip inline code spans so symbols like `MyStruct` are ignored.
	cleaned := inlineCodeRe.ReplaceAllString(heading, " ")
	// Strip Markdown link targets, keeping link text.
	cleaned = inlineLinkRe.ReplaceAllString(cleaned, "$1")

	tokens := strings.Fields(cleaned)
	var bad []string
	wordIdx := 0
	allowNextCap := false
	for _, rawTok := range tokens {
		tok := strings.Trim(rawTok, ".,:;!?()[]{}\"'`—–-")
		if tok == "" {
			if strings.HasSuffix(rawTok, ":") {
				allowNextCap = true
			}
			continue
		}
		wordIdx++
		// First word is expected to be capitalized. Also allow capitalization
		// of the first word immediately following a colon (e.g. "Step 1: Build
		// the Quill binary") or a numbered prefix (e.g. "1. Build the binary").
		canCap := wordIdx == 1 || allowNextCap
		allowNextCap = strings.HasSuffix(rawTok, ":") || (wordIdx == 1 && numberedPrefixRe.MatchString(rawTok))
		if canCap {
			continue
		}
		if isAllowedCapitalizedToken(tok) {
			continue
		}
		runes := []rune(tok)
		if len(runes) > 0 && unicode.IsUpper(runes[0]) {
			bad = append(bad, tok)
		}
	}
	return bad
}

func isAllowedCapitalizedToken(tok string) bool {
	if _, ok := allowedHeadingProperNouns[tok]; ok {
		return true
	}
	// Allow words containing digits, slashes, dots, or underscores (e.g. HTTP/2, v2, Go1.27, ENV_VAR).
	if strings.ContainsAny(tok, "0123456789/._") {
		return true
	}
	// Allow ALL-CAPS acronyms of length >= 2 (e.g. AWS, ENV, SQL).
	upperCount := 0
	letterCount := 0
	for _, r := range tok {
		if unicode.IsLetter(r) {
			letterCount++
			if unicode.IsUpper(r) {
				upperCount++
			}
		}
	}
	if letterCount >= 2 && upperCount == letterCount {
		return true
	}
	// Allow hyphenated tokens whose parts are all allowed or lowercase (e.g. HTTP-based, JSON-RPC).
	if strings.Contains(tok, "-") {
		parts := strings.Split(tok, "-")
		allOK := true
		for _, p := range parts {
			if p == "" {
				continue
			}
			r := []rune(p)
			if unicode.IsUpper(r[0]) && !isAllowedCapitalizedToken(p) {
				allOK = false
				break
			}
		}
		if allOK {
			return true
		}
	}
	return false
}

var bannedPhrases = []struct {
	phrase string
	re     *regexp.Regexp
}{
	{"simply", regexp.MustCompile(`(?i)\bsimply\b`)},
	{"just", regexp.MustCompile(`(?i)\bjust\b`)},
	{"easily", regexp.MustCompile(`(?i)\beasily\b`)},
	{"obviously", regexp.MustCompile(`(?i)\bobviously\b`)},
	{"clearly", regexp.MustCompile(`(?i)\bclearly\b`)},
	{"merely", regexp.MustCompile(`(?i)\bmerely\b`)},
	{"straightforward", regexp.MustCompile(`(?i)\bstraightforward\b`)},
	{"trivial", regexp.MustCompile(`(?i)\btrivial\b`)},
	{"of course", regexp.MustCompile(`(?i)\bof\s+course\b`)},
	{"basically", regexp.MustCompile(`(?i)\bbasically\b`)},
	{"please note that", regexp.MustCompile(`(?i)\bplease\s+note\s+that\b`)},
	{"in order to", regexp.MustCompile(`(?i)\bin\s+order\s+to\b`)},
	{"it is recommended that", regexp.MustCompile(`(?i)\bit\s+is\s+recommended\s+that\b`)},
}

// CheckBannedWords verifies zero banned dismissive or filler phrases appear
// outside fenced code blocks and inline code spans.
func CheckBannedWords(doc Document) CheckResult {
	var violations []string
	for _, line := range doc.ProseLines {
		cleaned := inlineCodeRe.ReplaceAllString(line.Text, " ")
		for _, bp := range bannedPhrases {
			if bp.re.MatchString(cleaned) {
				violations = append(violations, fmt.Sprintf("%s:%d banned phrase %q", doc.Path, line.Number, bp.phrase))
			}
		}
	}
	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

var sentenceSplitRe = regexp.MustCompile(`[.!?]+(?:\s+|$)`)

// CheckSentenceLengths verifies procedural step sentences (<= maxProcWords) and
// prose sentences (<= maxProseWords with >= 90% compliance and no severe run-ons).
func CheckSentenceLengths(doc Document, maxProcWords, maxProseWords int) CheckResult {
	var violations []string

	// 1. Check procedural (ordered list) items strictly.
	for _, item := range doc.OrderedItems {
		for _, s := range splitSentences(item.Text) {
			wc := countWords(s)
			if wc > maxProcWords {
				violations = append(violations, fmt.Sprintf("%s:%d procedural sentence has %d words (max %d): %q", doc.Path, item.Line, wc, maxProcWords, truncate(s, 80)))
			}
		}
	}

	// 2. Check prose paragraphs (excluding headings, tables, list items, and blockquotes).
	var paraLines []Line
	flushPara := func(total, over *int) {
		if len(paraLines) == 0 {
			return
		}
		startLine := paraLines[0].Number
		parts := make([]string, len(paraLines))
		for i, l := range paraLines {
			parts[i] = strings.TrimSpace(l.Text)
		}
		para := strings.Join(parts, " ")
		paraLines = nil

		for _, s := range splitSentences(para) {
			wc := countWords(s)
			if wc == 0 {
				continue
			}
			*total++
			if wc > maxProseWords {
				*over++
				if wc >= maxProseWords+15 {
					violations = append(violations, fmt.Sprintf("%s:%d run-on prose sentence has %d words (max %d): %q", doc.Path, startLine, wc, maxProseWords, truncate(s, 80)))
				}
			}
		}
	}

	totalProse := 0
	overProse := 0
	for _, line := range doc.ProseLines {
		trimmed := strings.TrimSpace(line.Text)
		if trimmed == "" ||
			strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "|") ||
			strings.HasPrefix(trimmed, ">") ||
			strings.HasPrefix(trimmed, "- ") ||
			strings.HasPrefix(trimmed, "* ") ||
			orderedItemRe.MatchString(line.Text) {
			flushPara(&totalProse, &overProse)
			continue
		}
		paraLines = append(paraLines, line)
	}
	flushPara(&totalProse, &overProse)

	if totalProse > 0 {
		compliance := float64(totalProse-overProse) / float64(totalProse)
		if compliance < 0.90 {
			violations = append(violations, fmt.Sprintf("%s: prose sentence length compliance %.1f%% (%d/%d <= %d words, need >= 90%%)", doc.Path, compliance*100, totalProse-overProse, totalProse, maxProseWords))
		}
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

func splitSentences(text string) []string {
	// Replace links with their visible text and inline code with a single token.
	cleaned := inlineLinkRe.ReplaceAllString(text, "$1")
	cleaned = inlineCodeRe.ReplaceAllString(cleaned, "CODE")
	parts := sentenceSplitRe.Split(cleaned, -1)
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func countWords(s string) int {
	return len(strings.Fields(s))
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

var genericLinkTexts = map[string]struct{}{
	"click here": {},
	"here":       {},
	"read more":  {},
	"this link":  {},
	"link":       {},
	"more":       {},
	"learn more": {},
}

// CheckLinkTextAndTargets rejects generic link text or raw URL link labels and
// verifies all relative file links resolve on disk.
func CheckLinkTextAndTargets(doc Document, rootDir string) CheckResult {
	var violations []string
	docDir := filepath.Dir(doc.Path)

	for _, lnk := range doc.Links {
		lowerText := strings.ToLower(strings.TrimSpace(lnk.Text))
		if _, bad := genericLinkTexts[lowerText]; bad {
			violations = append(violations, fmt.Sprintf("%s:%d generic link text %q", doc.Path, lnk.Line, lnk.Text))
		}
		if strings.HasPrefix(lowerText, "http://") || strings.HasPrefix(lowerText, "https://") {
			violations = append(violations, fmt.Sprintf("%s:%d raw URL used as link text %q", doc.Path, lnk.Line, lnk.Text))
		}

		if lnk.IsExternal || lnk.IsAnchor {
			continue
		}
		targetPath := lnk.Target
		if idx := strings.IndexAny(targetPath, "#?"); idx >= 0 {
			targetPath = targetPath[:idx]
		}
		if targetPath == "" {
			continue
		}
		var resolved string
		if strings.HasPrefix(targetPath, "/") {
			resolved = filepath.Join(rootDir, strings.TrimPrefix(targetPath, "/"))
		} else {
			resolved = filepath.Join(docDir, targetPath)
		}
		if _, err := os.Stat(resolved); err != nil {
			violations = append(violations, fmt.Sprintf("%s:%d broken relative link %q (resolved %s)", doc.Path, lnk.Line, lnk.Target, resolved))
		}
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

var warningLineRe = regexp.MustCompile(`(?i)\b(warning|caution|danger|destructive)\b`)

// CheckPreActionWarning verifies a warning/caution admonition appears BEFORE
// the first procedural (fenced code block or ordered list step) occurrence of
// dangerousPattern in doc, never only after.
func CheckPreActionWarning(doc Document, dangerousPattern string) CheckResult {
	re, err := regexp.Compile(dangerousPattern)
	if err != nil {
		return CheckResult{
			Passed:     false,
			Violations: []string{fmt.Sprintf("invalid dangerousPattern %q: %v", dangerousPattern, err)},
		}
	}

	dangerLine := findProceduralDangerLine(doc, re)
	if dangerLine == -1 {
		return CheckResult{
			Passed:     false,
			Violations: []string{fmt.Sprintf("%s: dangerous pattern %q not found in procedural step or fenced code block", doc.Path, dangerousPattern)},
		}
	}

	if hasPrecedingWarning(doc, dangerLine) {
		return CheckResult{Passed: true}
	}

	return CheckResult{
		Passed:     false,
		Violations: []string{fmt.Sprintf("%s:%d dangerous operation matching %q has no preceding warning/caution admonition", doc.Path, dangerLine, dangerousPattern)},
	}
}

// CheckPreActionWarningInDocs verifies across a document set that:
//   - at least one document contains dangerousPattern inside a fenced code block
//     or ordered procedural step, and
//   - every document with such a procedural/fenced occurrence has a preceding
//     warning/caution admonition before it.
//
// Incidental inline mentions in non-procedural overview/architecture prose are ignored.
func CheckPreActionWarningInDocs(docs []Document, dangerousPattern string) CheckResult {
	re, err := regexp.Compile(dangerousPattern)
	if err != nil {
		return CheckResult{
			Passed:     false,
			Violations: []string{fmt.Sprintf("invalid dangerousPattern %q: %v", dangerousPattern, err)},
		}
	}

	foundProcedural := false
	var violations []string
	for _, doc := range docs {
		dangerLine := findProceduralDangerLine(doc, re)
		if dangerLine == -1 {
			continue
		}
		foundProcedural = true
		if !hasPrecedingWarning(doc, dangerLine) {
			violations = append(violations, fmt.Sprintf("%s:%d dangerous operation matching %q has no preceding warning/caution admonition", doc.Path, dangerLine, dangerousPattern))
		}
	}

	if !foundProcedural {
		return CheckResult{
			Passed:     false,
			Violations: []string{fmt.Sprintf("dangerous pattern %q not found in any procedural step or fenced code block", dangerousPattern)},
		}
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

func findProceduralDangerLine(doc Document, re *regexp.Regexp) int {
	dangerLine := -1
	for _, cb := range doc.CodeBlocks {
		lines := strings.Split(cb.Content, "\n")
		for i, line := range lines {
			if re.MatchString(line) {
				lineNum := cb.StartLine + 1 + i
				if dangerLine == -1 || lineNum < dangerLine {
					dangerLine = lineNum
				}
				break
			}
		}
	}
	for _, item := range doc.OrderedItems {
		if re.MatchString(item.Text) {
			if dangerLine == -1 || item.Line < dangerLine {
				dangerLine = item.Line
			}
		}
	}
	return dangerLine
}

func hasPrecedingWarning(doc Document, dangerLine int) bool {
	for _, adm := range doc.Admonitions {
		switch adm.Kind {
		case "warning", "caution", "danger", "destructive":
			if adm.Line < dangerLine {
				return true
			}
		}
	}

	// Fallback: check prose lines before dangerLine for explicit warning/caution/danger/destructive markers.
	for _, line := range doc.ProseLines {
		if line.Number >= dangerLine {
			break
		}
		if warningLineRe.MatchString(line.Text) {
			return true
		}
	}
	return false
}

var (
	badPlaceholderRe = regexp.MustCompile(`(?i)\b(your-[a-z0-9-]+-here|your_[a-z0-9_]+_here|changeme|replace-me|replace_me)\b`)
	anglePlaceholder = regexp.MustCompile(`<([a-z][a-z0-9_-]*-[a-z0-9_-]+)>`)
)

// CheckPlaceholders verifies user-supplied command placeholders use
// <UPPER_SNAKE_CASE> rather than your-*-here, changeme, or lowercase kebab
// angle-bracket placeholders.
func CheckPlaceholders(doc Document) CheckResult {
	var violations []string
	rawLines := strings.Split(doc.Raw, "\n")
	for i, line := range rawLines {
		lineNum := i + 1
		if m := badPlaceholderRe.FindString(line); m != "" {
			violations = append(violations, fmt.Sprintf("%s:%d non-standard placeholder %q (use <UPPER_SNAKE_CASE>)", doc.Path, lineNum, m))
		}
		if m := anglePlaceholder.FindStringSubmatch(line); m != nil {
			// Skip standard HTML custom elements if they appear in HTML code blocks;
			// flag common placeholder words like your-*, my-*, api-key, etc.
			inner := m[1]
			if strings.HasPrefix(inner, "your-") || strings.HasPrefix(inner, "my-") || strings.Contains(inner, "token") || strings.Contains(inner, "key") || strings.Contains(inner, "secret") || strings.Contains(inner, "password") || strings.Contains(inner, "host") || strings.Contains(inner, "port") {
				violations = append(violations, fmt.Sprintf("%s:%d lowercase placeholder <%s> (use <UPPER_SNAKE_CASE>)", doc.Path, lineNum, inner))
			}
		}
	}
	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}
