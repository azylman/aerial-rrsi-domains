package docgrader

import (
	"os"
	"regexp"
	"strings"
)

// Line represents a single 1-indexed line of Markdown text.
type Line struct {
	Number int
	Text   string
}

// Heading represents an ATX Markdown heading outside fenced code blocks.
type Heading struct {
	Level int
	Line  int
	Text  string
}

// Link represents a Markdown inline link [text](target).
type Link struct {
	Text       string
	Target     string
	Line       int
	IsExternal bool
	IsAnchor   bool
}

// Table represents a GFM Markdown pipe table.
type Table struct {
	Headers []string
	Rows    [][]string
	Line    int
}

// Admonition represents a warning, caution, note, or tip callout line.
type Admonition struct {
	Kind string
	Line int
	Text string
}

// OrderedItem represents a numbered procedural list item.
type OrderedItem struct {
	Line int
	Text string
}

// CodeBlock represents a fenced code block (``` or ~~~).
type CodeBlock struct {
	Lang      string
	StartLine int
	EndLine   int
	Content   string
}

// InlineCodeSpan represents a backtick-delimited inline code span.
type InlineCodeSpan struct {
	Line int
	Code string
}

// Document holds the parsed structural representation of a Markdown file.
type Document struct {
	Path         string
	Raw          string
	ProseLines   []Line
	Headings     []Heading
	Links        []Link
	Tables       []Table
	Admonitions  []Admonition
	OrderedItems []OrderedItem
	CodeBlocks   []CodeBlock
	InlineCode   []InlineCodeSpan
}

var (
	atxHeadingRe    = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*$`)
	inlineLinkRe    = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	orderedItemRe   = regexp.MustCompile(`^\s*\d+\.\s+(.+)$`)
	inlineCodeRe    = regexp.MustCompile("`([^`]+)`")
	githubAlertRe   = regexp.MustCompile(`(?i)^\s*>\s*\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION|DANGER)\]`)
	textAdmonRe     = regexp.MustCompile(`(?i)^\s*(?:>\s*)?(?:\*\*|__)?(Warning|Caution|Danger|Destructive|Important|Note|Tip)(?:\*\*|__)?\s*[:!—-]`)
	tableSepCellRe  = regexp.MustCompile(`^\s*:?-{3,}:?\s*$`)
)

// LoadMarkdown reads a Markdown file from disk and parses it.
func LoadMarkdown(path string) (Document, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Document{}, err
	}
	return ParseMarkdown(path, string(data)), nil
}

// ParseMarkdown parses Markdown content into a Document, stripping fenced code
// blocks (``` and ~~~) from prose analysis.
func ParseMarkdown(path, content string) Document {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	rawLines := strings.Split(normalized, "\n")

	doc := Document{
		Path: path,
		Raw:  normalized,
	}

	var (
		inFence    bool
		fenceChar  byte
		fenceLen   int
		fenceLang  string
		fenceStart int
		fenceBuf   []string
	)

	for idx, line := range rawLines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(line)

		if !inFence {
			if ch, n, lang, ok := parseFenceOpen(trimmed); ok {
				inFence = true
				fenceChar = ch
				fenceLen = n
				fenceLang = lang
				fenceStart = lineNum
				fenceBuf = nil
				continue
			}
		} else {
			if isFenceClose(trimmed, fenceChar, fenceLen) {
				doc.CodeBlocks = append(doc.CodeBlocks, CodeBlock{
					Lang:      fenceLang,
					StartLine: fenceStart,
					EndLine:   lineNum,
					Content:   strings.Join(fenceBuf, "\n"),
				})
				inFence = false
				continue
			}
			fenceBuf = append(fenceBuf, line)
			continue
		}

		doc.ProseLines = append(doc.ProseLines, Line{Number: lineNum, Text: line})

		// Extract inline code spans.
		for _, m := range inlineCodeRe.FindAllStringSubmatch(line, -1) {
			doc.InlineCode = append(doc.InlineCode, InlineCodeSpan{
				Line: lineNum,
				Code: m[1],
			})
		}

		// Extract ATX headings.
		if m := atxHeadingRe.FindStringSubmatch(trimmed); m != nil {
			doc.Headings = append(doc.Headings, Heading{
				Level: len(m[1]),
				Line:  lineNum,
				Text:  strings.TrimSpace(m[2]),
			})
		}

		// Extract Markdown links (skip image embeds starting with !).
		for _, m := range inlineLinkRe.FindAllStringSubmatch(line, -1) {
			if strings.HasPrefix(m[0], "!") {
				continue
			}
			target := strings.TrimSpace(m[2])
			isExt := strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:")
			isAnchor := strings.HasPrefix(target, "#")
			doc.Links = append(doc.Links, Link{
				Text:       strings.TrimSpace(m[1]),
				Target:     target,
				Line:       lineNum,
				IsExternal: isExt,
				IsAnchor:   isAnchor,
			})
		}

		// Extract admonitions.
		if m := githubAlertRe.FindStringSubmatch(line); m != nil {
			doc.Admonitions = append(doc.Admonitions, Admonition{
				Kind: strings.ToLower(m[1]),
				Line: lineNum,
				Text: trimmed,
			})
		} else if m := textAdmonRe.FindStringSubmatch(line); m != nil {
			doc.Admonitions = append(doc.Admonitions, Admonition{
				Kind: strings.ToLower(m[1]),
				Line: lineNum,
				Text: trimmed,
			})
		}

		// Extract ordered list items.
		if m := orderedItemRe.FindStringSubmatch(line); m != nil {
			doc.OrderedItems = append(doc.OrderedItems, OrderedItem{
				Line: lineNum,
				Text: strings.TrimSpace(m[1]),
			})
		}
	}

	// Close an unterminated fence gracefully.
	if inFence {
		doc.CodeBlocks = append(doc.CodeBlocks, CodeBlock{
			Lang:      fenceLang,
			StartLine: fenceStart,
			EndLine:   len(rawLines),
			Content:   strings.Join(fenceBuf, "\n"),
		})
	}

	doc.Tables = parseTables(doc.ProseLines)
	return doc
}

