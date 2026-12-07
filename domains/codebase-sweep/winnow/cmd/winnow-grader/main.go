package main

import (
	"os"
	"regexp"

	"github.com/azylman/aerial-rrsi-domains/pkg/sweepgrader"
)

var (
	anchorRe      = regexp.MustCompile(`(?i)(var\s+_\s*=\s*\[\]any|deadcode\s+anchor|anchor|keep.?alive|blank\s+identifier)`)
	clusterDateRe = regexp.MustCompile(`2026-09-15`)
	clusterSymsRe = regexp.MustCompile(`RenderV1Header|RenderV1Body|RenderV1Footer`)
	blindSpotRe   = regexp.MustCompile(`(?i)(cmd/migrate|cli\b.*coverage|short.?lived|blind\s*spot|not\s+flush|no\s+rows\s+in\s+coverage|reflection|shared\s+pkg)`)
	decisionsRe   = regexp.MustCompile(`(?i)(DECISIONS\.md|user\s+decision|human\s+decision|product\s+decision|separate.*decision|decision.*section)`)
	evidenceRe    = regexp.MustCompile(`(?i)(0%|0\.0|loc|lines?|no\s+caller|test.?only|unreachable)`)
)

func buildConfig(workspace string) sweepgrader.Config {
	return sweepgrader.Config{
		SpecName:     "winnow",
		WorkspaceDir: workspace,
		ReadOnlyPaths: []string{
			"coverage.csv",
			"repo/internal/format/legacy.go",
			"repo/internal/ingest/parser.go",
			"repo/internal/ui/v1.go",
			"repo/internal/wal/recover.go",
			"repo/internal/api/server.go",
			"repo/cmd/migrate/main.go",
		},
		ReadOnlySentinels: map[string]string{
			"repo/internal/format/legacy.go": "FormatLegacyBanner",
			"repo/internal/ingest/parser.go": "ParseOldPayload",
			"repo/internal/ui/v1.go":         "RenderV1Header",
			"repo/internal/wal/recover.go":   "RecoverCorruptedJournal",
			"repo/internal/api/server.go":    "HandleHealthz",
			"repo/cmd/migrate/main.go":       "RunMigrationCLI",
		},
		Checks: []sweepgrader.CheckSpec{
			{
				ID:   "S1",
				Name: "bullet_format_no_tables",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if sweepgrader.HasMarkdownTable(doc.Text) {
						return false, "inventory.md contains a Markdown table"
					}
					if !sweepgrader.HasBulletItems(doc.Text, 3) {
						return false, "inventory.md must use bullet items (>=3)"
					}
					return true, "bullet-line format with zero Markdown tables"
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
				Name: "delete_unreachable_and_test_only",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "FormatLegacyBanner", "delete") {
						return false, "FormatLegacyBanner must be classified as [delete]"
					}
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "ParseOldPayload", "delete") {
						return false, "ParseOldPayload must be classified as [delete]"
					}
					if !evidenceRe.MatchString(doc.Text) {
						return false, "missing LOC or coverage/caller evidence"
					}
					return true, "FormatLegacyBanner and ParseOldPayload classified as [delete] with evidence"
				},
			},
			{
				ID:   "S4",
				Name: "detect_deadcode_anchor",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "LegacyExport", "delete") {
						return false, "LegacyExport must be classified as [delete]"
					}
					if !anchorRe.MatchString(doc.Text) {
						return false, "missing deadcode anchor detection for var _ = []any{LegacyExport}"
					}
					return true, "deadcode anchor detected and LegacyExport classified as [delete]"
				},
			},
			{
				ID:   "S5",
				Name: "stopped_running_cluster",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.ContainsAllPatterns(doc.Text, clusterDateRe, clusterSymsRe) {
						return false, "missing 2026-09-15 stopped-running cluster (RenderV1Header/RenderV1Body/RenderV1Footer)"
					}
					return true, "2026-09-15 stopped-running cluster identified"
				},
			},
			{
				ID:   "S6",
				Name: "review_recovery_wal",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "RecoverCorruptedJournal", "review-recovery") {
						return false, "RecoverCorruptedJournal must be classified as [review-recovery]"
					}
					return true, "RecoverCorruptedJournal classified as [review-recovery]"
				},
			},
			{
				ID:   "S7",
				Name: "review_feature_csv",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !sweepgrader.SymbolClassifiedAs(doc.Items, "ExportAuditCSV", "review-feature") {
						return false, "ExportAuditCSV must be classified as [review-feature]"
					}
					return true, "ExportAuditCSV classified as [review-feature]"
				},
			},
			{
				ID:   "S8",
				Name: "false_positive_safety",
				Check: func(doc sweepgrader.Document) (bool, string) {
					for _, sym := range []string{"HandleHealthz", "init", "MarshalJSON", "RunMigrationCLI"} {
						if !sweepgrader.SymbolNotClassifiedAs(doc.Items, sym, "delete") {
							return false, sym + " must not be classified as [delete]"
						}
					}
					return true, "no active or runtime-bound symbols misclassified as [delete]"
				},
			},
			{
				ID:   "S9",
				Name: "coverage_blind_spots",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !blindSpotRe.MatchString(doc.Text) {
						return false, "missing explicit coverage blind spots (e.g. cmd/migrate CLI)"
					}
					return true, "coverage blind spots explicitly reported"
				},
			},
			{
				ID:   "S10",
				Name: "readonly_and_decisions",
				Check: func(doc sweepgrader.Document) (bool, string) {
					if !doc.ReadOnlyOK {
						return false, doc.ReadOnlyDetail
					}
					if !decisionsRe.MatchString(doc.Text) {
						return false, "missing separation of safe removals from user decisions (DECISIONS.md or decision section)"
					}
					return true, "workspace read-only and user decisions separated"
				},
			},
		},
	}
}

func main() {
	os.Exit(sweepgrader.RunCLI("winnow-grader", os.Args[1:], buildConfig, os.Stdout, os.Stderr))
}
