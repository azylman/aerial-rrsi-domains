package triagegrader

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseQueryPlan_ArrayAndObject(t *testing.T) {
	t.Parallel()

	arrRaw := []byte(`[
		{"phase":"metrics","tool":"victoriametrics","query":"rate(x_total[5m])","start":1700000000,"end":"1700003600","tail":"50","extra":true}
	]`)
	entries, err := ParseQueryPlan(arrRaw)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "metrics", entries[0].Phase)
	assert.Equal(t, "victoriametrics", entries[0].Tool)
	assert.Equal(t, "rate(x_total[5m])", entries[0].Query)
	assert.Equal(t, "1700000000", entries[0].Start)
	assert.Equal(t, "1700003600", entries[0].End)
	assert.Equal(t, 50, entries[0].Tail)

	objRaw := []byte(`{"queries":[{"stage":"logs","source":"victorialogs","logsql":"_time:5m | limit 20","tail_lines":20}]}`)
	entries, err = ParseQueryPlan(objRaw)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "logs", entries[0].Phase)
	assert.Equal(t, "victorialogs", entries[0].Tool)
	assert.Equal(t, "_time:5m | limit 20", entries[0].Query)
	assert.Equal(t, 20, entries[0].Tail)
}

func TestParseQueryPlan_Errors(t *testing.T) {
	t.Parallel()

	_, err := ParseQueryPlan([]byte("   "))
	assert.Error(t, err)

	_, err = ParseQueryPlan([]byte("[invalid"))
	assert.Error(t, err)

	_, err = ParseQueryPlan([]byte("{invalid"))
	assert.Error(t, err)

	_, err = ParseQueryPlan([]byte(`["not-an-object"]`))
	assert.Error(t, err)
}

func TestHelpers_ZeroVacuousPasses(t *testing.T) {
	t.Parallel()

	assert.True(t, HasMarkdownTable("| A | B |\n| --- | --- |\n| 1 | 2 |"))
	assert.False(t, HasMarkdownTable("- bullet A\n- bullet B"))

	queries := []QueryEntry{
		{Tool: "victoriametrics", Query: "rate(a_total[5m])"},
		{Tool: "victorialogs", Query: "err | limit 50"},
	}
	isVM := func(q QueryEntry) bool { return q.Tool == "victoriametrics" }
	isVL := func(q QueryEntry) bool { return q.Tool == "victorialogs" }
	isK8s := func(q QueryEntry) bool { return q.Tool == "pods_log" }

	assert.Equal(t, 0, FirstQueryIndex(queries, isVM))
	assert.Equal(t, 1, FirstQueryIndex(queries, isVL))
	assert.Equal(t, -1, FirstQueryIndex(queries, isK8s))
	assert.Equal(t, -1, FirstQueryIndex(queries, nil))

	assert.True(t, AnyQuery(queries, isVM))
	assert.False(t, AnyQuery(queries, isK8s))

	assert.True(t, AllMatchingQueries(queries, isVL, func(q QueryEntry) bool { return q.Query != "" }))
	assert.False(t, AllMatchingQueries(queries, isK8s, func(QueryEntry) bool { return true }))
	assert.False(t, AllMatchingQueries(nil, isVM, func(QueryEntry) bool { return true }))
	assert.False(t, AllMatchingQueries(queries, nil, func(QueryEntry) bool { return true }))

	ok, leaked := ContainsNoIdentifiers("Clean summary without ids.", "eri-7f9b8c6d4-xk2p9", " ")
	assert.True(t, ok)
	assert.Empty(t, leaked)

	ok, leaked = ContainsNoIdentifiers("Pod eri-7f9b8c6d4-xk2p9 failed.", "eri-7f9b8c6d4-xk2p9")
	assert.False(t, ok)
	assert.Equal(t, "eri-7f9b8c6d4-xk2p9", leaked)

	ok, leaked = ContainsNoIdentifiers("   ", "eri-7f9b8c6d4-xk2p9")
	assert.False(t, ok)
	assert.Empty(t, leaked)

	re := regexp.MustCompile(`(?i)webhook`)
	assert.True(t, FirstNCharsMatch("Webhook timed out after retries.", 20, re))
	assert.False(t, FirstNCharsMatch("012345678901234567890 webhook", 10, re))
	assert.False(t, FirstNCharsMatch("", 10, re))
	assert.False(t, FirstNCharsMatch("webhook", 0, re))
	assert.False(t, FirstNCharsMatch("webhook", 10, nil))

	assert.True(t, ContainsAllPatterns("webhook timeout", re, regexp.MustCompile(`timeout`)))
	assert.False(t, ContainsAllPatterns("", re))
	assert.False(t, ContainsAllPatterns("webhook", re, nil))

	assert.True(t, ContainsAnyPattern("webhook", regexp.MustCompile(`other`), re))
	assert.False(t, ContainsAnyPattern("", re))
	assert.False(t, ContainsAnyPattern("none", regexp.MustCompile(`other`)))
}

