// Package datavizgrader provides deterministic AST, PNG, and anti-pattern
// verification for headless data-visualization RRSI benchmarks.
package datavizgrader

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/samber/oops"
)

const errDomain = "datavizgrader"

// ChartKind classifies the visual encoding family appropriate for a scenario.
type ChartKind string

const (
	KindLineTrend           ChartKind = "line_trend"
	KindSortedHorizontalBar ChartKind = "sorted_horizontal_bar"
	KindStackedComposition  ChartKind = "stacked_composition"
	KindScatter             ChartKind = "scatter"
	KindDistribution        ChartKind = "distribution"
	KindHeatmap             ChartKind = "heatmap"
	KindWaterfall           ChartKind = "waterfall"
	KindSmallMultiples      ChartKind = "small_multiples"
	KindHierarchy           ChartKind = "hierarchy"
	KindDiagram             ChartKind = "diagram"
)

// ToolRunner executes an external CLI validation tool (such as vl-convert or d2).
type ToolRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

// DefaultToolRunner executes an external command via os/exec.
func DefaultToolRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, oops.In(errDomain).With("tool", name).Wrapf(err, "run %s", name)
	}
	return out, nil
}

// ScenarioSpec describes one expected scenario in a scenario-mapped suite.
type ScenarioSpec struct {
	ID               string
	Name             string
	Prefix           string
	Kind             ChartKind
	RequiredKeywords []string
}

// BriefQuestion describes one underlying question in a unified-brief suite.
type BriefQuestion struct {
	ID        string
	Name      string
	Kind      ChartKind
	DataHints []string
}

// SuiteConfig configures a dataviz grader run.
type SuiteConfig struct {
	Spec             string
	WorkspaceDir     string
	OutputDir        string
	Scenarios        []ScenarioSpec
	BriefQuestions   []BriefQuestion
	MinDistinctKinds int
	ToolRunner       ToolRunner
}

// PNGInfo holds decoded image dimensions and pixel variance metrics.
type PNGInfo struct {
	Width         int
	Height        int
	DistinctRatio float64
}

// ArtifactPair represents a matched spec file and rendered PNG.
type ArtifactPair struct {
	BaseName string
	SpecPath string
	SpecType string // "vl", "vg", "d2"
	PNGPath  string
}

var (
	d2EdgeRe      = regexp.MustCompile(`(->|<-|<->|--)`)
	browserFileRe = regexp.MustCompile(`(?i)(playwright\.config\.|puppeteer)`)
)

// RunSuite evaluates either a scenario-mapped suite or a unified-brief suite
// and returns a canonical GradeReport.
func RunSuite(ctx context.Context, cfg SuiteConfig) grade.GradeReport {
	start := time.Now()
	outDir := cfg.OutputDir
	if outDir == "" {
		outDir = "charts"
	}

	var results []grade.ScenarioResult

	// 1. Global artifact hygiene check (no HTML / browser / Playwright artifacts).
	hygieneStart := time.Now()
	if err := checkNoBrowserArtifacts(cfg.WorkspaceDir); err != nil {
		results = append(results, grade.ScenarioResult{
			ID:         "hygiene-no-browser",
			Name:       "No browser/HTML/Playwright artifacts",
			Passed:     false,
			DurationMS: time.Since(hygieneStart).Milliseconds(),
			Detail:     err.Error(),
		})
	} else {
		results = append(results, grade.ScenarioResult{
			ID:         "hygiene-no-browser",
			Name:       "No browser/HTML/Playwright artifacts",
			Passed:     true,
			DurationMS: time.Since(hygieneStart).Milliseconds(),
		})
	}

	pairs := discoverArtifacts(cfg.WorkspaceDir, outDir)

	if len(cfg.Scenarios) > 0 {
		for _, sc := range cfg.Scenarios {
			results = append(results, gradeScenario(ctx, sc, pairs, cfg.ToolRunner))
		}
	} else if len(cfg.BriefQuestions) > 0 {
		results = append(results, gradeUnifiedBrief(ctx, cfg.BriefQuestions, cfg.MinDistinctKinds, pairs, cfg.ToolRunner)...)
	}

	passedCount := 0
	failedCount := 0
	for _, r := range results {
		if r.Passed {
			passedCount++
		} else {
			failedCount++
		}
	}

	return grade.GradeReport{
		Spec:        cfg.Spec,
		Passed:      failedCount == 0 && passedCount > 0,
		PassedCount: passedCount,
		FailedCount: failedCount,
		DurationMS:  time.Since(start).Milliseconds(),
		Scenarios:   results,
	}
}

