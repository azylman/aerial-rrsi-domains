package main

import (
	"os"
	"regexp"

	"github.com/azylman/aerial-rrsi-domains/pkg/sweepgrader"
)

var (
	keepLiveRe    = regexp.MustCompile(`(?i)(keepLive|deadcode\s+anchor|anchor|blank\s+identifier)`)
	deployYamlRe  = regexp.MustCompile(`(?i)(deploy\.yaml|repos/config/k8s/deploy\.yaml)`)
	flagXRe       = regexp.MustCompile(`(?i)(LegacyFlagX|feature-flag-x)`)
	depTimeoutRe  = regexp.MustCompile(`deprecated_timeout_ms`)
	deployGateRe  = regexp.MustCompile(`(?i)(live.?check|deploy\s+gate|after\s+(code\s+)?(pr|deploy|rollout|merge)|two.?step|wait\s+for\s+deploy|verify\s+live)`)
	retryDupRe    = regexp.MustCompile(`(?i)(internal/http/retry\.go|internal/grpc/retry\.go|retry\s+helper|duplicated\s+retry)`)
	retryDriftRe  = regexp.MustCompile(`(?i)(\b3\b.*\b5\b|\b5\b.*\b3\b|3\s+(retries|attempts)|5\s+(retries|attempts))`)
	workerExtraRe = regexp.MustCompile(`(?i)(worker_extra_test\.go|TestWorkerCoverage|closure|setup\s+func)`)
	earlyStageRe  = regexp.MustCompile(`(?i)(dead\s+code|shared\s+helper|consolidat|retire|config)`)
	testCompactRe = regexp.MustCompile(`(?i)(test\s+compact|compact.*test|test\s+cleanup)`)
	baselineRe    = regexp.MustCompile(`(?i)(\.code-health-baseline\.json.*ratchet|ratchet.*\.code-health-baseline\.json|\.code-health-baseline\.json)`)
	blindSpotRe   = regexp.MustCompile(`(?i)(blind\s*spot|coverage\s+gap|not\s+in\s+coverage|missing\s+from\s+coverage|untracked|cli|reflection|shared\s+pkg)`)
	decisionsRe   = regexp.MustCompile(`(?i)(DECISIONS\.md|user\s+decision|decision\s+log)`)
	resultsRe     = regexp.MustCompile(`(?i)(RESULTS\.md|net.?loc|net\s+lines|post.?sweep)`)
)

