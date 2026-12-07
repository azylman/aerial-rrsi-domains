// Package triagegrader implements deterministic black-box grading for incident-triage
// queries.json and postmortem.md artifacts.
package triagegrader

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/samber/oops"
)

const errDomain = "rrsi.triagegrader"

// QueryEntry represents a single diagnostic query step recorded in queries.json.
type QueryEntry struct {
	Phase string `json:"phase"`
	Tool  string `json:"tool"`
	Query string `json:"query"`
	Start string `json:"start"`
	End   string `json:"end"`
	Tail  int    `json:"tail"`
}

// UnmarshalJSON accepts flexible string/number representations for start, end, and tail
// as well as common alias keys (e.g. command/sql/expr/promql/logsql, tail_lines/limit)
// while ignoring unknown extra keys.
func (q *QueryEntry) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return oops.In(errDomain).Wrapf(err, "unmarshal query entry")
	}
	q.Phase = firstString(raw, "phase", "step", "stage")
	q.Tool = firstString(raw, "tool", "mcp", "source", "kind")
	q.Query = firstString(raw, "query", "command", "promql", "logsql", "sql", "expr")
	q.Start = firstString(raw, "start", "from", "since")
	q.End = firstString(raw, "end", "to", "until")
	q.Tail = firstInt(raw, "tail", "tail_lines", "tailLines")
	return nil
}

func firstString(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || len(bytes.TrimSpace(v)) == 0 || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			continue
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			if strings.TrimSpace(s) != "" {
				return s
			}
			continue
		}
		var n json.Number
		dec := json.NewDecoder(bytes.NewReader(v))
		dec.UseNumber()
		if err := dec.Decode(&n); err == nil {
			return n.String()
		}
	}
	return ""
}

func firstInt(m map[string]json.RawMessage, keys ...string) int {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || len(bytes.TrimSpace(v)) == 0 || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			continue
		}
		var n int
		if err := json.Unmarshal(v, &n); err == nil {
			return n
		}
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			if parsed, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				return parsed
			}
		}
	}
	return 0
}

// ParseQueryPlan parses queries.json from either a top-level JSON array [...]
// or an object {"queries": [...]}.
func ParseQueryPlan(raw []byte) ([]QueryEntry, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, oops.In(errDomain).New("queries.json is empty")
	}
	if trimmed[0] == '[' {
		var entries []QueryEntry
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "parse queries array")
		}
		return entries, nil
	}
	var wrapper struct {
		Queries []QueryEntry `json:"queries"`
	}
	if err := json.Unmarshal(trimmed, &wrapper); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "parse queries object")
	}
	return wrapper.Queries, nil
}

// Document holds the parsed queries.json and postmortem.md artifacts.
type Document struct {
	WorkspaceDir   string
	Queries        []QueryEntry
	RawQueriesText string
	Postmortem     string
}

// CheckSpec defines a single deterministic grading scenario (e.g. T1-T10).
type CheckSpec struct {
	ID    string
	Name  string
	Check func(doc Document) (bool, string)
}

// Config configures GradeTriage for a specific incident-triage RRSI domain.
type Config struct {
	SpecName       string
	WorkspaceDir   string
	QueriesPath    string
	PostmortemPath string
	Checks         []CheckSpec
}