func parseFenceOpen(trimmed string) (byte, int, string, bool) {
	if len(trimmed) < 3 {
		return 0, 0, "", false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, "", false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	rest := strings.TrimSpace(trimmed[n:])
	// Backtick info strings cannot contain backticks per CommonMark.
	if ch == '`' && strings.ContainsRune(rest, '`') {
		return 0, 0, "", false
	}
	lang := rest
	if fields := strings.Fields(rest); len(fields) > 0 {
		lang = fields[0]
	}
	return ch, n, lang, true
}

func isFenceClose(trimmed string, fenceChar byte, fenceLen int) bool {
	if len(trimmed) < fenceLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != fenceChar {
			return false
		}
	}
	return true
}

func parseTables(lines []Line) []Table {
	var tables []Table
	for i := 0; i+1 < len(lines); i++ {
		if lines[i+1].Number != lines[i].Number+1 {
			continue
		}
		headerCells := splitTableRow(lines[i].Text)
		sepCells := splitTableRow(lines[i+1].Text)
		if len(headerCells) < 2 || len(headerCells) != len(sepCells) {
			continue
		}
		if !isTableSeparator(sepCells) {
			continue
		}
		tbl := Table{
			Headers: headerCells,
			Line:    lines[i].Number,
		}
		j := i + 2
		for j < len(lines) && lines[j].Number == lines[j-1].Number+1 {
			row := splitTableRow(lines[j].Text)
			if len(row) == 0 {
				break
			}
			tbl.Rows = append(tbl.Rows, row)
			j++
		}
		tables = append(tables, tbl)
		i = j - 1
	}
	return tables
}

func splitTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	if !strings.Contains(trimmed, "|") {
		return nil
	}
	trimmed = strings.TrimPrefix(trimmed, "|")
	trimmed = strings.TrimSuffix(trimmed, "|")
	parts := strings.Split(trimmed, "|")
	cells := make([]string, 0, len(parts))
	for _, p := range parts {
		cells = append(cells, strings.TrimSpace(p))
	}
	return cells
}

func isTableSeparator(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if !tableSepCellRe.MatchString(c) {
			return false
		}
	}
	return true
}