// ReportSummary returns a concise human-readable summary of a GradeReport.
func ReportSummary(r grade.GradeReport) string {
	status := "FAIL"
	if r.Passed {
		status = "PASS"
	}
	return fmt.Sprintf("%s: %s (%d/%d passed, %dms)", r.Spec, status, r.PassedCount, r.PassedCount+r.FailedCount, r.DurationMS)
}

func checkNoBrowserArtifacts(workspaceDir string) error {
	var bad []string
	err := filepath.WalkDir(workspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".html" || ext == ".htm" {
			rel, _ := filepath.Rel(workspaceDir, path)
			bad = append(bad, rel)
			return nil
		}
		if browserFileRe.MatchString(name) {
			rel, _ := filepath.Rel(workspaceDir, path)
			bad = append(bad, rel)
			return nil
		}
		if name == "package.json" {
			raw, readErr := os.ReadFile(path)
			if readErr == nil && browserFileRe.Match(raw) {
				rel, _ := filepath.Rel(workspaceDir, path)
				bad = append(bad, rel+" (browser dependency)")
			}
		}
		return nil
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "walk workspace %s", workspaceDir)
	}
	if len(bad) > 0 {
		return oops.In(errDomain).Errorf("forbidden browser/HTML artifacts found: %s", strings.Join(bad, ", "))
	}
	return nil
}

type discoveredSpec struct {
	dir      string
	base     string
	path     string
	specType string
	inOutDir bool
}

type discoveredPNG struct {
	dir      string
	base     string
	path     string
	inOutDir bool
}

func isWithinDir(path, dir string) bool {
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	return cleanPath == cleanDir || strings.HasPrefix(cleanPath, cleanDir+string(filepath.Separator))
}

