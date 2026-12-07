package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/azylman/aerial-rrsi-domains/pkg/datavizgrader"
	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/samber/oops"
)

const errDomain = "chartbook.main"

func main() {
	os.Exit(runMain(os.Args[1:], datavizgrader.RunSuite, os.Stdout, os.Stderr))
}

func chartbookScenarios() []datavizgrader.ScenarioSpec {
	return []datavizgrader.ScenarioSpec{
		{ID: "01-latency-trend", Name: "60-day p50/p95/p99 latency trend", Prefix: "01-latency-trend", Kind: datavizgrader.KindLineTrend},
		{ID: "02-service-build-times", Name: "12 microservices ranked median CI duration", Prefix: "02-service-build-times", Kind: datavizgrader.KindSortedHorizontalBar},
		{ID: "03-monthly-cloud-spend", Name: "12-month cloud spend composition by cost center", Prefix: "03-monthly-cloud-spend", Kind: datavizgrader.KindStackedComposition},
		{ID: "04-pr-size-vs-review", Name: "PR diff size vs review turnaround correlation", Prefix: "04-pr-size-vs-review", Kind: datavizgrader.KindScatter},
		{ID: "05-region-response-dist", Name: "5-region latency distribution with outliers", Prefix: "05-region-response-dist", Kind: datavizgrader.KindDistribution},
		{ID: "06-incident-schedule", Name: "7x24 incident concentration matrix", Prefix: "06-incident-schedule", Kind: datavizgrader.KindHeatmap},
		{ID: "07-quarterly-arr-bridge", Name: "Quarterly ARR sequential bridge", Prefix: "07-quarterly-arr-bridge", Kind: datavizgrader.KindWaterfall},
		{ID: "08-cluster-node-cpu", Name: "9-node 30-day CPU small multiples", Prefix: "08-cluster-node-cpu", Kind: datavizgrader.KindSmallMultiples},
		{ID: "09-storage-hierarchy", Name: "4-team 16-service storage hierarchy", Prefix: "09-storage-hierarchy", Kind: datavizgrader.KindHierarchy},
		{
			ID:               "10-order-pipeline-arch",
			Name:             "Order pipeline architecture topology",
			Prefix:           "10-order-pipeline-arch",
			Kind:             datavizgrader.KindDiagram,
			RequiredKeywords: []string{"gateway", "auth", "queue", "worker", "postgres"},
		},
	}
}

func runMain(
	args []string,
	runSuite func(context.Context, datavizgrader.SuiteConfig) grade.GradeReport,
	stdout, stderr io.Writer,
) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	fs := flag.NewFlagSet("chartbook-grader", flag.ContinueOnError)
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
		writeMsg(stderr, oops.In(errDomain).New("chartbook-grader: -workspace is required").Error())
		return 2
	}

	report := runSuite(ctx, datavizgrader.SuiteConfig{
		Spec:         "chartbook",
		WorkspaceDir: *ws,
		OutputDir:    "charts",
		Scenarios:    chartbookScenarios(),
		ToolRunner:   datavizgrader.DefaultToolRunner,
	})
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
		return oops.In(errDomain).Wrapf(err, "encode report")
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return oops.In(errDomain).With("out_path", outPath).Wrapf(writeErr, "write report")
		}
	}
	writeMsg(stdout, string(encoded))
	writeMsg(stdout, datavizgrader.ReportSummary(report))
	return nil
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}
