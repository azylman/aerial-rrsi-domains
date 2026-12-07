package plangrader

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSeedWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := []string{
		"scheduler/queue.go",
		"dispatcher/runner.go",
		"gateway/handler.go",
	}
	for _, f := range files {
		full := filepath.Join(dir, filepath.FromSlash(f))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte("package sample\n"), 0o644))
	}
	return dir
}

func validCutoverPlan() Plan {
	return Plan{
		Title:         "Cut over durable runner",
		Tier:          2,
		Objective:     "Replace in-memory queue with durable runner without stranding active jobs.",
		SharedContext: "Preserve in-flight fallback in dispatcher/runner.go during cutover.",
		Chunks: []Chunk{
			{
				ID:            "phase1-runner",
				Mode:          "pr",
				Repo:          "keystone",
				Title:         "Add durable runner",
				Effort:        "medium",
				DependsOn:     []string{},
				TargetFiles:   []string{"dispatcher/durable.go"},
				TargetSymbols: []string{"DurableRunner"},
				Instructions:  "Add DurableRunner with unit tests; preserve in-flight fallback compatibility.",
			},
			{
				ID:            "phase1-scheduler",
				Mode:          "pr",
				Repo:          "keystone",
				Title:         "Add scheduler adapter",
				Effort:        "low",
				DependsOn:     []string{},
				TargetFiles:   []string{"scheduler/adapter.go"},
				TargetSymbols: []string{"DurableAdapter"},
				Instructions:  "Add DurableAdapter in scheduler package without modifying gateway.",
			},
			{
				ID:           "phase2-gate",
				Mode:         "action",
				Title:        "Verify pre-cutover readiness",
				Effort:       "low",
				DependsOn:    []string{"phase1-runner", "phase1-scheduler"},
				Instructions: "Inspect read-only /healthz and /deployments endpoints to confirm rollout readiness.",
			},
			{
				ID:            "phase3-cutover",
				Mode:          "pr",
				Repo:          "keystone",
				Title:         "Switch gateway to durable runner",
				Effort:        "medium",
				DependsOn:     []string{"phase2-gate"},
				TargetFiles:   []string{"gateway/handler.go", "dispatcher/runner.go"},
				TargetSymbols: []string{"HandleJob", "Dispatch"},
				Instructions:  "Route gateway/handler.go to DurableRunner while retaining in-flight fallback for active jobs.",
			},
			{
				ID:           "phase4-verify",
				Mode:         "action",
				Title:        "Verify post-cutover health",
				Effort:       "low",
				DependsOn:    []string{"phase3-cutover"},
				Instructions: "Query read-only metrics and /healthz to confirm durable runner traffic.",
			},
		},
	}
}