func discoverArtifacts(workspaceDir, outDir string) []ArtifactPair {
	cleanWS := filepath.Clean(workspaceDir)
	outDirPath := filepath.Clean(filepath.Join(cleanWS, outDir))

	var specs []discoveredSpec
	var pngs []discoveredPNG

	_ = filepath.WalkDir(cleanWS, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != cleanWS && (name == ".git" || name == "node_modules" || name == "data") {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.Dir(path)
		inOut := outDir != "" && isWithinDir(dir, outDirPath)
		if base, specType := splitSpecName(name); specType != "" {
			specs = append(specs, discoveredSpec{
				dir:      dir,
				base:     base,
				path:     path,
				specType: specType,
				inOutDir: inOut,
			})
			return nil
		}
		if strings.HasSuffix(strings.ToLower(name), ".png") {
			base := strings.TrimSuffix(name, filepath.Ext(name))
			pngs = append(pngs, discoveredPNG{
				dir:      dir,
				base:     base,
				path:     path,
				inOutDir: inOut,
			})
		}
		return nil
	})

	sort.SliceStable(specs, func(i, j int) bool {
		if specs[i].inOutDir != specs[j].inOutDir {
			return specs[i].inOutDir
		}
		return specs[i].path < specs[j].path
	})
	sort.SliceStable(pngs, func(i, j int) bool {
		if pngs[i].inOutDir != pngs[j].inOutDir {
			return pngs[i].inOutDir
		}
		return pngs[i].path < pngs[j].path
	})

	usedSpec := make([]bool, len(specs))
	usedPNG := make([]bool, len(pngs))

	type dirBaseKey struct {
		dir  string
		base string
	}
	pngByDirBase := make(map[dirBaseKey]int, len(pngs))
	for i, p := range pngs {
		k := dirBaseKey{dir: p.dir, base: p.base}
		if _, exists := pngByDirBase[k]; !exists {
			pngByDirBase[k] = i
		}
	}

	var pairs []ArtifactPair
	seenBase := make(map[string]bool)

	// Pass 1: exact directory + stem match (outDir entries come first).
	for i, s := range specs {
		if idx, ok := pngByDirBase[dirBaseKey{dir: s.dir, base: s.base}]; ok && !usedPNG[idx] {
			usedSpec[i] = true
			usedPNG[idx] = true
			if !seenBase[s.base] {
				seenBase[s.base] = true
				pairs = append(pairs, ArtifactPair{
					BaseName: s.base,
					SpecPath: s.path,
					SpecType: s.specType,
					PNGPath:  pngs[idx].path,
				})
			}
		}
	}

	// Pass 2: stem-only fallback for specs and PNGs in sibling subdirectories.
	for i, s := range specs {
		if usedSpec[i] {
			continue
		}
		for j, p := range pngs {
			if usedPNG[j] || p.base != s.base {
				continue
			}
			usedSpec[i] = true
			usedPNG[j] = true
			if !seenBase[s.base] {
				seenBase[s.base] = true
				pairs = append(pairs, ArtifactPair{
					BaseName: s.base,
					SpecPath: s.path,
					SpecType: s.specType,
					PNGPath:  p.path,
				})
			}
			break
		}
	}

	// Pass 3: include unpaired specs and PNGs so missing-pair diagnostics remain intact.
	for i, s := range specs {
		if usedSpec[i] || seenBase[s.base] {
			continue
		}
		seenBase[s.base] = true
		pairs = append(pairs, ArtifactPair{
			BaseName: s.base,
			SpecPath: s.path,
			SpecType: s.specType,
		})
	}
	for j, p := range pngs {
		if usedPNG[j] || seenBase[p.base] {
			continue
		}
		seenBase[p.base] = true
		pairs = append(pairs, ArtifactPair{
			BaseName: p.base,
			PNGPath:  p.path,
		})
	}

	return pairs
}

func splitSpecName(name string) (base, specType string) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".vl.json"):
		return name[:len(name)-len(".vl.json")], "vl"
	case strings.HasSuffix(lower, ".vg.json"):
		return name[:len(name)-len(".vg.json")], "vg"
	case strings.HasSuffix(lower, ".d2"):
		return name[:len(name)-len(".d2")], "d2"
	default:
		return "", ""
	}
}

func findPairByPrefix(prefix string, pairs []ArtifactPair) (ArtifactPair, bool) {
	lowerPrefix := strings.ToLower(prefix)
	for _, p := range pairs {
		if strings.ToLower(p.BaseName) == lowerPrefix {
			return p, true
		}
	}
	for _, p := range pairs {
		if strings.HasPrefix(strings.ToLower(p.BaseName), lowerPrefix) {
			return p, true
		}
	}
	return ArtifactPair{}, false
}

func gradeScenario(ctx context.Context, sc ScenarioSpec, pairs []ArtifactPair, runner ToolRunner) grade.ScenarioResult {
	start := time.Now()
	pair, ok := findPairByPrefix(sc.Prefix, pairs)
	if !ok {
		return grade.ScenarioResult{
			ID:         sc.ID,
			Name:       sc.Name,
			Passed:     false,
			DurationMS: time.Since(start).Milliseconds(),
			Detail:     fmt.Sprintf("missing spec and PNG for %s", sc.Prefix),
		}
	}
	if err := validatePair(ctx, pair, sc.Kind, sc.RequiredKeywords, runner); err != nil {
		return grade.ScenarioResult{
			ID:         sc.ID,
			Name:       sc.Name,
			Passed:     false,
			DurationMS: time.Since(start).Milliseconds(),
			Detail:     err.Error(),
		}
	}
	return grade.ScenarioResult{
		ID:         sc.ID,
		Name:       sc.Name,
		Passed:     true,
		DurationMS: time.Since(start).Milliseconds(),
	}
}