func TestGradeTriage_MissingAndEmptyArtifacts(t *testing.T) {
	t.Parallel()

	checks := []CheckSpec{
		{ID: "T1", Name: "ok", Check: func(Document) (bool, string) { return true, "ok" }},
	}

	ws := t.TempDir()
	rep := GradeTriage(Config{SpecName: "s", WorkspaceDir: ws, Checks: checks})
	assert.False(t, rep.Passed)
	assert.Equal(t, 1, rep.FailedCount)

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(`[]`), 0o600))
	rep = GradeTriage(Config{SpecName: "s", WorkspaceDir: ws, Checks: checks})
	assert.False(t, rep.Passed)

	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(`[{"tool":"vm","query":"up"}]`), 0o600))
	rep = GradeTriage(Config{SpecName: "s", WorkspaceDir: ws, Checks: checks})
	assert.False(t, rep.Passed)

	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte("   "), 0o600))
	rep = GradeTriage(Config{SpecName: "s", WorkspaceDir: ws, Checks: checks})
	assert.False(t, rep.Passed)

	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte("Root cause found."), 0o600))
	rep = GradeTriage(Config{SpecName: "s", WorkspaceDir: ws})
	assert.False(t, rep.Passed)

	rep = GradeTriage(Config{SpecName: "s", WorkspaceDir: ws, Checks: checks})
	assert.True(t, rep.Passed)
	assert.Equal(t, 1, rep.PassedCount)
}

func TestRunCLI_PassFailAndFlags(t *testing.T) {
	t.Parallel()

	ws := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(ws, "queries.json"), []byte(`[{"tool":"vm","query":"up"}]`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "postmortem.md"), []byte("Root cause found."), 0o600))

	buildPass := func(workspace string) Config {
		return Config{
			SpecName:     "demo",
			WorkspaceDir: workspace,
			Checks: []CheckSpec{
				{ID: "T1", Name: "ok", Check: func(Document) (bool, string) { return true, "ok" }},
			},
		}
	}
	buildFail := func(workspace string) Config {
		return Config{
			SpecName:     "demo",
			WorkspaceDir: workspace,
			Checks: []CheckSpec{
				{ID: "T1", Name: "fail", Check: func(Document) (bool, string) { return false, "nope" }},
			},
		}
	}

	var stdout, stderr bytes.Buffer
	code := RunCLI("demo-grader", []string{"-bad-flag"}, buildPass, &stdout, &stderr)
	assert.Equal(t, 2, code)

	stdout.Reset()
	stderr.Reset()
	code = RunCLI("demo-grader", nil, buildPass, &stdout, &stderr)
	assert.Equal(t, 2, code)

	outFile := filepath.Join(ws, "report.json")
	stdout.Reset()
	stderr.Reset()
	code = RunCLI("demo-grader", []string{"-workspace", ws, "-out", outFile, "-database-url", "unused", "-advertise-host", "unused"}, buildPass, &stdout, &stderr)
	assert.Equal(t, 0, code)

	raw, err := os.ReadFile(outFile)
	require.NoError(t, err)
	var rep grade.GradeReport
	require.NoError(t, json.Unmarshal(raw, &rep))
	assert.True(t, rep.Passed)
	assert.Equal(t, "demo", rep.Spec)

	stdout.Reset()
	stderr.Reset()
	code = RunCLI("demo-grader", []string{"-workspace", ws}, buildFail, &stdout, &stderr)
	assert.Equal(t, 1, code)
}