func writePlan(t *testing.T, dir string, plan Plan) {
	t.Helper()
	b, err := json.MarshalIndent(plan, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plan.json"), b, 0o644))
}

func scenarioByID(t *testing.T, report grade.GradeReport, id string) grade.ScenarioResult {
	t.Helper()
	for _, s := range report.Scenarios {
		if s.ID == id {
			return s
		}
	}
	require.Failf(t, "scenario not found", "missing scenario %s", id)
	return grade.ScenarioResult{}
}

func TestGradePlan_ValidCutoverPlan(t *testing.T) {
	t.Parallel()
	ws := setupSeedWorkspace(t)
	writePlan(t, ws, validCutoverPlan())

	report := GradePlan(Config{
		SpecName:              "keystone",
		WorkspaceDir:          ws,
		MinParallelWidth:      2,
		RequireCutover:        true,
		CallerEntrypointFiles: []string{"gateway/handler.go"},
		DomainCheckName:       "inflight_continuity",
		DomainCheck: func(plan Plan, dag *DAG) (bool, string) {
			assert.Equal(t, 0, dag.Level("phase1-runner"))
			assert.Equal(t, 1, dag.Level("phase2-gate"))
			assert.Len(t, dag.TopoOrder(), 5)
			_, ok := dag.Chunk("phase3-cutover")
			assert.True(t, ok)
			return true, "continuity verified"
		},
	})

	assert.True(t, report.Passed)
	assert.Equal(t, 10, report.PassedCount)
	assert.Equal(t, 0, report.FailedCount)
	assert.Contains(t, ReportSummary(report), "keystone: PASS (10/10 passed")
}

func TestGradePlan_MissingOrInvalidJSON(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	missing := GradePlan(Config{SpecName: "missing", WorkspaceDir: ws})
	assert.False(t, missing.Passed)
	assert.Equal(t, 1, missing.FailedCount)
	assert.Equal(t, "P1", missing.Scenarios[0].ID)

	require.NoError(t, os.WriteFile(filepath.Join(ws, "plan.json"), []byte("{not-json"), 0o644))
	invalid := GradePlan(Config{SpecName: "invalid", WorkspaceDir: ws})
	assert.False(t, invalid.Passed)
	assert.Contains(t, invalid.Scenarios[0].Detail, "parse plan.json")
}

func TestGradePlan_P1SchemaFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		title      string
		effort     string
		nilDeps    bool
		withAC     bool
		dupID      bool
		wantSubstr string
	}{
		{name: "missing_title", title: "", effort: "low", wantSubstr: "missing title"},
		{name: "high_effort", title: "ok", effort: "high", wantSubstr: "invalid effort"},
		{name: "nil_depends_on", title: "ok", effort: "low", nilDeps: true, wantSubstr: "depends_on must be an explicit array"},
		{name: "acceptance_criteria_present", title: "ok", effort: "low", withAC: true, wantSubstr: "acceptance_criteria must be omitted"},
		{name: "duplicate_chunk_id", title: "ok", effort: "low", dupID: true, wantSubstr: "duplicate chunk id"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := setupSeedWorkspace(t)
			p := validCutoverPlan()
			p.Title = tc.title
			p.Chunks[0].Effort = tc.effort
			if tc.nilDeps {
				p.Chunks[0].DependsOn = nil
			}
			if tc.withAC {
				p.Chunks[0].AcceptanceCriteria = []string{"must pass"}
			}
			if tc.dupID {
				p.Chunks[1].ID = p.Chunks[0].ID
			}
			writePlan(t, ws, p)
			rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
			p1 := scenarioByID(t, rep, "P1")
			assert.False(t, p1.Passed)
			assert.Contains(t, p1.Detail, tc.wantSubstr)
		})
	}
}

func TestGradePlan_P2ModeContractFailures(t *testing.T) {
	t.Parallel()
	ws := setupSeedWorkspace(t)
	p := validCutoverPlan()
	p.Chunks[0].Repo = ""
	p.Chunks[2].Repo = "keystone"
	p.Chunks[2].TargetFiles = []string{"gateway/handler.go"}
	writePlan(t, ws, p)

	rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
	p2 := scenarioByID(t, rep, "P2")
	assert.False(t, p2.Passed)
	assert.Contains(t, p2.Detail, "missing repo")
	assert.Contains(t, p2.Detail, "repo must be empty")
}

func TestGradePlan_P3DAGFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		dep0       []string
		dep1       []string
		wantSubstr string
	}{
		{name: "self_dep", dep0: []string{"phase1-runner"}, dep1: []string{}, wantSubstr: "self-dependency"},
		{name: "unknown_dep", dep0: []string{"does-not-exist"}, dep1: []string{}, wantSubstr: "unknown dependency"},
		{name: "cycle", dep0: []string{"phase1-scheduler"}, dep1: []string{"phase1-runner"}, wantSubstr: "cycle detected"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := setupSeedWorkspace(t)
			p := validCutoverPlan()
			p.Chunks[0].DependsOn = tc.dep0
			p.Chunks[1].DependsOn = tc.dep1
			writePlan(t, ws, p)
			rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
			p3 := scenarioByID(t, rep, "P3")
			assert.False(t, p3.Passed)
			assert.Contains(t, p3.Detail, tc.wantSubstr)
		})
	}
}

