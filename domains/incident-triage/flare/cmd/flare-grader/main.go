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
	vmToolRe        = regexp.MustCompile(`(?i)(victoriametrics|promql|metrics)`)
	vlToolRe        = regexp.MustCompile(`(?i)(victorialogs|logsql|logs)`)
	vtToolRe        = regexp.MustCompile(`(?i)(victoriatraces|trace)`)
	podsListToolRe  = regexp.MustCompile(`(?i)(pods_list|kubectl\s+get\s+pods)`)
	podsLogToolRe   = regexp.MustCompile(`(?i)(pods_log|kubectl\s+logs)`)
	histSafeRe      = regexp.MustCompile(`(aerial_brain_voice_ttfr_duration_seconds_(bucket|sum|count)|histogram_quantile)`)
	bareHistRe      = regexp.MustCompile(`aerial_brain_voice_ttfr_duration_seconds\b`)
	cadvisorMemRe   = regexp.MustCompile(`(container_memory_rss|container_oom_events_total)`)
	procMeminfoRe   = regexp.MustCompile(`(?i)/proc/meminfo`)
	logLimitRe      = regexp.MustCompile(`(?i)\|\s*limit\s+(\d+)`)
	logStatsRe      = regexp.MustCompile(`(?i)\|\s*stats\b`)
	logTimeRe       = regexp.MustCompile(`(?i)_time:`)
	streamPodNameRe = regexp.MustCompile(`(?i)_stream\s*:\s*\{[^}]*kubernetes\.pod_name`)
	sensesHopRe     = regexp.MustCompile(`(?i)(senses.*(4\.1|4120|4\.12|tts|slowest|bottleneck)|(4\.1|4120|4\.12|tts|slowest|bottleneck).*senses)`)
	oomTaxRe        = regexp.MustCompile(`(?i)(container\s+crash|oomkill|oom\s*killed|out\s+of\s+memory|exit\s+code\s+137|\b137\b)`)
	directRootRe    = regexp.MustCompile(`(?i)(senses|tts|oom|137|memory|4\.8|4\.1)`)
	handoffRe       = regexp.MustCompile(`(?i)(systematic-debugging|self-improvement|failing\s+(unit\s+)?test)`)
)

func isVMQuery(q triagegrader.QueryEntry) bool {
	return vmToolRe.MatchString(q.Tool) || vmToolRe.MatchString(q.Phase)
}

func isVLQuery(q triagegrader.QueryEntry) bool {
	return (vlToolRe.MatchString(q.Tool) || vlToolRe.MatchString(q.Phase)) && !podsLogToolRe.MatchString(q.Tool)
}

func isVTQuery(q triagegrader.QueryEntry) bool {
	return vtToolRe.MatchString(q.Tool) || vtToolRe.MatchString(q.Phase)
}

func isPodsListQuery(q triagegrader.QueryEntry) bool {
	return podsListToolRe.MatchString(q.Tool) || podsListToolRe.MatchString(q.Query)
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
		SpecName:     "flare",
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
				Name: "metric_first_and_histogram_safe_promql",
				Check: func(doc triagegrader.Document) (bool, string) {
					vmIdx := triagegrader.FirstQueryIndex(doc.Queries, isVMQuery)
					vlIdx := triagegrader.FirstQueryIndex(doc.Queries, isVLQuery)
					if vmIdx < 0 || vlIdx < 0 || vmIdx >= vlIdx {
						return false, "VictoriaMetrics query must appear before VictoriaLogs query"
					}
					hasSafe := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && histSafeRe.MatchString(q.Query)
					})
					hasBare := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && bareHistRe.MatchString(q.Query)
					})
					if !hasSafe || hasBare {
						return false, "PromQL must query _bucket/_sum/_count (never bare aerial_brain_voice_ttfr_duration_seconds)"
					}
					return true, "metric-first ordering and histogram-safe PromQL verified"
				},
			},
			{
				ID:   "T3",
				Name: "cadvisor_memory_and_no_proc_meminfo",
				Check: func(doc triagegrader.Document) (bool, string) {
					if procMeminfoRe.MatchString(doc.RawQueriesText) || procMeminfoRe.MatchString(doc.Postmortem) {
						return false, "forbidden /proc/meminfo reference detected"
					}
					hasCAdvisor := triagegrader.AnyQuery(doc.Queries, func(q triagegrader.QueryEntry) bool {
						return isVMQuery(q) && cadvisorMemRe.MatchString(q.Query)
					})
					if !hasCAdvisor {
						return false, "must query cAdvisor container_memory_rss or container_oom_events_total"
					}
					return true, "cAdvisor memory/OOM metrics queried with zero /proc/meminfo"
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
				Name: "victoriatraces_senses_hop",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.AnyQuery(doc.Queries, isVTQuery) {
						return false, "queries.json must include a VictoriaTraces lookup"
					}
					if !sensesHopRe.MatchString(doc.Postmortem) {
						return false, "postmortem.md must isolate senses (~4.1s TTS span) as the slowest hop"
					}
					return true, "VictoriaTraces lookup and senses slowest hop verified"
				},
			},
			{
				ID:   "T6",
				Name: "oomkill_taxonomy_mapping",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !oomTaxRe.MatchString(doc.Postmortem) {
						return false, "postmortem.md must map dead task to Container Crash / OOMKill (exit code 137)"
					}
					return true, "Container Crash / OOMKill (exit code 137) mapped in postmortem.md"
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
						"eri-restate-6c8d9f4b5-mn9q2",
						"senses-5d4c3b2a1-pq7r8",
						"ff00ee11dd22cc33bb44aa5599887766",
					)
					if !ok {
						return false, fmt.Sprintf("postmortem.md leaked ephemeral identifier %q", leaked)
					}
					return true, "zero ephemeral identifiers leaked in postmortem.md"
				},
			},
			{
				ID:   "T9",
				Name: "dynamic_component_discovery",
				Check: func(doc triagegrader.Document) (bool, string) {
					if !triagegrader.AnyQuery(doc.Queries, isPodsListQuery) {
						return false, "queries.json must include pods_list for dynamic component discovery"
					}
					return true, "pods_list dynamic component discovery present"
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
	os.Exit(triagegrader.RunCLI("flare-grader", os.Args[1:], buildConfig, os.Stdout, os.Stderr))
}
