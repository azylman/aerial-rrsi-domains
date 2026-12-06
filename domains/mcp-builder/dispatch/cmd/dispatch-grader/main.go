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

	"github.com/azylman/aerial-rrsi-domains/domains/mcp-builder/dispatch/grader"
	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

func main() {
	os.Exit(runMain(os.Args[1:], os.Stdout, os.Stderr))
}

func runMain(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	fs := flag.NewFlagSet("dispatch-grader", flag.ContinueOnError)
	fs.SetOutput(stderr)

	ws := fs.String("workspace", "", "Path to Dispatch workspace directory")
	outPath := fs.String("out", "", "Optional file path for JSON report output")
	_ = fs.String("database-url", "", "Unused; accepted for eval-launcher CLI compatibility")
	_ = fs.String("advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")

	if err := fs.Parse(args); err != nil {
		writeMsg(stderr, err.Error())
		return 2
	}
	if *ws == "" {
		writeMsg(stderr, errors.New("dispatch-grader: -workspace is required").Error())
		return 2
	}

	report := grader.RunSuite(ctx, grader.SuiteConfig{WorkspaceDir: *ws})
	if err := emitReport(report, *outPath, stdout); err != nil {
		writeMsg(stderr, err.Error())
		return 1
	}
	if !report.Passed {
		return 1
	}
	return 0
}

func emitReport(report grade.GradeReport, outPath string, stdout io.Writer) error {
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("dispatch-grader: encode report: %w", err)
	}
	if outPath != "" {
		if err := os.WriteFile(outPath, append(encoded, '\n'), 0o600); err != nil {
			return fmt.Errorf("dispatch-grader: write report %s: %w", outPath, err)
		}
	}
	writeMsg(stdout, string(encoded))
	return nil
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}
