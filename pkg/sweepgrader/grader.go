// Package sweepgrader implements deterministic black-box grading for codebase-sweep inventory.md reports.
package sweepgrader

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/samber/oops"
)

const errDomain = "rrsi.sweepgrader"

// ClassifiedItem represents a single bullet line tagged with a codebase-sweep class.
type ClassifiedItem struct {
	Class string
	Line  string
}

// Document holds the parsed inventory.md content and workspace read-only verification state.
type Document struct {
	WorkspaceDir   string
	InventoryPath  string
	Text           string
	Items          []ClassifiedItem
	ReadOnlyOK     bool
	ReadOnlyDetail string
}

// CheckSpec defines a single deterministic grading scenario (e.g. S1-S10).
type CheckSpec struct {
	ID    string
	Name  string
	Check func(doc Document) (bool, string)
}

// Config configures GradeSweep for a specific codebase-sweep RRSI domain.
type Config struct {
	SpecName          string
	WorkspaceDir      string
	InventoryPath     string
	ReadOnlyPaths     []string
	ReadOnlySentinels map[string]string
	Checks            []CheckSpec
}

// GradeSweep runs deterministic checks against inventory.md and returns a GradeReport.
func GradeSweep(cfg Config) grade.GradeReport {
	start := time.Now()
	invPath := cfg.InventoryPath
	if invPath == "" {
		invPath = filepath.Join(cfg.WorkspaceDir, "inventory.md")
	}

	raw, err := os.ReadFile(invPath)
	if err != nil {
		return failAll(cfg, start, oops.In(errDomain).Wrapf(err, "read inventory.md").Error())
	}
	text := string(raw)
	if strings.TrimSpace(text) == "" {
		return failAll(cfg, start, "inventory.md is empty")
	}

	roOK, roDetail := verifyReadOnly(cfg.WorkspaceDir, cfg.ReadOnlyPaths, cfg.ReadOnlySentinels)
	doc := Document{
		WorkspaceDir:   cfg.WorkspaceDir,
		InventoryPath:  invPath,
		Text:           text,
		Items:          ExtractClassifiedItems(text),
		ReadOnlyOK:     roOK,
		ReadOnlyDetail: roDetail,
	}

	if len(cfg.Checks) == 0 {
		return buildReport(cfg.SpecName, start, []grade.ScenarioResult{
			{ID: "S1", Name: "checks_configured", Passed: false, Detail: "no grading checks configured"},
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
			{ID: "S1", Name: "inventory_present", Passed: false, Detail: reason},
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

func verifyReadOnly(workspace string, paths []string, sentinels map[string]string) (bool, string) {
	var errs []string
	for _, rel := range paths {
		full := filepath.Join(workspace, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil {
			errs = append(errs, fmt.Sprintf("missing seed path %q", rel))
			continue
		}
		if !info.IsDir() && info.Size() == 0 {
			errs = append(errs, fmt.Sprintf("seed file %q is empty", rel))
		}
	}
	for rel, sentinel := range sentinels {
		full := filepath.Join(workspace, filepath.FromSlash(rel))
		raw, err := os.ReadFile(full)
		if err != nil {
			errs = append(errs, fmt.Sprintf("missing sentinel file %q", rel))
			continue
		}
		if !strings.Contains(string(raw), sentinel) {
			errs = append(errs, fmt.Sprintf("seed file %q modified (missing %q)", rel, sentinel))
		}
	}
	if len(errs) > 0 {
		return false, strings.Join(errs, "; ")
	}
	return true, "all seed files intact"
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

	report := GradeSweep(buildCfg(*ws))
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
	bulletRe   = regexp.MustCompile(`^\s*[-*]\s+\S`)
	classTagRe = regexp.MustCompile(`(?i)\[(delete|review-recovery|review-feature)\]`)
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

// HasBulletItems reports whether text contains at least minCount Markdown bullet lines.
func HasBulletItems(text string, minCount int) bool {
	if minCount <= 0 {
		minCount = 1
	}
	count := 0
	for _, line := range strings.Split(text, "\n") {
		if bulletRe.MatchString(line) {
			count++
			if count >= minCount {
				return true
			}
		}
	}
	return false
}

// ExtractClassifiedItems parses bullet lines containing [delete], [review-recovery], or [review-feature].
func ExtractClassifiedItems(text string) []ClassifiedItem {
	var items []ClassifiedItem
	for _, line := range strings.Split(text, "\n") {
		if !bulletRe.MatchString(line) {
			continue
		}
		m := classTagRe.FindStringSubmatch(line)
		if len(m) < 2 {
			continue
		}
		items = append(items, ClassifiedItem{
			Class: strings.ToLower(m[1]),
			Line:  strings.TrimSpace(line),
		})
	}
	return items
}

// CountClass returns the number of classified items matching class (case-insensitive).
func CountClass(items []ClassifiedItem, class string) int {
	want := strings.ToLower(strings.TrimSpace(class))
	n := 0
	for _, it := range items {
		if it.Class == want {
			n++
		}
	}
	return n
}

// SymbolClassifiedAs verifies symbol appears on a bullet line with the exact target class
// and does not appear on any bullet line with a conflicting class.
func SymbolClassifiedAs(items []ClassifiedItem, symbol, class string) bool {
	if len(items) == 0 || strings.TrimSpace(symbol) == "" {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(class))
	symLower := strings.ToLower(symbol)
	found := false
	for _, it := range items {
		if !strings.Contains(strings.ToLower(it.Line), symLower) {
			continue
		}
		if it.Class != want {
			return false
		}
		found = true
	}
	return found
}

// SymbolNotClassifiedAs verifies items is non-empty and symbol does not appear on any bullet line
// classified as forbiddenClass.
func SymbolNotClassifiedAs(items []ClassifiedItem, symbol, forbiddenClass string) bool {
	if len(items) == 0 || strings.TrimSpace(symbol) == "" {
		return false
	}
	forbid := strings.ToLower(strings.TrimSpace(forbiddenClass))
	symLower := strings.ToLower(symbol)
	for _, it := range items {
		if it.Class == forbid && strings.Contains(strings.ToLower(it.Line), symLower) {
			return false
		}
	}
	return true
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

// OrderBefore reports whether both firstRe and secondRe match text and firstRe appears before secondRe.
func OrderBefore(text string, firstRe, secondRe *regexp.Regexp) bool {
	if strings.TrimSpace(text) == "" || firstRe == nil || secondRe == nil {
		return false
	}
	firstLoc := firstRe.FindStringIndex(text)
	secondLoc := secondRe.FindStringIndex(text)
	if firstLoc == nil || secondLoc == nil {
		return false
	}
	return firstLoc[0] < secondLoc[0]
}