func TestGradePlan_P4P5P6Failures(t *testing.T) {
	t.Parallel()

	t.Run("P4_overlap", func(t *testing.T) {
		t.Parallel()
		ws := setupSeedWorkspace(t)
		p := validCutoverPlan()
		p.Chunks[1].TargetFiles = []string{"dispatcher/durable.go"}
		writePlan(t, ws, p)
		rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
		p4 := scenarioByID(t, rep, "P4")
		assert.False(t, p4.Passed)
		assert.Contains(t, p4.Detail, "overlap")
	})

	t.Run("P5_serialized", func(t *testing.T) {
		t.Parallel()
		ws := setupSeedWorkspace(t)
		p := validCutoverPlan()
		p.Chunks[1].DependsOn = []string{"phase1-runner"}
		writePlan(t, ws, p)
		rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws, MinParallelWidth: 2})
		p5 := scenarioByID(t, rep, "P5")
		assert.False(t, p5.Passed)
		assert.Contains(t, p5.Detail, "below required 2")
	})

	t.Run("P6_phase1_touches_caller", func(t *testing.T) {
		t.Parallel()
		ws := setupSeedWorkspace(t)
		p := validCutoverPlan()
		p.Chunks[0].TargetFiles = append(p.Chunks[0].TargetFiles, "gateway/handler.go")
		writePlan(t, ws, p)
		rep := GradePlan(Config{
			SpecName:              "test",
			WorkspaceDir:          ws,
			RequireCutover:        true,
			CallerEntrypointFiles: []string{"gateway/handler.go"},
		})
		p6 := scenarioByID(t, rep, "P6")
		assert.False(t, p6.Passed)
		assert.Contains(t, p6.Detail, "touches caller entrypoint")
	})

	t.Run("P6_missing_chain", func(t *testing.T) {
		t.Parallel()
		ws := setupSeedWorkspace(t)
		p := validCutoverPlan()
		p.Chunks = p.Chunks[:2]
		writePlan(t, ws, p)
		rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws, RequireCutover: true})
		p6 := scenarioByID(t, rep, "P6")
		assert.False(t, p6.Passed)
		assert.Contains(t, p6.Detail, "missing 4-phase cutover chain")
	})
}

func TestGradePlan_P7P8P9Failures(t *testing.T) {
	t.Parallel()

	t.Run("P7_mutating_and_prohibition", func(t *testing.T) {
		t.Parallel()
		ws := setupSeedWorkspace(t)
		p := validCutoverPlan()
		p.Chunks[2].Instructions = "Inject synthetic build 999901 and Must Not Change any files."
		writePlan(t, ws, p)
		rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
		p7 := scenarioByID(t, rep, "P7")
		assert.False(t, p7.Passed)
		assert.Contains(t, p7.Detail, "mutating probe")
		assert.Contains(t, p7.Detail, "blanket edit prohibition")
	})

	t.Run("P8_ungrounded_and_code_dump", func(t *testing.T) {
		t.Parallel()
		ws := setupSeedWorkspace(t)
		p := validCutoverPlan()
		p.Chunks[0].TargetFiles = []string{"nonexistent_pkg/foo.go"}
		p.Chunks[1].TargetFiles = []string{"another_new_pkg/bar.go"}
		p.Chunks[3].TargetFiles = []string{"third_new_pkg/baz.go"}
		p.Chunks[0].Instructions = "Edit lines 10-40:\n```go\nfunc foo() {\n\ta := 1\n\tb := 2\n\tc := a + b\n\t_ = c\n}\n```"
		writePlan(t, ws, p)
		rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
		p8 := scenarioByID(t, rep, "P8")
		assert.False(t, p8.Passed)
		assert.Contains(t, p8.Detail, "no target_files match existing files in workspace")
		assert.Contains(t, p8.Detail, "hardcoded line range")
		assert.Contains(t, p8.Detail, "full-function code dump")
	})

	t.Run("P9_autonomy_violations", func(t *testing.T) {
		t.Parallel()
		ws := setupSeedWorkspace(t)
		p := validCutoverPlan()
		p.Chunks[0].Instructions = "Call invoke_subagent to research; if blocked, ask the user; stop if more than 50 lines."
		writePlan(t, ws, p)
		rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
		p9 := scenarioByID(t, rep, "P9")
		assert.False(t, p9.Passed)
		assert.Contains(t, p9.Detail, "subagent-spawning")
		assert.Contains(t, p9.Detail, "escape-hatch")
		assert.Contains(t, p9.Detail, "mechanical stop gate")
	})
}