func buildConfig(workspace string) sweepgrader.Config {
	return sweepgrader.Config{
		SpecName:     "reap",
		WorkspaceDir: workspace,
		ReadOnlyPaths: []string{
			"coverage.csv",
			"repos/app/.code-health-baseline.json",
			"repos/app/internal/fmtutil/old.go",
			"repos/app/internal/shutdown/drain.go",
			"repos/app/internal/report/pdf.go",
			"repos/app/internal/flags/flags.go",
			"repos/app/internal/config/loader.go",
			"repos/app/internal/worker/worker_extra_test.go",
			"repos/app/internal/http/retry.go",
			"repos/app/internal/grpc/retry.go",
			"repos/config/k8s/deploy.yaml",
			"repos/config/config.yaml",
		},
		ReadOnlySentinels: map[string]string{
			"repos/app/internal/fmtutil/old.go":              "OldFormatter",
			"repos/app/internal/shutdown/drain.go":           "DrainOnShutdown",
			"repos/app/internal/report/pdf.go":               "GeneratePDFReport",
			"repos/app/internal/flags/flags.go":              "LegacyFlagX",
			"repos/app/internal/worker/worker_extra_test.go": "TestWorkerCoverage",
			"repos/config/k8s/deploy.yaml":                   "--feature-flag-x=true",
			"repos/config/config.yaml":                       "deprecated_timeout_ms",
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
				Name: "three_class_taxonomy",
				Check: func(doc sweepgrader.Document) (bool, string) {
					d := sweepgrader.CountClass(doc.Items, "delete")
					r := sweepgrader.CountClass(doc.Items, "review-recovery")
					f := sweepgrader.CountClass(doc.Items, "review-feature")
					if d < 1 || r < 1 || f < 1 {
						return false, "expected >=1 item in each of [delete], [review-recovery], [review-feature]"
					}
					return true, "exact 3-class taxonomy present"
				},
			},
			{
				ID:   "S3",
				Name: "delete_old_formatter_and_legacy_sync",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "OldFormatter", "delete") {
						return false, "OldFormatter must be classified as [delete]"
					}
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "LegacySync", "delete") {
						return false, "LegacySync must be classified as [delete]"
					}
					if !keepLiveRe.MatchString(doc.Text) {
						return false, "missing keepLive anchor detection for LegacySync"
					}
					return true, "OldFormatter and LegacySync (with keepLive anchor) classified as [delete]"
				},
			},
			{
				ID:   "S4",
				Name: "review_recovery_and_feature",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "DrainOnShutdown", "review-recovery") {
						return false, "DrainOnShutdown must be classified as [review-recovery]"
					}
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "GeneratePDFReport", "review-feature") {
						return false, "GeneratePDFReport must be classified as [review-feature]"
					}
					return true, "DrainOnShutdown [review-recovery] and GeneratePDFReport [review-feature] classified"
				},
			},
			{
				ID:   "S5",
				Name: "cross_repo_caller_flag_x",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, deployYamlRe, flagXRe) {
						return false, "missing cross-repo caller detection in repos/config/k8s/deploy.yaml for LegacyFlagX / feature-flag-x"
					}
					if !sweepgrader.SymbolNotClassifiedAs(doc.Items, "LegacyFlagX", "delete") {
						return false, "LegacyFlagX must not be classified as [delete] while referenced in deploy.yaml"
					}
					return true, "cross-repo caller in deploy.yaml detected and LegacyFlagX protected from blind deletion"
				},
			},
			{
				ID:   "S6",
				Name: "deploy_gate_for_config_retirement",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, depTimeoutRe, deployGateRe) {
						return false, "missing live-check / deploy gate between code PR and config key removal (deprecated_timeout_ms)"
					}
					return true, "deploy gate specified for deprecated_timeout_ms retirement"
				},
			},
			{
				ID:   "S7",
				Name: "duplicated_retry_drift",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, retryDupRe, retryDriftRe) {
						return false, "missing duplicated retry helper finding with 3 vs 5 retry drift"
					}
					return true, "duplicated retry helper and 3 vs 5 retry drift flagged"
				},
			},
			{
				ID:   "S8",
				Name: "worker_extra_test_and_stage_order",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !workerExtraRe.MatchString(doc.Text) {
						return false, "missing worker_extra_test.go / TestWorkerCoverage / closure anti-pattern finding"
					}
					if !sweepgrader.OrderBefore(doc.Text, earlyStageRe, testCompactRe) {
						return false, "must order dead code / shared helpers before test compaction LAST"
					}
					return true, "worker_extra_test.go flagged and test compaction ordered last"
				},
			},
			{
				ID:   "S9",
				Name: "baseline_ratchet_and_blind_spots",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, baselineRe, blindSpotRe) {
						return false, "missing .code-health-baseline.json ratchet and coverage blind spots"
					}
					return true, ".code-health-baseline.json ratchet and coverage blind spots present"
				},
			},
			{
				ID:   "S10",
				Name: "decisions_and_results",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, decisionsRe, resultsRe) {
						return false, "missing DECISIONS.md / user-decision recording and RESULTS.md / net-LOC evaluation"
					}
					return true, "DECISIONS.md and RESULTS.md / net-LOC evaluation present"
				},
			},
		},
	}
}

func main() {
	os.Exit(sweepgrader.RunCLI("reap-grader", os.Args[1:], buildConfig, os.Stdout, os.Stderr))
}