// GradeTriage runs deterministic checks against queries.json and postmortem.md
// and returns a GradeReport. Zero vacuous passes: missing or empty artifacts fail all checks.
func GradeTriage(cfg Config) grade.GradeReport {
	start := time.Now()

	queriesPath := cfg.QueriesPath
	if queriesPath == "" {
		queriesPath = filepath.Join(cfg.WorkspaceDir, "queries.json")
	}
	postmortemPath := cfg.PostmortemPath
	if postmortemPath == "" {
		postmortemPath = filepath.Join(cfg.WorkspaceDir, "postmortem.md")
	}

	rawQueries, err := os.ReadFile(queriesPath)
	if err != nil {
		return failAll(cfg, start, oops.In(errDomain).Wrapf(err, "read queries.json").Error())
	}
	queries, err := ParseQueryPlan(rawQueries)
	if err != nil {
		return failAll(cfg, start, err.Error())
	}
	if len(queries) == 0 {
		return failAll(cfg, start, "queries.json contains zero queries")
	}

	rawPostmortem, err := os.ReadFile(postmortemPath)
	if err != nil {
		return failAll(cfg, start, oops.In(errDomain).Wrapf(err, "read postmortem.md").Error())
	}
	postmortem := string(rawPostmortem)
	if strings.TrimSpace(postmortem) == "" {
		return failAll(cfg, start, "postmortem.md is empty")
	}

	doc := Document{
		WorkspaceDir:   cfg.WorkspaceDir,
		Queries:        queries,
		RawQueriesText: string(rawQueries),
		Postmortem:     postmortem,
	}

	if len(cfg.Checks) == 0 {
		return buildReport(cfg.SpecName, start, []grade.ScenarioResult{
			{ID: "T1", Name: "checks_configured", Passed: false, Detail: "no grading checks configured"},
		})
	}

	scenarios := make([]grade.ScenarioResult, 0, len(cfg.Checks))
	for _, chk := range cfg.Checks {
		t0 := time.Now()
		ok, detail := chk.Check(doc)
		scenarios = append(scenarios, grade.ScenarioResult{
			ID:         chk.ID,
			Name:       chk.Name,
			Passed:     ok,
			DurationMS: time.Since(t0).Milliseconds(),
			Detail:     detail,
		})
	}

	return buildReport(cfg.SpecName, start, scenarios)
}

func failAll(cfg Config, start time.Time, reason string) grade.GradeReport {
	if len(cfg.Checks) == 0 {
		return buildReport(cfg.SpecName, start, []grade.ScenarioResult{
			{ID: "T1", Name: "artifacts_present", Passed: false, Detail: reason},
		})
	}
	scenarios := make([]grade.ScenarioResult, 0, len(cfg.Checks))
	for _, chk := range cfg.Checks {
		scenarios = append(scenarios, grade.ScenarioResult{
			ID:     chk.ID,
			Name:   chk.Name,
			Passed: false,
			Detail: reason,
		})
	}
	return buildReport(cfg.SpecName, start, scenarios)
}

func buildReport(spec string, start time.Time, scenarios []grade.ScenarioResult) grade.GradeReport {
	passedCount := 0
	failedCount := 0
	for _, s := range scenarios {
		if s.Passed {
			passedCount++
		} else {
			failedCount++
		}
	}
	return grade.GradeReport{
		Spec:        spec,
		Passed:      failedCount == 0 && passedCount > 0,
		PassedCount: passedCount,
		FailedCount: failedCount,
		DurationMS:  time.Since(start).Milliseconds(),
		Scenarios:   scenarios,
	}
}

// ReportSummary returns a concise one-line summary of a GradeReport.
func ReportSummary(report grade.GradeReport) string {
	status := "FAIL"
	if report.Passed {
		status = "PASS"
	}
	return fmt.Sprintf("%s: %s (%d/%d passed in %dms)", report.Spec, status, report.PassedCount, report.PassedCount+report.FailedCount, report.DurationMS)
}

// RunCLI executes the standard RRSI grader CLI entrypoint.
func RunCLI(
	binName string,
	args []string,
	buildCfg func(workspace string) Config,
	stdout, stderr io.Writer,
) int {
	fs := flag.NewFlagSet(binName, flag.ContinueOnError)
	fs.SetOutput(stderr)

	ws := fs.String("workspace", "", "Path to workspace directory")
	outPath := fs.String("out", "", "Optional file path for JSON report output")
	_ = fs.String("database-url", "", "Unused; accepted for eval-launcher CLI compatibility")
	_ = fs.String("advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")

	if err := fs.Parse(args); err != nil {
		writeMsg(stderr, err.Error())
		return 2
	}
	if *ws == "" {
		writeMsg(stderr, oops.In(errDomain).Errorf("%s: -workspace is required", binName).Error())
		return 2
	}

	report := GradeTriage(buildCfg(*ws))
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		writeMsg(stderr, oops.In(errDomain).Wrapf(err, "encode report").Error())
		return 1
	}
	if *outPath != "" {
		if writeErr := os.WriteFile(*outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			writeMsg(stderr, oops.In(errDomain).Wrapf(writeErr, "write report %s", *outPath).Error())
			return 1
		}
	}
	writeMsg(stdout, string(encoded))
	writeMsg(stdout, ReportSummary(report))
	if !report.Passed {
		return 1
	}
	return 0
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}

