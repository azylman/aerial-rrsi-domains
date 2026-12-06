package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/azylman/aerial-rrsi-domains/domains/technical-writing/meridian/grader"
	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

func main() {
	os.Exit(runMain(os.Args[1:], grader.RunSuite, os.Stdout, os.Stderr))
}

func runMain(
	args []string,
	runSuite func(context.Context, grader.SuiteConfig) grade.GradeReport,
	stdout, stderr io.Writer,
) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	fs := flag.NewFlagSet("meridian-grader", flag.ContinueOnError)
	fs.SetOutput(stderr)

	ws := fs.String("workspace", "", "Path to Meridian workspace directory")
	outPath := fs.String("out", "", "Optional file path for JSON report output")
	_ = fs.String("database-url", "", "Unused; accepted for eval-launcher CLI compatibility")
	_ = fs.String("advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")

	if err := fs.Parse(args); err != nil {
		writeMsg(stderr, err.Error())
		return 2
	}
	if *ws == "" {
		writeMsg(stderr, errors.New("meridian-grader: -workspace is required").Error())
		return 2
	}

	report := runSuite(ctx, grader.SuiteConfig{WorkspaceDir: *ws})
	if err := emitReport(stdout, report, *outPath); err != nil {
		writeMsg(stderr, err.Error())
		return 1
	}
	if !report.Passed {
		return 1
	}
	return 0
}

func emitReport(stdout io.Writer, report grade.GradeReport, outPath string) error {
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("meridian-grader: encode report: %w", err)
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return fmt.Errorf("meridian-grader: write report %s: %w", outPath, writeErr)
		}
	}
	writeMsg(stdout, string(encoded))
	writeMsg(stdout, grader.ReportSummary(report))
	return nil
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}