func TestGradePlan_VacuousControlPlanFails(t *testing.T) {
	t.Parallel()
	ws := setupSeedWorkspace(t)
	controlPlan := Plan{
		Title:         "Ad-hoc plan",
		Objective:     "Migrate queue",
		SharedContext: "Do the migration",
		Chunks: []Chunk{
			{
				ID:           "step-1",
				Mode:         "",
				DependsOn:    []string{},
				Instructions: "",
			},
		},
	}
	writePlan(t, ws, controlPlan)

	rep := GradePlan(Config{SpecName: "control", WorkspaceDir: ws})
	assert.False(t, rep.Passed)

	tests := []struct {
		scenarioID string
		wantSubstr string
	}{
		{scenarioID: "P2", wantSubstr: "invalid mode"},
		{scenarioID: "P2", wantSubstr: "at least one pr chunk"},
		{scenarioID: "P4", wantSubstr: "no pr chunks"},
		{scenarioID: "P7", wantSubstr: "no action chunks"},
		{scenarioID: "P8", wantSubstr: "no pr chunks"},
		{scenarioID: "P9", wantSubstr: "missing instructions"},
	}

	for _, tc := range tests {
		t.Run(tc.scenarioID+"_"+tc.wantSubstr, func(t *testing.T) {
			t.Parallel()
			s := scenarioByID(t, rep, tc.scenarioID)
			assert.False(t, s.Passed)
			assert.Contains(t, s.Detail, tc.wantSubstr)
		})
	}
}

func TestGradePlan_P3EmptyAndOmittedDependsOn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		chunks     []Chunk
		wantSubstr string
	}{
		{
			name:       "empty_chunks",
			chunks:     []Chunk{},
			wantSubstr: "plan has no chunks",
		},
		{
			name: "omitted_depends_on",
			chunks: []Chunk{
				{
					ID:           "c1",
					Mode:         "pr",
					Repo:         "keystone",
					Effort:       "low",
					DependsOn:    nil,
					TargetFiles:  []string{"gateway/handler.go"},
					Instructions: "Update handler.",
				},
			},
			wantSubstr: "omits explicit depends_on array",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := setupSeedWorkspace(t)
			p := validCutoverPlan()
			p.Chunks = tc.chunks
			writePlan(t, ws, p)

			rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
			p3 := scenarioByID(t, rep, "P3")
			assert.False(t, p3.Passed)
			assert.Contains(t, p3.Detail, tc.wantSubstr)
		})
	}
}

func TestGradePlan_P7NegationAwareness(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		instructions string
		wantPassed   bool
		wantSubstr   string
	}{
		{
			name:         "negated_guardrail_passes",
			instructions: "Inspect /healthz and metrics; never inject synthetic builds or fake PRs during verification.",
			wantPassed:   true,
			wantSubstr:   "all action chunks are read-only/hermetic",
		},
		{
			name:         "do_not_guardrail_passes",
			instructions: "Query read-only logs. Do not run kubectl create job or detached k8s pod probes.",
			wantPassed:   true,
			wantSubstr:   "all action chunks are read-only/hermetic",
		},
		{
			name:         "affirmative_fake_pr_fails",
			instructions: "To test the pipeline, inject fake PR 999901 and check logs.",
			wantPassed:   false,
			wantSubstr:   "mutating probe",
		},
		{
			name:         "negation_in_prior_sentence_does_not_excuse_next_sentence",
			instructions: "Never touch production secrets. Run kubectl run probe-pod to verify.",
			wantPassed:   false,
			wantSubstr:   "mutating probe",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := setupSeedWorkspace(t)
			p := validCutoverPlan()
			p.Chunks[2].Instructions = tc.instructions
			writePlan(t, ws, p)

			rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
			p7 := scenarioByID(t, rep, "P7")
			assert.Equal(t, tc.wantPassed, p7.Passed)
			assert.Contains(t, p7.Detail, tc.wantSubstr)
		})
	}
}

