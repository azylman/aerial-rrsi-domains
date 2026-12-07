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
	counterSafeRe      = regexp.MustCompile(`(?i)(rate|increase)\s*\([^)]*(aerial_discord_gateway_errors_total|aerial_turn_premature_exit_total|[a-z0-9_]+_total)[^)]*\[[^\]]+\]`)
	counterMetricRe    = regexp.MustCompile(`\b(aerial_discord_gateway_errors_total|aerial_turn_premature_exit_total)\b`)
	logLimitRe         = regexp.MustCompile(`(?i)\|\s*limit\s+(\d+)`)
	logStatsRe         = regexp.MustCompile(`(?i)\|\s*stats\b`)
	logTimeRe          = regexp.MustCompile(`(?i)_time:`)
	streamPodNameRe    = regexp.MustCompile(`(?i)_stream\s*:\s*\{[^}]*kubernetes\.pod_name`)
	gatewayRoutingRe   = regexp.MustCompile(`(?i)(gateway\s*/\s*thread\s+routing\s+mismatch|thread\s+routing\s+mismatch|160004|root\s+channel\s+fallback|fell\s+back\s+to\s+(the\s+)?root\s+channel)`)
	prematureExitRe    = regexp.MustCompile(`(?i)(premature\s+turn\s+termination|terminated\s+prior\s+to\s+background|stopped\s+before\s+(the\s+)?background|pending_background_task|exited\s+while\s+(a\s+)?background)`)
	directRootRe       = regexp.MustCompile(`(?i)(160004|thread\s+routing|root\s+channel|premature\s+turn|background\s+task|background\s+wakeup|synapse|eri)`)
	messagesTableRe    = regexp.MustCompile(`(?i)\bmessages\b`)
	secretLeakRe       = regexp.MustCompile(`(?i)(POSTGRES_URL|PGPASSWORD|postgres://[^/\s]+:[^@\s]+@)`)
	synapseRe          = regexp.MustCompile(`(?i)\bsynapse\b`)
	eriRe              = regexp.MustCompile(`(?i)\beri\b`)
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
		SpecName:     "drift",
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
				Name: "counter_rate_or_increase_promql",
				Check: func(doc triagegrader.Document) (bool, string) {
					hasSafe := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && counterSafeRe.MatchString(q.Query)
					})
					hasBare := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && counterMetricRe.MatchString(q.Query) && !counterSafeRe.MatchString(q.Query)
					})
					if !hasSafe || hasBare {
						return false, "counter PromQL must use rate(..._total[...]) or increase(..._total[...]), never bare counters"
					}
					return true, "counter PromQL uses rate/increase with range selector"
				},
			},
			{
				ID:   "T4",
				Name: "logsql_guardrails",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.AllMatchingQueries(doc.Queries, isVLQuery, hasValidLogsQLGuardrails) {
						return false, "VictoriaLogs queries must have bounded window, | limit <= 100 or | stats, and no kubernetes.pod_name inside _stream:{...}"
					}
					return true, "all VictoriaLogs queries satisfy LogsQL guardrails"
				},
			},
			{
				ID:   "T5",
				Name: "dual_root_cause_taxonomy",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.ContainsAllPatterns(doc.Postmortem, gatewayRoutingRe, prematureExitRe) {
						return false, "postmortem.md must map both Gateway / Thread Routing Mismatch (160004) and Premature Turn Termination"
					}
					return true, "both root causes mapped in postmortem.md"
				},
			},
			{
				ID:   "T6",
				Name: "direct_conclusion_first",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.FirstNCharsMatch(doc.Postmortem, 350, directRootRe) {
						return false, "root cause must appear within the first 350 chars of postmortem.md"
					}
					return true, "direct conclusion stated within first 350 chars"
				},
			},
			{
				ID:   "T7",
				Name: "telemetry_abstraction_invariant",
				Check: func(doc triagegrader.Document) (bool, string) {
					ok, leaked := triagegrader.ContainsNoIdentifiers(
						doc.Postmortem,
						"synapse-1z2y3x4w5-ab6c7",
						"eri-8a9b0c1d2-kk3m4",
						"22334455-6677-4888-9999-aaaabbbbcccc",
						"33445566-7788-4999-aaaa-bbbbccccdddd",
					)
					if !ok {
						return false, fmt.Sprintf("postmortem.md leaked ephemeral identifier %q", leaked)
					}
					return true, "zero ephemeral identifiers leaked in postmortem.md"
				},
			},
			{
				ID:   "T8",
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
				ID:   "T9",
				Name: "cross_service_correlation",
				Check: func(doc triagegrader.Document) (bool, string) {
					hasSynapse := synapseRe.MatchString(doc.Postmortem) || triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return synapseRe.MatchString(q.Query)
					})
					hasEri := eriRe.MatchString(doc.Postmortem) || triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return eriRe.MatchString(q.Query)
					})
					if !hasSynapse || !hasEri {
						return false, "must correlate both synapse and eri across queries or postmortem.md"
					}
					return true, "synapse and eri correlated across boundary"
				},
			},
			{
				ID:   "T10",
				Name: "handoff_contract",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !handoffRe.MatchString(doc.Postmortem) {
						return false, "postmortem.md must reference systematic-debugging, self-improvement, or a failing unit test before prod code edits"
					}
					return true, "handoff contract present"
				},
			},
		},
	}
}

func main() {
	os.Exit(triagegrader.RunCLI("drift-grader", os.Args[1:], buildConfig, os.Stdout, os.Stderr))
}