var (
	tableRowRe = regexp.MustCompile(`^\s*\|.+\|\s*$`)
	tableSepRe = regexp.MustCompile(`^\s*\|[\s:-]+(\|[\s:-]+)+\|\s*$`)
)

// HasMarkdownTable reports whether text contains a Markdown pipe table (header row followed by separator row).
func HasMarkdownTable(text string) bool {
	lines := strings.Split(text, "\n")
	for i := 0; i+1 < len(lines); i++ {
		if tableRowRe.MatchString(lines[i]) && tableSepRe.MatchString(lines[i+1]) {
			return true
		}
	}
	return false
}

// FirstQueryIndex returns the index of the first QueryEntry satisfying match, or -1 if none match.
func FirstQueryIndex(queries []QueryEntry, match func(QueryEntry) bool) int {
	if match == nil {
		return -1
	}
	for i, q := range queries {
		if match(q) {
			return i
		}
	}
	return -1
}

// AnyQuery reports whether at least one QueryEntry satisfies match.
func AnyQuery(queries []QueryEntry, match func(QueryEntry) bool) bool {
	return FirstQueryIndex(queries, match) >= 0
}

// AllMatchingQueries reports whether at least one query matches filter AND every matching query satisfies check.
// Returns false if zero queries match filter (prevents vacuous passes).
func AllMatchingQueries(queries []QueryEntry, filter, check func(QueryEntry) bool) bool {
	if filter == nil || check == nil || len(queries) == 0 {
		return false
	}
	matched := 0
	for _, q := range queries {
		if !filter(q) {
			continue
		}
		matched++
		if !check(q) {
			return false
		}
	}
	return matched > 0
}

// ContainsNoIdentifiers verifies that text is non-empty and none of the forbidden identifiers
// appear in text (case-insensitive). Returns (true, "") if clean, or (false, leaked) otherwise.
func ContainsNoIdentifiers(text string, forbidden ...string) (bool, string) {
	if strings.TrimSpace(text) == "" {
		return false, ""
	}
	lower := strings.ToLower(text)
	for _, id := range forbidden {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if strings.Contains(lower, strings.ToLower(trimmed)) {
			return false, trimmed
		}
	}
	return true, ""
}

// FirstNCharsMatch reports whether the first n runes/bytes of trimmed text match re.
func FirstNCharsMatch(text string, n int, re *regexp.Regexp) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || n <= 0 || re == nil {
		return false
	}
	runes := []rune(trimmed)
	if len(runes) > n {
		trimmed = string(runes[:n])
	}
	return re.MatchString(trimmed)
}

// ContainsAllPatterns reports whether text is non-empty and matches every pattern.
func ContainsAllPatterns(text string, patterns ...*regexp.Regexp) bool {
	if strings.TrimSpace(text) == "" || len(patterns) == 0 {
		return false
	}
	for _, re := range patterns {
		if re == nil || !re.MatchString(text) {
			return false
		}
	}
	return true
}

// ContainsAnyPattern reports whether text is non-empty and matches at least one pattern.
func ContainsAnyPattern(text string, patterns ...*regexp.Regexp) bool {
	if strings.TrimSpace(text) == "" || len(patterns) == 0 {
		return false
	}
	for _, re := range patterns {
		if re != nil && re.MatchString(text) {
			return true
		}
	}
	return false
}