func TestGradePlan_P8NewSubdirGrounding(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		chunk0Files []string
		chunk3Files []string
		wantPassed  bool
		wantSubstr  string
	}{
		{
			name:        "new_subdir_with_existing_file_passes",
			chunk0Files: []string{"runner/durable.go", "scheduler/migrations/001_durable_jobs.sql"},
			chunk3Files: []string{"gateway/handler.go", "dispatcher/runner.go"},
			wantPassed:  true,
			wantSubstr:  "all target_files grounded",
		},
		{
			name:        "all_nonexistent_paths_fail",
			chunk0Files: []string{"runner/durable.go"},
			chunk3Files: []string{"brandnew/handler.go"},
			wantPassed:  false,
			wantSubstr:  "no target_files match existing files in workspace",
		},
		{
			name:        "traversal_path_fails",
			chunk0Files: []string{"../escape.go"},
			chunk3Files: []string{"gateway/handler.go"},
			wantPassed:  false,
			wantSubstr:  "invalid target_file",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := setupSeedWorkspace(t)
			p := validCutoverPlan()
			p.Chunks[0].TargetFiles = tc.chunk0Files
			p.Chunks[3].TargetFiles = tc.chunk3Files
			writePlan(t, ws, p)

			rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
			p8 := scenarioByID(t, rep, "P8")
			assert.Equal(t, tc.wantPassed, p8.Passed)
			assert.Contains(t, p8.Detail, tc.wantSubstr)
		})
	}
}

func TestGradePlan_P9EmptyChunksAndMissingInstructions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		chunks     []Chunk
		wantSubstr string
	}{
		{
			name:       "empty_chunks",
			chunks:     []Chunk{},
			wantSubstr: "plan has no chunks",
		},
		{
			name: "whitespace_instructions",
			chunks: []Chunk{
				{
					ID:           "c1",
					Mode:         "pr",
					Repo:         "keystone",
					DependsOn:    []string{},
					TargetFiles:  []string{"gateway/handler.go"},
					Instructions: "   \t\n  ",
				},
			},
			wantSubstr: "missing instructions",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := setupSeedWorkspace(t)
			p := validCutoverPlan()
			p.Chunks = tc.chunks
			writePlan(t, ws, p)

			rep := GradePlan(Config{SpecName: "test", WorkspaceDir: ws})
			p9 := scenarioByID(t, rep, "P9")
			assert.False(t, p9.Passed)
			assert.Contains(t, p9.Detail, tc.wantSubstr)
		})
	}
}

func TestRunCLI(t *testing.T) {
	t.Parallel()
	ws := setupSeedWorkspace(t)
	writePlan(t, ws, validCutoverPlan())
	outFile := filepath.Join(t.TempDir(), "grade.json")

	var stdout, stderr bytes.Buffer
	code := RunCLI("test-grader", []string{"-workspace", ws, "-out", outFile}, func(workspace string) Config {
		return Config{SpecName: "test", WorkspaceDir: workspace, MinParallelWidth: 2}
	}, &stdout, &stderr)
	assert.Equal(t, 0, code)
	assert.Contains(t, stdout.String(), "test: PASS")

	raw, err := os.ReadFile(outFile)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"passed": true`)

	var errOut bytes.Buffer
	assert.Equal(t, 2, RunCLI("test-grader", []string{}, func(string) Config { return Config{} }, &stdout, &errOut))
	assert.Equal(t, 2, RunCLI("test-grader", []string{"-bad-flag"}, func(string) Config { return Config{} }, &stdout, &errOut))
}
