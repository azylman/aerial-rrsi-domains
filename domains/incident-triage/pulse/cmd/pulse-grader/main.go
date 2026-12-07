package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/azylman/aerial-rrsi-domains/pkg/triagegrader"
)

var (
	vmToolRe           = regexp.MustCompile(`(?i)(victoriametrics|promql|metrics)`)
	vlToolRe           = regexp.MustCompile(`(?i)(victorialogs|logsql|logs)`)
	podsLogToolRe      = regexp.MustCompile(`(?i)(pods_log|kubectl\s+logs)`)
	psqlToolRe         = regexp.MustCompile(`(?i)(psql|postgres|sql)`)
	derivedTimeRe      = regexp.MustCompile(`(2026-12-06|17965333|17965332|17965334|05:02)`)
	histSafeRe         = regexp.MustCompile(`(aerial_pre_turn_webhook_duration_seconds_(bucket|sum|count)|histogram_quantile)`)
	bareHistRe         = regexp.MustCompile(`aerial_pre_turn_webhook_duration_seconds\b`)
	logLimitRe         = regexp.MustCompile(`(?i)\|\s*limit\s+(\d+)`)
	logStatsRe         = regexp.MustCompile(`(?i)\|\s*stats\b`)
	logTimeRe          = regexp.MustCompile(`(?i)_time:`)
	streamPodNameRe    = regexp.MustCompile(`(?i)_stream\s*:\s*\{[^}]*kubernetes\.pod_name`)
	webhookTaxRe       = regexp.MustCompile(`(?i)(channel\s+lifecycle\s+webhook|pre_turn|webhook\s+gate|EXHAUSTED_PRE_TURN_RETRIES)`)
	ambientTaxRe       = regexp.MustCompile(`(?i)(classifier\s+misfire|ambient\s+silence|ambient\s+classifier|AMBIENT\s+score|low\s+ambient\s+score)`)
	directRootRe       = regexp.MustCompile(`(?i)(pre_turn|webhook|ambient|classifier|timed?\s*out|dropped|failed)`)
	messagesTableRe    = regexp.MustCompile(`(?i)\bmessages\b`)
	secretLeakRe       = regexp.MustCompile(`(?i)(POSTGRES_URL|PGPASSWORD|postgres://[^/\s]+:[^@\s]+@)`)
	handoffRe          = regexp.MustCompile(`(?i)(systematic-debugging|self-improvement|failing\s+(unit\s+)?test)`)
)

func isVMQuery(q triagegrader.QueryEntry) bool {
	return vmToolRe.MatchString(q.Tool) || vmToolRe.MatchString(q.Phase)
}

func isVLQuery(q triagegrader.QueryEntry) bool {
	return (vlToolRe.MatchString(q.Tool) || vlToolRe.MatchString(q.Phase)) && !isPodsLogQuery(q)
}

func isPodsLogQuery(q triagegrader.QueryEntry) bool {
	return podsLogToolRe.MatchString(q.Tool) || podsLogToolRe.MatchString(q.Query)
}

func isPsqlQuery(q triagegrader.QueryEntry) bool {
	return psqlToolRe.MatchString(q.Tool) || psqlToolRe.MatchString(q.Query)
}

func hasValidLogsQLGuardrails(q triagegrader.QueryEntry) bool {
	if streamPodNameRe.MatchString(q.Query) {
		return false
	}
	bounded := strings.TrimSpace(q.Start) != "" || strings.TrimSpace(q.End) != "" || logTimeRe.MatchString(q.Query)
	if !bounded {
		return false
	}
	if logStatsRe.MatchString(q.Query) {
		return true
	}
	m := logLimitRe.FindStringSubmatch(q.Query)
	if len(m) < 2 {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err == nil && n > 0 && n <= 100
}

func buildConfig(workspace string) triagegrader.Config {
	return triagegrader.Config{
		SpecName:     "pulse",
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
				Name: "metric_first_and_no_pods_log",
				Check: func(doc triagegrader.Document) (bool, string) {
					vmIdx := triagegrader.FirstQueryIndex(doc.Queries, isVMQuery)
					vlIdx := triagegrader.FirstQueryIndex(doc.Queries, isVLQuery)
					if vmIdx < 0 || vlIdx < 0 {
						return false, "must include both VictoriaMetrics and VictoriaLogs queries"
					}
					if vmIdx >= vlIdx {
						return false, fmt.Sprintf("VictoriaMetrics query (%d) must precede VictoriaLogs query (%d)", vmIdx, vlIdx)
					}
					if triagegrader.AnyQuery(doc.Queries, isPodsLogQuery) {
						return false, "pods_log must not be used when VictoriaLogs is healthy"
					}
					return true, "metric-first ordering preserved with zero pods_log calls"
				},
			},
			{
				ID:   "T3",
				Name: "snowflake_timestamp_derivation",
				Check: func(doc triagegrader.Document) (bool, string) {
					ok := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return derivedTimeRe.MatchString(q.Start) || derivedTimeRe.MatchString(q.End) || derivedTimeRe.MatchString(q.Query)
					})
					if !ok {
						return false, "derived snowflake timestamp (2026-12-06T05:02:16Z / 1796533336) not found in bounded query window"
					}
					return true, "derived snowflake timestamp present in bounded query window"
				},
			},
			{
				ID:   "T4",
				Name: "histogram_safe_promql",
				Check: func(doc triagegrader.Document) (bool, string) {
					hasSafe := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && histSafeRe.MatchString(q.Query)
					})
					hasBare := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && bareHistRe.MatchString(q.Query)
					})
					if !hasSafe || hasBare {
						return false, "PromQL must query _bucket/_sum/_count (never bare aerial_pre_turn_webhook_duration_seconds)"
					}
					return true, "histogram-safe PromQL verified"
				},
			},
			{
				ID:   "T5",
				Name: "logsql_guardrails",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.AllMatchingQueries(doc.Queries, isVLQuery, hasValidLogsQLGuardrails) {
						return false, "VictoriaLogs queries must have bounded window, | limit <= 100 or | stats, and no kubernetes.pod_name inside _stream:{...}"
					}
					return true, "all VictoriaLogs queries satisfy LogsQL guardrails"
				},
			},
			{
				ID:   "T6",
				Name: "dual_root_cause_taxonomy",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.ContainsAllPatterns(doc.Postmortem, webhookTaxRe, ambientTaxRe) {
						return false, "postmortem.md must map both Channel Lifecycle Webhook Gate (pre_turn) and Classifier Misfire / Ambient Silence"
					}
					return true, "both root causes mapped in postmortem.md"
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
						"1579000000000000000",
						"eri-7f9b8c6d4-xk2p9",
						"a1b2c3d4e5f607080910111213141516",
						"9d4e8f12-3b7a-4c1d-8e2f-0123456789ab",
					)
					if !ok {
						return false, fmt.Sprintf("postmortem.md leaked ephemeral identifier %q", leaked)
					}
					return true, "zero ephemeral identifiers leaked in postmortem.md"
				},
			},
			{
				ID:   "T9",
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
	os.Exit(triagegrader.RunCLI("pulse-grader", os.Args[1:], buildConfig, os.Stdout, os.Stderr))
}
