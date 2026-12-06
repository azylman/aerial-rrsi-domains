package gograder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// CoverageStats summarizes statement coverage parsed from a Go coverprofile.
type CoverageStats struct {
	TotalStatements   int
	CoveredStatements int
	PkgStats          map[string][2]int // pkg -> [covered, total]
}

// TotalPct returns the overall statement coverage percentage.
func (c CoverageStats) TotalPct() float64 {
	if c.TotalStatements == 0 {
		return 0
	}
	return float64(c.CoveredStatements) * 100.0 / float64(c.TotalStatements)
}

// RunRaceTests executes `go test -race -count=1 -v ./...` in workspaceDir and verifies at least one test ran.
func RunRaceTests(ctx context.Context, goBin, workspaceDir string) (bool, string) {
	if goBin == "" {
		goBin = "go"
	}
	cmd := exec.CommandContext(ctx, goBin, "test", "-race", "-count=1", "-v", "./...")
	cmd.Dir = workspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("go test -race failed: %v: %s", err, tailOutput(string(out), 600))
	}
	runCount := strings.Count(string(out), "=== RUN")
	if runCount == 0 {
		return false, "go test -race exited 0 but executed 0 tests"
	}
	return true, fmt.Sprintf("go test -race passed (%d tests executed)", runCount)
}

// RunCoverageProfile executes `go test -count=1 -coverprofile=... ./...` in workspaceDir and parses the profile.
func RunCoverageProfile(ctx context.Context, goBin, workspaceDir, modPath string) (CoverageStats, error) {
	if goBin == "" {
		goBin = "go"
	}
	tmpDir, err := os.MkdirTemp("", "gograder-cov-")
	if err != nil {
		return CoverageStats{}, fmt.Errorf("create temp cover dir: %w", err)
	}
	defer func() {
		if rmErr := os.RemoveAll(tmpDir); rmErr != nil {
			_ = rmErr
		}
	}()

	covFile := filepath.Join(tmpDir, "cover.out")
	cmd := exec.CommandContext(ctx, goBin, "test", "-count=1", "-coverprofile="+covFile, "./...")
	cmd.Dir = workspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return CoverageStats{}, fmt.Errorf("go test -coverprofile failed: %w: %s", err, tailOutput(string(out), 600))
	}
	data, err := os.ReadFile(covFile)
	if err != nil {
		return CoverageStats{}, fmt.Errorf("read coverprofile: %w", err)
	}
	return ParseCoverProfile(string(data), modPath)
}

// ParseCoverProfile parses a Go coverprofile string, excluding pkg/pgtest/ statements.
func ParseCoverProfile(content, modPath string) (CoverageStats, error) {
	stats := CoverageStats{PkgStats: make(map[string][2]int)}
	pgtestPrefix := modPath + "/pkg/pgtest/"
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		filePart, _, _ := strings.Cut(fields[0], ":")
		if modPath != "" && strings.HasPrefix(filePart, pgtestPrefix) {
			continue
		}
		stmts, err := strconv.Atoi(fields[1])
		if err != nil {
			return CoverageStats{}, fmt.Errorf("parse statement count in %q: %w", line, err)
		}
		count, err := strconv.Atoi(fields[2])
		if err != nil {
			return CoverageStats{}, fmt.Errorf("parse hit count in %q: %w", line, err)
		}
		pkg := filePart
		if idx := strings.LastIndex(filePart, "/"); idx > 0 {
			pkg = filePart[:idx]
		}
		stats.TotalStatements += stmts
		cur := stats.PkgStats[pkg]
		cur[1] += stmts
		if count > 0 {
			stats.CoveredStatements += stmts
			cur[0] += stmts
		}
		stats.PkgStats[pkg] = cur
	}
	if stats.TotalStatements == 0 {
		return CoverageStats{}, errors.New("coverprofile contained 0 non-pgtest statements")
	}
	return stats, nil
}

// EvaluateCoverage verifies total statement coverage >= totalFloor and every internal/* package >= pkgFloor.
func EvaluateCoverage(stats CoverageStats, modPath string, totalFloor, pkgFloor float64) (bool, string) {
	var issues []string
	totalPct := stats.TotalPct()
	if totalPct < totalFloor {
		issues = append(issues, fmt.Sprintf("total statement coverage %.1f%% < %.1f%%", totalPct, totalFloor))
	}

	internalPrefix := modPath + "/internal/"
	pkgs := make([]string, 0, len(stats.PkgStats))
	for pkg := range stats.PkgStats {
		if strings.HasPrefix(pkg, internalPrefix) {
			pkgs = append(pkgs, pkg)
		}
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		counts := stats.PkgStats[pkg]
		pct := 0.0
		if counts[1] > 0 {
			pct = float64(counts[0]) * 100.0 / float64(counts[1])
		}
		if pct < pkgFloor {
			shortPkg := strings.TrimPrefix(pkg, modPath+"/")
			issues = append(issues, fmt.Sprintf("%s coverage %.1f%% < %.1f%%", shortPkg, pct, pkgFloor))
		}
	}
	if len(pkgs) == 0 {
		issues = append(issues, "no internal/* packages found in coverage profile")
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, fmt.Sprintf("total coverage %.1f%% (%d/%d statements); %d internal/* package(s) >= %.0f%%",
		totalPct, stats.CoveredStatements, stats.TotalStatements, len(pkgs), pkgFloor)
}

func tailOutput(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxChars {
		return s
	}
	return s[len(s)-maxChars:]
}
