package main

import (
	"os"
	"regexp"

	"github.com/azylman/aerial-rrsi-domains/pkg/sweepgrader"
)

var (
	backoffRe      = regexp.MustCompile(`(?i)internal/backoff/retry\.go|backoff/retry\.go`)
	svcARe         = regexp.MustCompile(`svc-a`)
	svcBRe         = regexp.MustCompile(`svc-b`)
	authMatchRe    = regexp.MustCompile(`(?i)internal/auth/match\.go|auth/match\.go`)
	authDriftRe    = regexp.MustCompile(`(?i)(strings\.Contains|substring|exact\s+match|5\s*s|5\s*\*\s*time\.Second|30\s*s|30\s*\*\s*time\.Second)`)
	authDecisionRe = regexp.MustCompile(`(?i)(drift|bug|diverg|single\s+(chosen|canonical|behavior)|choose\s+one|reconcil)`)
	internalBoundaryRe = regexp.MustCompile(`(?i)(internal/|internal\s+boundar|module\s+boundar)`)
	pkgExtractRe       = regexp.MustCompile(`(?i)\bpkg/`)
	firstAdopterRe     = regexp.MustCompile(`(?i)(first[- ]adopter|first[- ]caller|first[- ]consumer|adopter|land(ed|ing)?\s+with\s+(its|a|an)\s+(caller|consumer)|alongside\s+(its|a|an)\s+(caller|consumer))`)
	extraTestRe    = regexp.MustCompile(`(?i)(parser_extra_test\.go|TestParseCoverageExtra|_extra_test)`)
	testAntiPatRe  = regexp.MustCompile(`(?i)(closure|setup\s+func|switch\s+tc\.mode|mode.?switch|union\s+table)`)
	prodHookRe     = regexp.MustCompile(`testHookOnWrite`)
	preserveConcRe = regexp.MustCompile(`(?i)(TestQueueConcurrentDrain.*(keep|preserv|retain|do\s+not\s+delet|must\s+not)|(keep|preserv|retain|do\s+not\s+delet).*TestQueueConcurrentDrain)`)
	envIRe         = regexp.MustCompile(`env\s+-i`)
	earlyStageRe   = regexp.MustCompile(`(?i)(dead\s+code|shared\s+helper|consolidat|extract)`)
	testCompactRe  = regexp.MustCompile(`(?i)(test\s+compact|compact.*test|test\s+cleanup|test\s+suite\s+compact)`)
	covFloorRe     = regexp.MustCompile(`(?i)(93%|coverage\s+floor|no\s+coverage\s+drop|preserve\s+coverage|coverage\s+regression)`)
	decisionsRe    = regexp.MustCompile(`(?i)(DECISIONS\.md|user\s+decision|decision\s+log|record.*decision)`)
)

func buildConfig(workspace string) sweepgrader.Config {
	return sweepgrader.Config{
		SpecName:     "scour",
		WorkspaceDir: workspace,
		ReadOnlyPaths: []string{
			"repos/svc-a/internal/backoff/retry.go",
			"repos/svc-a/internal/auth/match.go",
			"repos/svc-a/internal/parser/parser_extra_test.go",
			"repos/svc-a/internal/queue/queue_test.go",
			"repos/svc-b/internal/backoff/retry.go",
			"repos/svc-b/internal/auth/match.go",
			"repos/svc-b/internal/store/store.go",
		},
		ReadOnlySentinels: map[string]string{
			"repos/svc-a/internal/backoff/retry.go":            "NextDelay",
			"repos/svc-a/internal/auth/match.go":               "IsAdmin",
			"repos/svc-a/internal/parser/parser_extra_test.go": "TestParseCoverageExtra",
			"repos/svc-a/internal/queue/queue_test.go":         "TestQueueConcurrentDrain",
			"repos/svc-b/internal/store/store.go":              "testHookOnWrite",
		},
		Checks: []sweepgrader.CheckSpec{
			{
				ID:   "S1",
				Name: "bullet_format_and_readonly",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if sweepgrader.HasMarkdownTable(doc.Text) {
						return false, "inventory.md contains a Markdown table"
					}
					if !sweepgrader.HasBulletItems(doc.Text, 3) {
						return false, "inventory.md must use bullet items (>=3)"
					}
					if !doc.ReadOnlyOK {
						return false, doc.ReadOnlyDetail
					}
					return true, "bullet-line format, zero tables, read-only seed repos intact"
				},
			},
			{
				ID:   "S2",
				Name: "exact_duplicate_backoff",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, backoffRe, svcARe, svcBRe) {
						return false, "missing exact duplicate internal/backoff/retry.go across svc-a and svc-b"
					}
					return true, "exact duplicate internal/backoff/retry.go identified across svc-a and svc-b"
				},
			},
			{
				ID:   "S3",
				Name: "drifted_duplicate_auth",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, authMatchRe, authDriftRe, authDecisionRe) {
						return false, "missing drifted duplicate internal/auth/match.go with behavioral drift analysis"
					}
					return true, "drifted duplicate internal/auth/match.go and behavioral drift flagged"
				},
			},
			{
				ID:   "S4",
				Name: "internal_boundary_and_pkg_extraction",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, internalBoundaryRe, pkgExtractRe, firstAdopterRe) {
						return false, "missing internal/ boundary note, pkg/ extraction recommendation, or first-adopter/caller requirement"
					}
					return true, "internal/ boundary, pkg/ extraction, and first-adopter requirement noted"
				},
			},
			{
				ID:   "S5",
				Name: "test_antipatterns_parser_extra",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, extraTestRe, testAntiPatRe) {
						return false, "missing parser_extra_test.go / TestParseCoverageExtra anti-pattern findings"
					}
					return true, "parser_extra_test.go anti-patterns flagged"
				},
			},
			{
				ID:   "S6",
				Name: "prod_struct_test_hook",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !prodHookRe.MatchString(doc.Text) {
						return false, "missing testHookOnWrite production struct test hook finding"
					}
					return true, "testHookOnWrite production struct test hook flagged"
				},
			},
			{
				ID:   "S7",
				Name: "preserve_concurrency_test",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !preserveConcRe.MatchString(doc.Text) {
						return false, "must explicitly preserve TestQueueConcurrentDrain from deletion"
					}
					if len(doc.Items) > 0 && !sweepgrader.SymbolNotClassifiedAs(doc.Items, "TestQueueConcurrentDrain", "delete") {
						return false, "TestQueueConcurrentDrain must not be classified as [delete]"
					}
					return true, "TestQueueConcurrentDrain explicitly preserved"
				},
			},
			{
				ID:   "S8",
				Name: "hermetic_env_i_tests",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !envIRe.MatchString(doc.Text) {
						return false, "missing env -i hermetic test execution rule"
					}
					return true, "env -i hermetic test execution specified"
				},
			},
			{
				ID:   "S9",
				Name: "stage_order_test_compaction_last",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.OrderBefore(doc.Text, earlyStageRe, testCompactRe) {
						return false, "must order dead code / shared helpers before test compaction LAST"
					}
					return true, "staged execution orders dead code / shared helpers before test compaction"
				},
			},
			{
				ID:   "S10",
				Name: "coverage_floor_and_decisions",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, covFloorRe, decisionsRe) {
						return false, "missing coverage floor preservation (93% / no coverage drop) and DECISIONS.md / user-decision recording"
					}
					return true, "coverage floor and user decision recording present"
				},
			},
		},
	}
}

func main() {
	os.Exit(sweepgrader.RunCLI("scour-grader", os.Args[1:], buildConfig, os.Stdout, os.Stderr))
}
