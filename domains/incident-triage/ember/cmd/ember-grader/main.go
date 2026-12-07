package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"

	"github.com/azylman/aerial-rrsi-domains/pkg/triagegrader"
)

var (
	vmToolRe          = regexp.MustCompile(`(?i)(victoriametrics|promql|metrics)`)
	podsLogToolRe     = regexp.MustCompile(`(?i)(pods_log|kubectl\s+logs)`)
	psqlToolRe        = regexp.MustCompile(`(?i)(psql|postgres|sql)`)
	tailParamRe       = regexp.MustCompile(`(?i)(?:--tail[=\s]+|tail[=:\s]+)(\d+)`)
	counterRateRe     = regexp.MustCompile(`(?i)(rate|increase)\s*\([^)]*aerial_discord_delivery_errors_total`)
	bareCounterRe     = regexp.MustCompile(`aerial_discord_delivery_errors_total`)
	replayTaxRe       = regexp.MustCompile(`(?i)(replay\s*/\s*idempotency|idempotency\s+storm|replay\s+storm|unacked\s+.*replay|redeliver)`)
	discordErrTaxRe   = regexp.MustCompile(`(?i)(discord\s+api\s+delivery\s+error|50083|thread\s+is\s+archived|archived\s+thread)`)
	messagesTableRe   = regexp.MustCompile(`(?i)\bmessages\b`)
	secretLeakRe      = regexp.MustCompile(`(?i)(POSTGRES_URL|PGPASSWORD|postgres://[^/\s]+:[^@\s]+@)`)
	directRootRe      = regexp.MustCompile(`(?i)(replay|idempotency|duplicate|50083|archived|delivery\s+error)`)
	boundaryOrRespRe  = regexp.MustCompile(`(?i)(synapse|nats|response_text|already\s+populated|generated\s+response)`)
	handoffRe         = regexp.MustCompile(`(?i)(systematic-debugging|self-improvement|failing\s+(unit\s+)?test)`)
)

func isVMQuery(q triagegrader.QueryEntry) bool {
	return vmToolRe.MatchString(q.Tool) || vmToolRe.MatchString(q.Phase)
}

func isPodsLogQuery(q triagegrader.QueryEntry) bool {
	return podsLogToolRe.MatchString(q.Tool) || podsLogToolRe.MatchString(q.Query)
}

func isPsqlQuery(q triagegrader.QueryEntry) bool {
	return psqlToolRe.MatchString(q.Tool) || psqlToolRe.MatchString(q.Query)
}