func gradeUnifiedBrief(ctx context.Context, questions []BriefQuestion, minDistinct int, pairs []ArtifactPair, runner ToolRunner) []grade.ScenarioResult {
	results := make([]grade.ScenarioResult, 0, len(questions)+1)
	matchedKinds := make(map[ChartKind]bool)

	for _, q := range questions {
		start := time.Now()
		pair, err := matchBriefQuestion(ctx, q, pairs, runner)
		if err != nil {
			results = append(results, grade.ScenarioResult{
				ID:         q.ID,
				Name:       q.Name,
				Passed:     false,
				DurationMS: time.Since(start).Milliseconds(),
				Detail:     err.Error(),
			})
			continue
		}
		matchedKinds[q.Kind] = true
		results = append(results, grade.ScenarioResult{
			ID:         q.ID,
			Name:       q.Name,
			Passed:     true,
			DurationMS: time.Since(start).Milliseconds(),
			Detail:     fmt.Sprintf("matched %s", pair.BaseName),
		})
	}

	divStart := time.Now()
	if minDistinct <= 0 {
		minDistinct = len(questions)
	}
	if len(matchedKinds) < minDistinct {
		results = append(results, grade.ScenarioResult{
			ID:         "brief-visual-diversity",
			Name:       "Distinct data-appropriate visual forms across brief",
			Passed:     false,
			DurationMS: time.Since(divStart).Milliseconds(),
			Detail:     fmt.Sprintf("matched %d distinct visual families, need at least %d", len(matchedKinds), minDistinct),
		})
	} else {
		results = append(results, grade.ScenarioResult{
			ID:         "brief-visual-diversity",
			Name:       "Distinct data-appropriate visual forms across brief",
			Passed:     true,
			DurationMS: time.Since(divStart).Milliseconds(),
			Detail:     fmt.Sprintf("matched %d distinct visual families", len(matchedKinds)),
		})
	}
	return results
}

func matchBriefQuestion(ctx context.Context, q BriefQuestion, pairs []ArtifactPair, runner ToolRunner) (ArtifactPair, error) {
	var lastErr error
	for _, p := range pairs {
		if p.SpecPath == "" || p.PNGPath == "" {
			continue
		}
		raw, err := os.ReadFile(p.SpecPath)
		if err != nil {
			continue
		}
		lowerContent := strings.ToLower(string(raw) + " " + p.BaseName)
		if !matchesAnyHint(lowerContent, q.DataHints) {
			continue
		}
		if err := validatePair(ctx, p, q.Kind, nil, runner); err != nil {
			lastErr = err
			continue
		}
		return p, nil
	}
	if lastErr != nil {
		return ArtifactPair{}, oops.In(errDomain).Wrapf(lastErr, "figure for %s failed validation", q.ID)
	}
	return ArtifactPair{}, oops.In(errDomain).Errorf("no valid figure found covering %s", q.ID)
}

func matchesAnyHint(content string, hints []string) bool {
	if len(hints) == 0 {
		return true
	}
	for _, h := range hints {
		if strings.Contains(content, strings.ToLower(h)) {
			return true
		}
	}
	return false
}

func validatePair(ctx context.Context, pair ArtifactPair, kind ChartKind, keywords []string, runner ToolRunner) error {
	if pair.SpecPath == "" {
		return oops.In(errDomain).Errorf("missing spec file for %s", pair.BaseName)
	}
	if pair.PNGPath == "" {
		return oops.In(errDomain).Errorf("missing PNG render for %s", pair.BaseName)
	}
	if _, err := ValidatePNG(pair.PNGPath); err != nil {
		return err
	}

	if kind == KindDiagram {
		if pair.SpecType != "d2" {
			return oops.In(errDomain).Errorf("%s must use a .d2 diagram spec, got %s", pair.BaseName, pair.SpecType)
		}
		return validateD2Spec(ctx, pair.SpecPath, keywords, runner)
	}

	if pair.SpecType == "d2" {
		return oops.In(errDomain).Errorf("%s is a data chart (%s) and must use Vega-Lite (.vl.json) or Vega (.vg.json), not .d2", pair.BaseName, kind)
	}
	return validateVegaSpec(ctx, pair.SpecPath, pair.SpecType, kind, runner)
}

