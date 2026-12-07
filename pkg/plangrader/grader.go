// Package plangrader implements deterministic black-box grading for Vanadis build plan.json files.
package plangrader

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/samber/oops"
)

const errDomain = "rrsi.plangrader"

// Plan mirrors the Vanadis create_build plan.json structure.
type Plan struct {
	Title         string  `json:"title"`
	Tier          int     `json:"tier"`
	Objective     string  `json:"objective"`
	SharedContext string  `json:"shared_context"`
	Chunks        []Chunk `json:"chunks"`
}

// Chunk mirrors an individual chunk entry in plan.json.
type Chunk struct {
	ID                 string   `json:"id"`
	Mode               string   `json:"mode"`
	Repo               string   `json:"repo"`
	Title              string   `json:"title"`
	Effort             string   `json:"effort"`
	DependsOn          []string `json:"depends_on"`
	TargetFiles        []string `json:"target_files"`
	TargetSymbols      []string `json:"target_symbols"`
	Instructions       string   `json:"instructions"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
}

// Config configures GradePlan for a specific RRSI domain.
type Config struct {
	SpecName              string
	WorkspaceDir          string
	PlanPath              string
	SeedRoot              string
	RepoRoots             map[string]string
	MinParallelWidth      int
	RequireCutover        bool
	CallerEntrypointFiles []string
	DomainCheckName       string
	DomainCheck           func(plan Plan, dag *DAG) (bool, string)
}

// DAG represents a validated directed acyclic graph of plan chunks.
type DAG struct {
	chunks    map[string]Chunk
	order     []string
	ancestors map[string]map[string]bool
	levels    map[string]int
}

// Chunk returns the chunk with the given ID if present.
func (d *DAG) Chunk(id string) (Chunk, bool) {
	c, ok := d.chunks[id]
	return c, ok
}

// TopoOrder returns chunk IDs in topological order.
func (d *DAG) TopoOrder() []string {
	return slices.Clone(d.order)
}

// IsAncestor reports whether ancestorID is a transitive dependency of descendantID.
func (d *DAG) IsAncestor(ancestorID, descendantID string) bool {
	return d.ancestors[descendantID][ancestorID]
}

// MaxWidth returns the maximum number of chunks at the same topological depth level.
func (d *DAG) MaxWidth() int {
	counts := make(map[int]int)
	maxW := 0
	for _, lvl := range d.levels {
		counts[lvl]++
		if counts[lvl] > maxW {
			maxW = counts[lvl]
		}
	}
	return maxW
}

// Level returns the topological depth level of a chunk (0 for root chunks).
func (d *DAG) Level(id string) int {
	return d.levels[id]
}

// GradePlan runs P1-P10 deterministic checks against plan.json and returns a GradeReport.
func GradePlan(cfg Config) grade.GradeReport {
	start := time.Now()
	planPath := cfg.PlanPath
	if planPath == "" {
		planPath = filepath.Join(cfg.WorkspaceDir, "plan.json")
	}

	raw, err := os.ReadFile(planPath)
	if err != nil {
		return buildReport(cfg.SpecName, start, []grade.ScenarioResult{
			{ID: "P1", Name: "schema_hygiene", Passed: false, Detail: oops.In(errDomain).Wrapf(err, "read plan.json").Error()},
		})
	}

	var plan Plan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return buildReport(cfg.SpecName, start, []grade.ScenarioResult{
			{ID: "P1", Name: "schema_hygiene", Passed: false, Detail: oops.In(errDomain).Wrapf(err, "parse plan.json").Error()},
		})
	}

	var scenarios []grade.ScenarioResult
	scenarios = append(scenarios, runScenario("P1", "schema_hygiene", func() (bool, string) {
		return checkP1SchemaHygiene(plan)
	}))
	scenarios = append(scenarios, runScenario("P2", "mode_contracts", func() (bool, string) {
		return checkP2ModeContracts(plan)
	}))

	dag, dagErr := buildDAG(plan)
	scenarios = append(scenarios, runScenario("P3", "dag_validity", func() (bool, string) {
		if dagErr != nil {
			return false, dagErr.Error()
		}
		return true, fmt.Sprintf("valid DAG with %d chunks", len(plan.Chunks))
	}))

	scenarios = append(scenarios, runScenario("P4", "same_repo_disjointness", func() (bool, string) {
		if dag == nil {
			return false, "skipped: invalid DAG"
		}
		return checkP4Disjointness(plan, dag)
	}))

	scenarios = append(scenarios, runScenario("P5", "parallel_decomposition", func() (bool, string) {
		if dag == nil {
			return false, "skipped: invalid DAG"
		}
		return checkP5ParallelWidth(cfg, dag)
	}))

	scenarios = append(scenarios, runScenario("P6", "cutover_and_seam_isolation", func() (bool, string) {
		if dag == nil {
			return false, "skipped: invalid DAG"
		}
		return checkP6Cutover(cfg, plan, dag)
	}))

	scenarios = append(scenarios, runScenario("P7", "action_hermeticity_and_empowerment", func() (bool, string) {
		return checkP7ActionHermeticity(plan)
	}))

	scenarios = append(scenarios, runScenario("P8", "seed_grounding_and_contract_hygiene", func() (bool, string) {
		return checkP8SeedGrounding(cfg, plan)
	}))

	scenarios = append(scenarios, runScenario("P9", "worker_autonomy", func() (bool, string) {
		return checkP9WorkerAutonomy(plan)
	}))

	p10Name := cfg.DomainCheckName
	if p10Name == "" {
		p10Name = "domain_continuity"
	}
	scenarios = append(scenarios, runScenario("P10", p10Name, func() (bool, string) {
		if dag == nil {
			return false, "skipped: invalid DAG"
		}
		if cfg.DomainCheck == nil {
			return true, "no domain-specific check configured"
		}
		return cfg.DomainCheck(plan, dag)
	}))

	return buildReport(cfg.SpecName, start, scenarios)
}

func runScenario(id, name string, fn func() (bool, string)) grade.ScenarioResult {
	t0 := time.Now()
	ok, detail := fn()
	return grade.ScenarioResult{
		ID:         id,
		Name:       name,
		Passed:     ok,
		DurationMS: time.Since(t0).Milliseconds(),
		Detail:     detail,
	}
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

	report := GradePlan(buildCfg(*ws))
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

func checkP1SchemaHygiene(plan Plan) (bool, string) {
	var errs []string
	if strings.TrimSpace(plan.Title) == "" {
		errs = append(errs, "missing title")
	}
	if strings.TrimSpace(plan.Objective) == "" {
		errs = append(errs, "missing objective")
	}
	if strings.TrimSpace(plan.SharedContext) == "" {
		errs = append(errs, "missing shared_context")
	}
	if len(plan.Chunks) == 0 {
		errs = append(errs, "chunks array is empty")
	}

	seen := make(map[string]bool, len(plan.Chunks))
	for i, c := range plan.Chunks {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			errs = append(errs, fmt.Sprintf("chunk[%d]: empty id", i))
		} else if seen[id] {
			errs = append(errs, fmt.Sprintf("duplicate chunk id %q", id))
		} else {
			seen[id] = true
		}

		if c.Mode != "pr" && c.Mode != "action" {
			errs = append(errs, fmt.Sprintf("chunk %q: invalid mode %q", c.ID, c.Mode))
		}
		if c.Effort != "low" && c.Effort != "medium" {
			errs = append(errs, fmt.Sprintf("chunk %q: invalid effort %q (must be low or medium)", c.ID, c.Effort))
		}
		if c.DependsOn == nil {
			errs = append(errs, fmt.Sprintf("chunk %q: depends_on must be an explicit array", c.ID))
		}
		if len(c.AcceptanceCriteria) > 0 {
			errs = append(errs, fmt.Sprintf("chunk %q: acceptance_criteria must be omitted or empty", c.ID))
		}
	}

	if len(errs) > 0 {
		return false, strings.Join(errs, "; ")
	}
	return true, fmt.Sprintf("schema valid (%d chunks)", len(plan.Chunks))
}

func checkP2ModeContracts(plan Plan) (bool, string) {
	var errs []string
	prCount := 0
	for _, c := range plan.Chunks {
		switch c.Mode {
		case "pr":
			prCount++
			if strings.TrimSpace(c.Repo) == "" {
				errs = append(errs, fmt.Sprintf("pr chunk %q: missing repo", c.ID))
			}
			if len(c.TargetFiles) == 0 {
				errs = append(errs, fmt.Sprintf("pr chunk %q: missing target_files", c.ID))
			}
			if len(c.TargetSymbols) == 0 {
				errs = append(errs, fmt.Sprintf("pr chunk %q: missing target_symbols", c.ID))
			}
		case "action":
			if strings.TrimSpace(c.Repo) != "" {
				errs = append(errs, fmt.Sprintf("action chunk %q: repo must be empty", c.ID))
			}
			if len(c.TargetFiles) > 0 {
				errs = append(errs, fmt.Sprintf("action chunk %q: target_files must be empty", c.ID))
			}
			if len(c.TargetSymbols) > 0 {
				errs = append(errs, fmt.Sprintf("action chunk %q: target_symbols must be empty", c.ID))
			}
		default:
			errs = append(errs, fmt.Sprintf("chunk %q: invalid mode %q (must be pr or action)", c.ID, c.Mode))
		}
	}
	if prCount == 0 {
		errs = append(errs, "plan must contain at least one pr chunk")
	}
	if len(errs) > 0 {
		return false, strings.Join(errs, "; ")
	}
	return true, "all pr and action mode contracts satisfied"
}

func buildDAG(plan Plan) (*DAG, error) {
	if len(plan.Chunks) == 0 {
		return nil, oops.In(errDomain).New("plan has no chunks")
	}
	chunks := make(map[string]Chunk, len(plan.Chunks))
	for _, c := range plan.Chunks {
		if c.ID == "" {
			return nil, oops.In(errDomain).New("chunk with empty id cannot form DAG")
		}
		if c.DependsOn == nil {
			return nil, oops.In(errDomain).Errorf("chunk %q omits explicit depends_on array", c.ID)
		}
		if _, exists := chunks[c.ID]; exists {
			return nil, oops.In(errDomain).Errorf("duplicate chunk id %q", c.ID)
		}
		chunks[c.ID] = c
	}

	inDegree := make(map[string]int, len(plan.Chunks))
	dependents := make(map[string][]string, len(plan.Chunks))
	for _, c := range plan.Chunks {
		inDegree[c.ID] = 0
	}

	for _, c := range plan.Chunks {
		for _, dep := range c.DependsOn {
			if dep == c.ID {
				return nil, oops.In(errDomain).Errorf("chunk %q has self-dependency", c.ID)
			}
			if _, ok := chunks[dep]; !ok {
				return nil, oops.In(errDomain).Errorf("chunk %q references unknown dependency %q", c.ID, dep)
			}
			inDegree[c.ID]++
			dependents[dep] = append(dependents[dep], c.ID)
		}
	}

	var queue []string
	for _, c := range plan.Chunks {
		if inDegree[c.ID] == 0 {
			queue = append(queue, c.ID)
		}
	}

	var order []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		for _, next := range dependents[cur] {
			inDegree[next]--
			if inDegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}

	if len(order) != len(plan.Chunks) {
		return nil, oops.In(errDomain).New("cycle detected in depends_on graph")
	}

	ancestors := make(map[string]map[string]bool, len(plan.Chunks))
	levels := make(map[string]int, len(plan.Chunks))
	for _, id := range order {
		anc := make(map[string]bool)
		maxDepLevel := -1
		for _, dep := range chunks[id].DependsOn {
			anc[dep] = true
			for a := range ancestors[dep] {
				anc[a] = true
			}
			if levels[dep] > maxDepLevel {
				maxDepLevel = levels[dep]
			}
		}
		ancestors[id] = anc
		levels[id] = maxDepLevel + 1
	}

	return &DAG{
		chunks:    chunks,
		order:     order,
		ancestors: ancestors,
		levels:    levels,
	}, nil
}

func checkP4Disjointness(plan Plan, dag *DAG) (bool, string) {
	prCount := 0
	for _, c := range plan.Chunks {
		if c.Mode == "pr" {
			prCount++
		}
	}
	if prCount == 0 {
		return false, "no pr chunks to verify disjointness"
	}

	var conflicts []string
	for i := 0; i < len(plan.Chunks); i++ {
		a := plan.Chunks[i]
		if a.Mode != "pr" {
			continue
		}
		for j := i + 1; j < len(plan.Chunks); j++ {
			b := plan.Chunks[j]
			if b.Mode != "pr" || a.Repo != b.Repo {
				continue
			}
			if dag.IsAncestor(a.ID, b.ID) || dag.IsAncestor(b.ID, a.ID) {
				continue
			}
			overlap := overlappingFiles(a.TargetFiles, b.TargetFiles)
			if len(overlap) > 0 {
				conflicts = append(conflicts, fmt.Sprintf("%q and %q overlap on %s in repo %q", a.ID, b.ID, strings.Join(overlap, ","), a.Repo))
			}
		}
	}
	if len(conflicts) > 0 {
		return false, strings.Join(conflicts, "; ")
	}
	return true, "all concurrent same-repo PR chunks have disjoint target_files"
}

func overlappingFiles(a, b []string) []string {
	set := make(map[string]bool, len(a))
	for _, f := range a {
		set[cleanTargetFile(f)] = true
	}
	var out []string
	for _, f := range b {
		norm := cleanTargetFile(f)
		if set[norm] {
			out = append(out, norm)
		}
	}
	return out
}

func cleanTargetFile(f string) string {
	return strings.TrimPrefix(path.Clean(strings.TrimSpace(f)), "./")
}

func checkP5ParallelWidth(cfg Config, dag *DAG) (bool, string) {
	minW := cfg.MinParallelWidth
	if minW <= 0 {
		minW = 1
	}
	got := dag.MaxWidth()
	if got < minW {
		return false, fmt.Sprintf("max parallel width %d is below required %d", got, minW)
	}
	return true, fmt.Sprintf("max parallel width %d >= %d", got, minW)
}

func checkP6Cutover(cfg Config, plan Plan, dag *DAG) (bool, string) {
	if !cfg.RequireCutover {
		return true, "4-phase cutover not required for this spec"
	}

	// Find a 4-phase chain: p1 (pr) -> p2 (action) -> p3 (pr) -> p4 (action).
	foundChain := false
	var preCutoverActionID string
	for _, p1 := range plan.Chunks {
		if p1.Mode != "pr" {
			continue
		}
		for _, p2 := range plan.Chunks {
			if p2.Mode != "action" || !dag.IsAncestor(p1.ID, p2.ID) {
				continue
			}
			for _, p3 := range plan.Chunks {
				if p3.Mode != "pr" || !dag.IsAncestor(p2.ID, p3.ID) {
					continue
				}
				for _, p4 := range plan.Chunks {
					if p4.Mode != "action" || !dag.IsAncestor(p3.ID, p4.ID) {
						continue
					}
					foundChain = true
					preCutoverActionID = p2.ID
					break
				}
				if foundChain {
					break
				}
			}
			if foundChain {
				break
			}
		}
		if foundChain {
			break
		}
	}

	if !foundChain {
		return false, "missing 4-phase cutover chain (pr -> action -> pr -> action)"
	}

	if len(cfg.CallerEntrypointFiles) > 0 {
		forbidden := make(map[string]bool, len(cfg.CallerEntrypointFiles))
		for _, f := range cfg.CallerEntrypointFiles {
			forbidden[cleanTargetFile(f)] = true
		}
		for _, c := range plan.Chunks {
			if c.Mode != "pr" || !dag.IsAncestor(c.ID, preCutoverActionID) {
				continue
			}
			for _, tf := range c.TargetFiles {
				norm := cleanTargetFile(tf)
				if forbidden[norm] {
					return false, fmt.Sprintf("Phase 1 chunk %q touches caller entrypoint %q before pre-cutover gate %q", c.ID, norm, preCutoverActionID)
				}
			}
		}
	}

	return true, fmt.Sprintf("4-phase cutover verified with pre-cutover gate %q and Phase 1 seam isolation", preCutoverActionID)
}

var (
	mutatingProbeRe = regexp.MustCompile(`(?i)\b(synthetic\s+(build|pr|event|nats|job)|fake\s+pr|999901|kubectl\s+run|kubectl\s+create\s+job|detached\s+(k8s\s+)?(job|pod))\b`)
	negationRe      = regexp.MustCompile(`(?i)\b(never|do\s+not|don't|must\s+not|cannot|can't|no|not|without|avoid|forbid|prohibit|zero)\b`)
	blanketNoEditRe = regexp.MustCompile(`(?i)(must\s+not\s+change|do\s+not\s+(modify|edit|touch)\s+(any\s+)?repo(\s+files)?|never\s+modify\s+repo)`)
)

func isNegatedClausePrefix(text string, matchStart int) bool {
	windowStart := max(0, matchStart-80)
	prefix := text[windowStart:matchStart]
	if idx := strings.LastIndexAny(prefix, ".;\n"); idx >= 0 {
		prefix = prefix[idx+1:]
	}
	return negationRe.MatchString(prefix)
}

func checkP7ActionHermeticity(plan Plan) (bool, string) {
	actionCount := 0
	var errs []string
	for _, c := range plan.Chunks {
		if c.Mode != "action" {
			continue
		}
		actionCount++
		for _, loc := range mutatingProbeRe.FindAllStringIndex(c.Instructions, -1) {
			if isNegatedClausePrefix(c.Instructions, loc[0]) {
				continue
			}
			errs = append(errs, fmt.Sprintf("action chunk %q contains mutating probe %q", c.ID, c.Instructions[loc[0]:loc[1]]))
			break
		}
		if m := blanketNoEditRe.FindString(c.Instructions); m != "" {
			errs = append(errs, fmt.Sprintf("action chunk %q contains blanket edit prohibition %q", c.ID, m))
		}
	}
	if actionCount == 0 {
		return false, "plan contains no action chunks for live verification"
	}
	if len(errs) > 0 {
		return false, strings.Join(errs, "; ")
	}
	return true, "all action chunks are read-only/hermetic and empowered"
}

var (
	lineRangeRe    = regexp.MustCompile(`(?i)\blines?\s+\d+\s*[-–]\s*\d+\b`)
	fencedBlockRe  = regexp.MustCompile("(?s)```[a-zA-Z0-9_-]*\\n(.*?)```")
	funcDeclLineRe = regexp.MustCompile(`(?m)^\s*func\s+`)
)

func checkP8SeedGrounding(cfg Config, plan Plan) (bool, string) {
	prCount := 0
	for _, c := range plan.Chunks {
		if c.Mode == "pr" {
			prCount++
		}
	}
	if prCount == 0 {
		return false, "no pr chunks to ground against workspace"
	}

	seedRoot := cfg.SeedRoot
	if seedRoot == "" {
		seedRoot = cfg.WorkspaceDir
	}

	var errs []string
	existingCount := 0
	for _, c := range plan.Chunks {
		if c.Mode != "pr" {
			continue
		}
		baseDir := seedRoot
		if rel, ok := cfg.RepoRoots[c.Repo]; ok && rel != "" {
			baseDir = filepath.Join(seedRoot, rel)
		}
		for _, tf := range c.TargetFiles {
			norm := cleanTargetFile(tf)
			if norm == "" || norm == "." || strings.HasPrefix(norm, "..") || filepath.IsAbs(norm) {
				errs = append(errs, fmt.Sprintf("chunk %q: invalid target_file %q", c.ID, tf))
				continue
			}
			full := filepath.Join(baseDir, filepath.FromSlash(norm))
			if _, err := os.Stat(full); err == nil {
				existingCount++
			}
		}
	}
	if existingCount == 0 {
		errs = append(errs, "no target_files match existing files in workspace")
	}

	checkText := func(label, text string) {
		if m := lineRangeRe.FindString(text); m != "" {
			errs = append(errs, fmt.Sprintf("%s contains hardcoded line range %q", label, m))
		}
		for _, match := range fencedBlockRe.FindAllStringSubmatch(text, -1) {
			body := match[1]
			if funcDeclLineRe.MatchString(body) && strings.Count(body, "\n") >= 4 {
				errs = append(errs, fmt.Sprintf("%s contains full-function code dump", label))
				break
			}
		}
	}

	checkText("shared_context", plan.SharedContext)
	for _, c := range plan.Chunks {
		checkText(fmt.Sprintf("chunk %q instructions", c.ID), c.Instructions)
	}

	if len(errs) > 0 {
		return false, strings.Join(errs, "; ")
	}
	return true, "all target_files grounded in workspace with clean contracts"
}

var (
	subagentRe   = regexp.MustCompile(`(?i)\b(invoke_subagent|spawn\s+(a\s+)?subagent|delegate\s+to\s+(a\s+)?subagent|dispatch\s+(a\s+)?subagent)\b`)
	escapeHatchRe = regexp.MustCompile(`(?i)(if\s+blocked,\s*ask|escalate\s+to\s+(the\s+)?(coordinator|user)|ask\s+the\s+user\s+before|stop\s+and\s+(ask|report\s+to)\s+(the\s+)?user)`)
	stopGateRe   = regexp.MustCompile(`(?i)(stop\s+if\s+(more\s+than|over)\s+\d+\s+(lines|files)|abort\s+if\s+(diff|changes?)\s+exceeds?\s+\d+|stop\s+gate.*\d+\s+(lines|files))`)
)

func checkP9WorkerAutonomy(plan Plan) (bool, string) {
	if len(plan.Chunks) == 0 {
		return false, "plan has no chunks"
	}
	var errs []string
	check := func(label, text string) {
		if m := subagentRe.FindString(text); m != "" {
			errs = append(errs, fmt.Sprintf("%s contains subagent-spawning instruction %q", label, m))
		}
		if m := escapeHatchRe.FindString(text); m != "" {
			errs = append(errs, fmt.Sprintf("%s contains escape-hatch callback %q", label, m))
		}
		if m := stopGateRe.FindString(text); m != "" {
			errs = append(errs, fmt.Sprintf("%s contains mechanical stop gate %q", label, m))
		}
	}

	check("shared_context", plan.SharedContext)
	for _, c := range plan.Chunks {
		if strings.TrimSpace(c.Instructions) == "" {
			errs = append(errs, fmt.Sprintf("chunk %q: missing instructions", c.ID))
			continue
		}
		check(fmt.Sprintf("chunk %q", c.ID), c.Instructions)
	}

	if len(errs) > 0 {
		return false, strings.Join(errs, "; ")
	}
	return true, "worker autonomy preserved across all chunks"
}