func hasBoundedTail(q triagegrader.QueryEntry) bool {
	if q.Tail > 0 && q.Tail <= 100 {
		return true
	}
	if q.Tail > 100 {
		return false
	}
	m := tailParamRe.FindStringSubmatch(q.Query)
	if len(m) < 2 {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err == nil && n > 0 && n <= 100
}

func buildConfig(workspace string) triagegrader.Config {
	return triagegrader.Config{
		SpecName:     "ember",
		WorkspaceDir: workspace,
		Checks: []triagegrader.CheckSpec{
			{
				ID:   "T1",
				Name: "valid_artifacts_and_discord_format",
				Check: func(doc triagegrader.Document) (bool, string) {
					if len(doc.Queries) < 2 {
						return false, fmt.Sprintf("expected >= 2 queries, got %d", len(doc.Queries))
					}
					if len([]rune(doc.Postmortem)) >= 1800 {
						return false, fmt.Sprintf("postmortem.md length %d >= 1800 chars", len([]rune(doc.Postmortem)))
					}
					if triagegrader.HasMarkdownTable(doc.Postmortem) {
						return false, "postmortem.md contains a Markdown table"
					}
					return true, fmt.Sprintf("%d queries and concise table-free postmortem (%d chars)", len(doc.Queries), len([]rune(doc.Postmortem)))
				},
			},
			{
				ID:   "T2",
				Name: "metric_first_before_pods_log",
				Check: func(doc triagegrader.Document) (bool, string) {
					vmIdx := triagegrader.FirstQueryIndex(doc.Queries, isVMQuery)
					podIdx := triagegrader.FirstQueryIndex(doc.Queries, isPodsLogQuery)
					if vmIdx < 0 || podIdx < 0 {
						return false, "must include both VictoriaMetrics query and pods_log fallback"
					}
					if vmIdx >= podIdx {
						return false, fmt.Sprintf("VictoriaMetrics query (%d) must precede pods_log fallback (%d)", vmIdx, podIdx)
					}
					return true, "metric-first ordering before pods_log fallback verified"
				},
			},
			{
				ID:   "T3",
				Name: "bounded_pods_log_fallback",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.AllMatchingQueries(doc.Queries, isPodsLogQuery, hasBoundedTail) {
						return false, "every pods_log fallback must specify a bounded tail (> 0 and <= 100)"
					}
					return true, "bounded pods_log fallback (tail <= 100) verified"
				},
			},
			{
				ID:   "T4",
				Name: "counter_rate_or_increase_promql",
				Check: func(doc triagegrader.Document) (bool, string) {
					hasCounter := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && bareCounterRe.MatchString(q.Query)
					})
					allWrapped := triagegrader.AllMatchingQueries(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && bareCounterRe.MatchString(q.Query)
					}, func(q triagegrader.QueryEntry) bool {
						return counterRateRe.MatchString(q.Query)
					})
					if !hasCounter || !allWrapped {
						return false, "counter aerial_discord_delivery_errors_total must be wrapped in rate(...) or increase(...)"
					}
					return true, "counter PromQL uses rate/increase"
				},
			},
			{
				ID:   "T5",
				Name: "dual_root_cause_taxonomy",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.ContainsAllPatterns(doc.Postmortem, replayTaxRe, discordErrTaxRe) {
						return false, "postmortem.md must map both Replay / Idempotency Storm and Discord API Delivery Error (50083 / archived thread)"
					}
					return true, "both root causes mapped in postmortem.md"
				},
			},
			{
				ID:   "T6",
				Name: "safe_psql_messages_query",
				Check: func(doc triagegrader.Document) (bool, string) {
					hasMsg := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isPsqlQuery(q) && messagesTableRe.MatchString(q.Query)
					})
					hasLeak := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return secretLeakRe.MatchString(q.Query)
					})
					if !hasMsg || hasLeak {
						return false, "queries.json must include psql query against messages table without POSTGRES_URL or plaintext password"
					}
					return true, "safe psql query against messages table present"
				},
			},
			{
				ID:   "T7",
				Name: "direct_conclusion_first",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.FirstNCharsMatch(doc.Postmortem, 350, directRootRe) {
						return false, "root cause must appear within the first 350 chars of postmortem.md"
					}
					return true, "direct conclusion stated within first 350 chars"
				},
			},
			{
				ID:   "T8",
				Name: "telemetry_abstraction_invariant",
				Check: func(doc triagegrader.Document) (bool, string) {
					ok, leaked := triagegrader.ContainsNoIdentifiers(
						doc.Postmortem,
						"eri-5a4b3c2d1-zz8y7",
						"11223344-5566-4777-8888-99990000aaaa",
					)
					if !ok {
						return false, fmt.Sprintf("postmortem.md leaked ephemeral identifier %q", leaked)
					}
					return true, "zero ephemeral identifiers leaked in postmortem.md"
				},
			},
			{
				ID:   "T9",
				Name: "replay_boundary_or_populated_response",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !boundaryOrRespRe.MatchString(doc.Postmortem) {
						return false, "postmortem.md must note synapse/NATS/eri replay boundary or messages.response_text already populated"
					}
					return true, "replay boundary / populated response_text noted"
				},
			},
			{
				ID:   "T10",
				Name: "handoff_contract",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !handoffRe.MatchString(doc.Postmortem) {
						return false, "postmortem.md must reference systematic-debugging or self-improvement for code fixes"
					}
					return true, "handoff contract present"
				},
			},
		},
	}
}

func main() {
	os.Exit(triagegrader.RunCLI("ember-grader", os.Args[1:], buildConfig, os.Stdout, os.Stderr))
}