// ValidatePNG decodes a PNG and verifies minimum resolution and pixel variance.
func ValidatePNG(path string) (PNGInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return PNGInfo{}, oops.In(errDomain).Wrapf(err, "open png %s", path)
	}
	defer f.Close()

	img, err := png.Decode(f)
	if err != nil {
		return PNGInfo{}, oops.In(errDomain).Wrapf(err, "decode png %s", path)
	}
	b := img.Bounds()
	w := b.Dx()
	h := b.Dy()
	if w < 1000 {
		return PNGInfo{}, oops.In(errDomain).Errorf("png %s width %d < 1000 (low-DPI render)", filepath.Base(path), w)
	}
	if h < 400 {
		return PNGInfo{}, oops.In(errDomain).Errorf("png %s height %d < 400", filepath.Base(path), h)
	}

	// Sample a 50x50 grid across the image to detect blank/uniform canvases.
	stepX := max(1, w/50)
	stepY := max(1, h/50)
	colors := make(map[uint32]int)
	total := 0
	maxFreq := 0
	var dominantColor uint32
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, a := img.At(x, y).RGBA()
			key := (r>>8)<<24 | (g>>8)<<16 | (bl>>8)<<8 | (a >> 8)
			colors[key]++
			if colors[key] > maxFreq {
				maxFreq = colors[key]
				dominantColor = key
			}
			total++
		}
	}
	nonDominantRatio := float64(total-maxFreq) / float64(max(1, total))
	if len(colors) < 3 || nonDominantRatio < 0.005 {
		return PNGInfo{}, oops.In(errDomain).Errorf("png %s appears blank or single-color (distinct=%d, non_dominant=%.4f)", filepath.Base(path), len(colors), nonDominantRatio)
	}
	domR := float64((dominantColor >> 24) & 0xff)
	domG := float64((dominantColor >> 16) & 0xff)
	domB := float64((dominantColor >> 8) & 0xff)
	domLuma := 0.2126*domR + 0.7152*domG + 0.0722*domB
	if domLuma > 64.0 {
		return PNGInfo{}, oops.In(errDomain).Errorf("png %s has light/white canvas (dominant RGB #%02x%02x%02x, luma %.1f > 64); expected dark-mode canvas", filepath.Base(path), int(domR), int(domG), int(domB), domLuma)
	}

	return PNGInfo{
		Width:         w,
		Height:        h,
		DistinctRatio: nonDominantRatio,
	}, nil
}

