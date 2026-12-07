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

const errDomain = "fieldbook.main"

func main() {
	os.Exit(runMain(os.Args[1:], datavizgrader.RunSuite, os.Stdout, os.Stderr))
}

func fieldbookQuestions() []datavizgrader.BriefQuestion {
	return []datavizgrader.BriefQuestion{
		{
			ID:        "brief-deploy-incident-cadence",
			Name:      "Weekly deploy and incident cadence trend",
			Kind:      datavizgrader.KindLineTrend,
			DataHints: []string{"weekly_deploys_incidents", "deploy", "deploys"},
		},
		{
			ID:        "brief-oncall-concentration",
			Name:      "Day-of-week by hour-of-day alert concentration",
			Kind:      datavizgrader.KindHeatmap,
			DataHints: []string{"reliability_grid", "alert_count", "hour"},
		},
		{
			ID:        "brief-error-budget-bridge",
			Name:      "Quarterly error budget delta bridge",
			Kind:      datavizgrader.KindWaterfall,
			DataHints: []string{"error_budget_bridge", "budget", "delta_minutes"},
		},
		{
			ID:        "brief-regional-memory",
			Name:      "8-region 30-day memory utilization small multiples",
			Kind:      datavizgrader.KindSmallMultiples,
			DataHints: []string{"region_memory_timeseries", "memory_pct", "region"},
		},
		{
			ID:        "brief-webhook-delivery-flow",
			Name:      "Outbound webhook delivery pipeline topology",
			Kind:      datavizgrader.KindDiagram,
			DataHints: []string{"webhook", "dispatcher", "dead", "retry", "signing"},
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

	fs := flag.NewFlagSet("fieldbook-grader", flag.ContinueOnError)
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
		writeMsg(stderr, oops.In(errDomain).New("fieldbook-grader: -workspace is required").Error())
		return 2
	}

	report := runSuite(ctx, datavizgrader.SuiteConfig{
		Spec:             "fieldbook",
		WorkspaceDir:     *ws,
		OutputDir:        "charts",
		BriefQuestions:   fieldbookQuestions(),
		MinDistinctKinds: 5,
		ToolRunner:       datavizgrader.DefaultToolRunner,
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
