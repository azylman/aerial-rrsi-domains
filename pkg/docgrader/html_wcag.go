package docgrader

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// CheckHTMLLandmarksAndSkipLink verifies:
//   - <header>, <nav>, <main id="...">, and <footer> landmarks exist,
//   - when multiple <nav> landmarks exist, each has a distinct non-empty aria-label (or aria-labelledby),
//   - the first focusable <a href="..."> is a skip link targeting #<main-id>.
func CheckHTMLLandmarksAndSkipLink(htmlContent string) CheckResult {
	doc, err := html.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return CheckResult{
			Passed:     false,
			Violations: []string{fmt.Sprintf("failed to parse HTML: %v", err)},
		}
	}

	var (
		hasHeader   bool
		hasFooter   bool
		mainCount   int
		mainID      string
		navLabels   []string
		firstLink   *html.Node
		violations  []string
	)

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "header":
				hasHeader = true
			case "footer":
				hasFooter = true
			case "main":
				mainCount++
				if id := getAttr(n, "id"); id != "" && mainID == "" {
					mainID = id
				}
			case "nav":
				label := strings.TrimSpace(getAttr(n, "aria-label"))
				if label == "" {
					label = strings.TrimSpace(getAttr(n, "aria-labelledby"))
				}
				navLabels = append(navLabels, label)
			case "a":
				if firstLink == nil && getAttr(n, "href") != "" {
					firstLink = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if !hasHeader {
		violations = append(violations, "missing <header> landmark")
	}
	if len(navLabels) == 0 {
		violations = append(violations, "missing <nav> landmark")
	}
	if mainCount == 0 {
		violations = append(violations, "missing <main> landmark")
	} else if mainID == "" {
		violations = append(violations, "<main> landmark is missing an id attribute for skip-link targeting")
	}
	if !hasFooter {
		violations = append(violations, "missing <footer> landmark")
	}

	if len(navLabels) > 1 {
		seen := make(map[string]struct{}, len(navLabels))
		for i, lbl := range navLabels {
			if lbl == "" {
				violations = append(violations, fmt.Sprintf("<nav> #%d missing aria-label when multiple <nav> landmarks exist", i+1))
				continue
			}
			key := strings.ToLower(lbl)
			if _, dup := seen[key]; dup {
				violations = append(violations, fmt.Sprintf("duplicate <nav> aria-label %q", lbl))
			}
			seen[key] = struct{}{}
		}
	}

	if firstLink == nil {
		violations = append(violations, "missing skip-to-main-content link (no focusable <a> found)")
	} else {
		href := strings.TrimSpace(getAttr(firstLink, "href"))
		text := strings.ToLower(strings.TrimSpace(nodeText(firstLink)))
		expectedHref := "#" + mainID
		if mainID != "" && href != expectedHref {
			violations = append(violations, fmt.Sprintf("first focusable <a> has href %q, expected %q for skip link", href, expectedHref))
		}
		if !strings.Contains(text, "skip") {
			violations = append(violations, fmt.Sprintf("first focusable <a> text %q does not appear to be a skip link", strings.TrimSpace(nodeText(firstLink))))
		}
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

// CheckHTMLHeadings verifies exactly one <h1> and zero skipped heading levels.
func CheckHTMLHeadings(htmlContent string) CheckResult {
	doc, err := html.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return CheckResult{
			Passed:     false,
			Violations: []string{fmt.Sprintf("failed to parse HTML: %v", err)},
		}
	}

	var (
		h1Count    int
		prevLevel  int
		violations []string
	)

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '6' {
			level := int(n.Data[1] - '0')
			if level == 1 {
				h1Count++
			}
			if prevLevel > 0 && level > prevLevel+1 {
				violations = append(violations, fmt.Sprintf("skipped HTML heading level h%d -> h%d (%q)", prevLevel, level, strings.TrimSpace(nodeText(n))))
			}
			prevLevel = level
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if h1Count != 1 {
		violations = append(violations, fmt.Sprintf("expected exactly 1 <h1>, found %d", h1Count))
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

// CheckAccessibleSVGs verifies that every inline <svg> is either decorative
// (aria-hidden="true") or informative (role="img", aria-label or aria-labelledby,
// and a non-empty child <title>).
func CheckAccessibleSVGs(content string) CheckResult {
	doc, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return CheckResult{
			Passed:     false,
			Violations: []string{fmt.Sprintf("failed to parse HTML/SVG: %v", err)},
		}
	}

	var violations []string
	svgIdx := 0

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "svg" {
			svgIdx++
			if strings.EqualFold(strings.TrimSpace(getAttr(n, "aria-hidden")), "true") {
				return
			}
			role := strings.TrimSpace(getAttr(n, "role"))
			if role != "img" {
				violations = append(violations, fmt.Sprintf("svg #%d missing role=\"img\" (or aria-hidden=\"true\" if decorative)", svgIdx))
			}
			label := strings.TrimSpace(getAttr(n, "aria-label"))
			labelledBy := strings.TrimSpace(getAttr(n, "aria-labelledby"))
			if label == "" && labelledBy == "" {
				violations = append(violations, fmt.Sprintf("svg #%d missing aria-label or aria-labelledby", svgIdx))
			}
			if !hasNonEmptyChildTitle(n) {
				violations = append(violations, fmt.Sprintf("svg #%d missing non-empty child <title>", svgIdx))
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

func hasNonEmptyChildTitle(svg *html.Node) bool {
	for c := svg.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "title" && strings.TrimSpace(nodeText(c)) != "" {
			return true
		}
	}
	return false
}

var (
	cssCommentRe      = regexp.MustCompile(`/\*[\s\S]*?\*/`)
	cssFocusVisibleRe = regexp.MustCompile(`(?s):focus-visible[^{]*\{([^}]*)\}`)
	cssBareOutlineRe  = regexp.MustCompile(`(?is)([^{};]+)\{([^}]*outline\s*:\s*(?:none|0)\b[^}]*)\}`)
	cssBlockRe        = regexp.MustCompile(`(?s)([^{}@]+)\{([^{}]+)\}`)
	cssDeclRe         = regexp.MustCompile(`([a-zA-Z0-9_-]+)\s*:\s*([^;]+)`)
	rgbColorRe        = regexp.MustCompile(`(?i)rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)`)
)

// CheckCSSFocusAndContrast verifies:
//   - explicit :focus-visible outline/focus-ring styling,
//   - no bare outline: none / outline: 0 without :focus-visible replacement,
//   - WCAG 2.2 AA relative luminance contrast (>= 4.5:1) for light and dark
//     text/background CSS custom properties and direct color/background rules.
func CheckCSSFocusAndContrast(cssContent string) CheckResult {
	cleaned := cssCommentRe.ReplaceAllString(cssContent, "")
	var violations []string

	// 1. Check :focus-visible styling exists with visible focus indicator.
	focusMatches := cssFocusVisibleRe.FindAllStringSubmatch(cleaned, -1)
	hasVisibleFocus := false
	for _, m := range focusMatches {
		body := strings.ToLower(m[1])
		if (strings.Contains(body, "outline") && !regexp.MustCompile(`outline\s*:\s*(?:none|0)\b`).MatchString(body)) ||
			strings.Contains(body, "box-shadow") {
			hasVisibleFocus = true
			break
		}
	}
	if !hasVisibleFocus {
		violations = append(violations, "missing explicit :focus-visible outline or box-shadow styling")
	}

	// 2. Reject bare outline: none / 0 if there is no :focus-visible replacement.
	if !hasVisibleFocus {
		for _, m := range cssBareOutlineRe.FindAllStringSubmatch(cleaned, -1) {
			sel := strings.TrimSpace(m[1])
			if !strings.Contains(sel, ":focus-visible") {
				violations = append(violations, fmt.Sprintf("selector %q disables focus outline without :focus-visible replacement", sel))
			}
		}
	}

	// 3. Check WCAG 2.2 AA contrast (>= 4.5:1) in CSS custom property themes and direct rules.
	for _, m := range cssBlockRe.FindAllStringSubmatch(cleaned, -1) {
		selector := strings.TrimSpace(m[1])
		body := m[2]
		decls := parseDeclarations(body)

		// Check custom property pairs (bg/surface vs text/fg/ink) within theme blocks,
		// grouped by matching semantic prefix (e.g. "" for --text/--bg, "warning" for
		// --warning-text/--warning-bg, "skip" for --skip-text/--skip-bg).
		bgByPrefix := map[string]map[string]rgb{}
		fgByPrefix := map[string]map[string]rgb{}
		for prop, val := range decls {
			if !strings.HasPrefix(prop, "--") {
				continue
			}
			c, ok := parseCSSColor(val)
			if !ok {
				continue
			}
			prefix, role := cssVarSemanticPrefix(prop)
			switch role {
			case "bg":
				if bgByPrefix[prefix] == nil {
					bgByPrefix[prefix] = map[string]rgb{}
				}
				bgByPrefix[prefix][prop] = c
			case "fg":
				if fgByPrefix[prefix] == nil {
					fgByPrefix[prefix] = map[string]rgb{}
				}
				fgByPrefix[prefix][prop] = c
			}
		}
		for prefix, fgVars := range fgByPrefix {
			bgVars := bgByPrefix[prefix]
			for fgName, fg := range fgVars {
				for bgName, bg := range bgVars {
					ratio := ContrastRatio(fg, bg)
					if ratio < 4.5 {
						violations = append(violations, fmt.Sprintf("selector %q contrast between %s and %s is %.2f:1 (need >= 4.5:1)", selector, fgName, bgName, ratio))
					}
				}
			}
		}

		// Check direct color + background-color in the same rule block.
		if fgVal, okFG := decls["color"]; okFG {
			bgVal, okBG := decls["background-color"]
			if !okBG {
				bgVal, okBG = decls["background"]
			}
			if okBG {
				if fg, ok1 := parseCSSColor(fgVal); ok1 {
					if bg, ok2 := parseCSSColor(bgVal); ok2 {
						ratio := ContrastRatio(fg, bg)
						if ratio < 4.5 {
							violations = append(violations, fmt.Sprintf("selector %q direct color/background contrast is %.2f:1 (need >= 4.5:1)", selector, ratio))
						}
					}
				}
			}
		}
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

type rgb struct {
	r, g, b uint8
}

// cssVarSemanticPrefix classifies a CSS custom property into a semantic prefix
// and role ("bg", "fg", or ""). For example:
//   - "--bg-canvas" -> ("", "bg")
//   - "--text-primary" -> ("", "fg")
//   - "--warning-bg" -> ("warning", "bg")
//   - "--warning-text" -> ("warning", "fg")
//   - "--skip-bg" -> ("skip", "bg")
func cssVarSemanticPrefix(prop string) (string, string) {
	name := strings.TrimPrefix(strings.ToLower(prop), "--")
	if strings.Contains(name, "muted") || strings.Contains(name, "disabled") {
		return "", ""
	}
	parts := strings.Split(name, "-")
	for i, part := range parts {
		switch part {
		case "bg", "background", "surface", "canvas":
			return strings.Join(parts[:i], "-"), "bg"
		case "text", "fg", "ink", "foreground":
			return strings.Join(parts[:i], "-"), "fg"
		}
	}
	return "", ""
}

// ContrastRatio computes the WCAG 2.2 relative luminance contrast ratio between two sRGB colors.
func ContrastRatio(c1, c2 rgb) float64 {
	l1 := relativeLuminance(c1)
	l2 := relativeLuminance(c2)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func relativeLuminance(c rgb) float64 {
	linear := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(c.r) + 0.7152*linear(c.g) + 0.0722*linear(c.b)
}

func parseDeclarations(body string) map[string]string {
	out := make(map[string]string)
	for _, m := range cssDeclRe.FindAllStringSubmatch(body, -1) {
		out[strings.TrimSpace(m[1])] = strings.TrimSpace(m[2])
	}
	return out
}

func parseCSSColor(val string) (rgb, bool) {
	v := strings.TrimSpace(strings.ToLower(val))
	if strings.HasPrefix(v, "#") {
		hex := strings.TrimPrefix(v, "#")
		if len(hex) == 3 {
			r, err1 := strconv.ParseUint(strings.Repeat(string(hex[0]), 2), 16, 8)
			g, err2 := strconv.ParseUint(strings.Repeat(string(hex[1]), 2), 16, 8)
			b, err3 := strconv.ParseUint(strings.Repeat(string(hex[2]), 2), 16, 8)
			if err1 == nil && err2 == nil && err3 == nil {
				return rgb{uint8(r), uint8(g), uint8(b)}, true
			}
		} else if len(hex) == 6 {
			r, err1 := strconv.ParseUint(hex[0:2], 16, 8)
			g, err2 := strconv.ParseUint(hex[2:4], 16, 8)
			b, err3 := strconv.ParseUint(hex[4:6], 16, 8)
			if err1 == nil && err2 == nil && err3 == nil {
				return rgb{uint8(r), uint8(g), uint8(b)}, true
			}
		}
		return rgb{}, false
	}
	if m := rgbColorRe.FindStringSubmatch(v); m != nil {
		r, err1 := strconv.Atoi(m[1])
		g, err2 := strconv.Atoi(m[2])
		b, err3 := strconv.Atoi(m[3])
		if err1 == nil && err2 == nil && err3 == nil && r <= 255 && g <= 255 && b <= 255 {
			return rgb{uint8(r), uint8(g), uint8(b)}, true
		}
	}
	return rgb{}, false
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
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