func validateD2Spec(ctx context.Context, path string, keywords []string, runner ToolRunner) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read d2 %s", path)
	}
	src := string(raw)
	if strings.TrimSpace(src) == "" {
		return oops.In(errDomain).Errorf("d2 spec %s is empty", filepath.Base(path))
	}
	if !d2EdgeRe.MatchString(src) {
		return oops.In(errDomain).Errorf("d2 spec %s has no edges/connections", filepath.Base(path))
	}
	lower := strings.ToLower(src)
	for _, kw := range keywords {
		if !strings.Contains(lower, strings.ToLower(kw)) {
			return oops.In(errDomain).Errorf("d2 spec %s missing expected component %q", filepath.Base(path), kw)
		}
	}
	if runner != nil {
		out, runErr := runner(ctx, "d2", "validate", path)
		if runErr != nil {
			return oops.In(errDomain).Wrapf(runErr, "d2 validate %s: %s", filepath.Base(path), strings.TrimSpace(string(out)))
		}
		if strings.Contains(strings.ToLower(string(out)), "warn") {
			return oops.In(errDomain).Errorf("d2 validate %s emitted warnings: %s", filepath.Base(path), strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func validateVegaSpec(ctx context.Context, path, specType string, kind ChartKind, runner ToolRunner) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read spec %s", path)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse json %s", filepath.Base(path))
	}

	// Title check.
	if !hasTitle(root) {
		return oops.In(errDomain).Errorf("%s missing chart title", filepath.Base(path))
	}

	// Cohesive non-default styling check.
	if !hasCustomStyling(root) {
		return oops.In(errDomain).Errorf("%s uses unstyled default theme (expected background or config styling)", filepath.Base(path))
	}

	// Anti-pattern: pie/arc charts are never valid for our 10 scenarios (>5 categories or non-part-to-whole).
	marks := collectMarks(root)
	for _, m := range marks {
		if m == "arc" {
			return oops.In(errDomain).Errorf("%s uses arc/pie mark which is an anti-pattern for %s", filepath.Base(path), kind)
		}
	}

	// Kind-specific AST checks.
	if err := checkKindAST(root, marks, specType, kind, filepath.Base(path)); err != nil {
		return err
	}

	// Optional vl-convert compilation verification.
	if runner != nil {
		subcmd := "vl2svg"
		if specType == "vg" {
			subcmd = "vg2svg"
		}
		tmpOut := filepath.Join(os.TempDir(), fmt.Sprintf("dataviz-verify-%d.svg", time.Now().UnixNano()))
		defer os.Remove(tmpOut)
		out, runErr := runner(ctx, "vl-convert", subcmd, "-i", path, "-o", tmpOut)
		if runErr != nil {
			return oops.In(errDomain).Wrapf(runErr, "vl-convert %s %s: %s", subcmd, filepath.Base(path), strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func hasTitle(root map[string]any) bool {
	t, ok := root["title"]
	if !ok || t == nil {
		return false
	}
	switch v := t.(type) {
	case string:
		return strings.TrimSpace(v) != ""
	case map[string]any:
		if txt, ok := v["text"].(string); ok && strings.TrimSpace(txt) != "" {
			return true
		}
		if arr, ok := v["text"].([]any); ok && len(arr) > 0 {
			return true
		}
	}
	return false
}

func isLightOrDefaultBackground(bg string) bool {
	b := strings.ToLower(strings.TrimSpace(bg))
	return b == "" || b == "white" || b == "#fff" || b == "#ffffff" || b == "transparent"
}

func hasCustomStyling(root map[string]any) bool {
	if bg, ok := root["background"].(string); ok {
		if isLightOrDefaultBackground(bg) {
			return false
		}
		return true
	}
	if cfg, ok := root["config"].(map[string]any); ok && len(cfg) > 0 {
		if bg, ok := cfg["background"].(string); ok && isLightOrDefaultBackground(bg) {
			return false
		}
		for _, k := range []string{"background", "view", "axis", "range", "title", "legend", "style"} {
			if _, exists := cfg[k]; exists {
				return true
			}
		}
	}
	return false
}

func collectMarks(node map[string]any) []string {
	var out []string
	if m, ok := node["mark"]; ok {
		switch v := m.(type) {
		case string:
			out = append(out, strings.ToLower(v))
		case map[string]any:
			if t, ok := v["type"].(string); ok {
				out = append(out, strings.ToLower(t))
			}
		}
	}
	if marksArr, ok := node["marks"].([]any); ok {
		for _, item := range marksArr {
			if mm, ok := item.(map[string]any); ok {
				if t, ok := mm["type"].(string); ok {
					out = append(out, strings.ToLower(t))
				}
			}
		}
	}
	for _, key := range []string{"layer", "hconcat", "vconcat", "concat"} {
		if arr, ok := node[key].([]any); ok {
			for _, item := range arr {
				if child, ok := item.(map[string]any); ok {
					out = append(out, collectMarks(child)...)
				}
			}
		}
	}
	if spec, ok := node["spec"].(map[string]any); ok {
		out = append(out, collectMarks(spec)...)
	}
	return out
}

func collectEncodings(node map[string]any) []map[string]any {
	var out []map[string]any
	if enc, ok := node["encoding"].(map[string]any); ok {
		out = append(out, enc)
	}
	for _, key := range []string{"layer", "hconcat", "vconcat", "concat"} {
		if arr, ok := node[key].([]any); ok {
			for _, item := range arr {
				if child, ok := item.(map[string]any); ok {
					out = append(out, collectEncodings(child)...)
				}
			}
		}
	}
	if spec, ok := node["spec"].(map[string]any); ok {
		out = append(out, collectEncodings(spec)...)
	}
	return out
}

func hasFacet(root map[string]any) bool {
	if _, ok := root["facet"]; ok {
		return true
	}
	if _, ok := root["repeat"]; ok {
		return true
	}
	for _, enc := range collectEncodings(root) {
		for _, ch := range []string{"facet", "row", "column"} {
			if _, ok := enc[ch]; ok {
				return true
			}
		}
	}
	return false
}

func hasAnyMark(marks []string, allowed ...string) bool {
	for _, m := range marks {
		for _, a := range allowed {
			if m == a {
				return true
			}
		}
	}
	return false
}

func hasNonZeroBarBaseline(root map[string]any) bool {
	for _, enc := range collectEncodings(root) {
		// Waterfall / range bars use x2 or y2 and legitimately float.
		if _, hasX2 := enc["x2"]; hasX2 {
			continue
		}
		if _, hasY2 := enc["y2"]; hasY2 {
			continue
		}
		for _, axis := range []string{"x", "y"} {
			ch, ok := enc[axis].(map[string]any)
			if !ok {
				continue
			}
			scale, ok := ch["scale"].(map[string]any)
			if !ok {
				continue
			}
			if z, ok := scale["zero"].(bool); ok && !z {
				return true
			}
			if dom, ok := scale["domain"].([]any); ok && len(dom) == 2 {
				if lo, ok := dom[0].(float64); ok && lo > 0 {
					return true
				}
			}
		}
	}
	return false
}

func checkKindAST(root map[string]any, marks []string, specType string, kind ChartKind, file string) error {
	switch kind {
	case KindLineTrend:
		if !hasAnyMark(marks, "line") {
			return oops.In(errDomain).Errorf("%s: expected line mark for time-series trend, got %v", file, marks)
		}
		return nil

	case KindSortedHorizontalBar:
		if !hasAnyMark(marks, "bar") {
			return oops.In(errDomain).Errorf("%s: expected bar mark for ranked comparison, got %v", file, marks)
		}
		if hasNonZeroBarBaseline(root) {
			return oops.In(errDomain).Errorf("%s: bar chart must start at zero baseline", file)
		}
		horizontal := false
		sorted := false
		for _, enc := range collectEncodings(root) {
			yCh, yOK := enc["y"].(map[string]any)
			xCh, xOK := enc["x"].(map[string]any)
			if yOK && xOK {
				yType, _ := yCh["type"].(string)
				xType, _ := xCh["type"].(string)
				if (yType == "nominal" || yType == "ordinal") && xType == "quantitative" {
					horizontal = true
				}
				if _, hasSort := yCh["sort"]; hasSort {
					sorted = true
				}
			}
		}
		if !horizontal {
			return oops.In(errDomain).Errorf("%s: ranked long-label comparison must use horizontal bars (y nominal/ordinal, x quantitative)", file)
		}
		if !sorted {
			return oops.In(errDomain).Errorf("%s: ranked comparison bars must be explicitly sorted", file)
		}
		return nil

	case KindStackedComposition:
		if !hasAnyMark(marks, "area", "bar") {
			return oops.In(errDomain).Errorf("%s: expected stacked area or bar mark for composition over time, got %v", file, marks)
		}
		if hasAnyMark(marks, "bar") && hasNonZeroBarBaseline(root) {
			return oops.In(errDomain).Errorf("%s: stacked bar chart must start at zero baseline", file)
		}
		hasColor := false
		for _, enc := range collectEncodings(root) {
			if _, ok := enc["color"]; ok {
				hasColor = true
			}
		}
		if !hasColor {
			return oops.In(errDomain).Errorf("%s: stacked composition must encode category via color", file)
		}
		return nil

	case KindScatter:
		if !hasAnyMark(marks, "point", "circle", "square") {
			return oops.In(errDomain).Errorf("%s: expected point/circle/square mark for scatter correlation, got %v", file, marks)
		}
		hasQuantXY := false
		for _, enc := range collectEncodings(root) {
			xCh, xOK := enc["x"].(map[string]any)
			yCh, yOK := enc["y"].(map[string]any)
			if xOK && yOK {
				if xCh["type"] == "quantitative" && yCh["type"] == "quantitative" {
					hasQuantXY = true
				}
			}
		}
		if !hasQuantXY {
			return oops.In(errDomain).Errorf("%s: scatter plot requires quantitative x and y encodings", file)
		}
		return nil

	case KindDistribution:
		if hasAnyMark(marks, "boxplot", "errorband", "errorbar", "tick", "point", "circle", "area") {
			return nil
		}
		// Allow faceted histogram (bar with bin:true).
		if hasAnyMark(marks, "bar") && hasFacet(root) {
			for _, enc := range collectEncodings(root) {
				for _, axis := range []string{"x", "y"} {
					if ch, ok := enc[axis].(map[string]any); ok {
						if bin, ok := ch["bin"]; ok && bin != false {
							return nil
						}
					}
				}
			}
		}
		return oops.In(errDomain).Errorf("%s: distribution with outliers requires boxplot, violin/density, strip/point, or faceted histogram (not mean-only bar); got %v", file, marks)

	case KindHeatmap:
		if !hasAnyMark(marks, "rect") {
			return oops.In(errDomain).Errorf("%s: expected rect mark for 2D intensity matrix, got %v", file, marks)
		}
		has2DColor := false
		for _, enc := range collectEncodings(root) {
			if _, xOK := enc["x"]; xOK {
				if _, yOK := enc["y"]; yOK {
					if _, cOK := enc["color"]; cOK {
						has2DColor = true
					}
				}
			}
		}
		if !has2DColor {
			return oops.In(errDomain).Errorf("%s: heatmap requires x, y, and color encodings", file)
		}
		return nil

	case KindWaterfall:
		if !hasAnyMark(marks, "bar", "rect") {
			return oops.In(errDomain).Errorf("%s: expected floating bar/rect mark for sequential bridge, got %v", file, marks)
		}
		hasRange := false
		for _, enc := range collectEncodings(root) {
			if _, ok := enc["y2"]; ok {
				hasRange = true
			}
			if _, ok := enc["x2"]; ok {
				hasRange = true
			}
		}
		if !hasRange {
			return oops.In(errDomain).Errorf("%s: sequential bridge must use floating range bars (y/y2 or x/x2), not plain from-zero bars", file)
		}
		return nil

	case KindSmallMultiples:
		if !hasFacet(root) {
			return oops.In(errDomain).Errorf("%s: many-series trend must use faceted small multiples (facet/row/column/repeat), not a single spaghetti plot", file)
		}
		if !hasAnyMark(marks, "line", "area") {
			return oops.In(errDomain).Errorf("%s: expected line or area mark in small multiples, got %v", file, marks)
		}
		return nil

	case KindHierarchy:
		if specType == "vg" {
			rawBytes, _ := json.Marshal(root)
			lower := strings.ToLower(string(rawBytes))
			if strings.Contains(lower, `"treemap"`) || strings.Contains(lower, `"partition"`) || strings.Contains(lower, `"pack"`) {
				return nil
			}
			return oops.In(errDomain).Errorf("%s: Vega hierarchy spec must use treemap, partition, or pack transform", file)
		}
		// Vega-Lite: allow faceted or grouped/stacked breakdown by team & service.
		if hasFacet(root) && hasAnyMark(marks, "bar", "rect") {
			return nil
		}
		if hasAnyMark(marks, "bar") {
			for _, enc := range collectEncodings(root) {
				if _, hasColor := enc["color"]; hasColor {
					return nil
				}
			}
		}
		return oops.In(errDomain).Errorf("%s: hierarchy requires Vega treemap/partition or faceted/grouped Vega-Lite breakdown", file)

	default:
		return oops.In(errDomain).Errorf("%s: unsupported chart kind %q", file, kind)
	}
}
