package datavizgrader_test

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/datavizgrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTestPNG(t *testing.T, path string, w, h int, blank bool) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{R: 24, G: 24, B: 37, A: 255}
	fg1 := color.RGBA{R: 203, G: 166, B: 247, A: 255}
	fg2 := color.RGBA{R: 166, G: 227, B: 161, A: 255}
	for y := range h {
		for x := range w {
			c := bg
			if !blank {
				if x > w/4 && x < w/2 && y > h/4 && y < h/2 {
					c = fg1
				} else if x >= w/2 && x < 3*w/4 && y > h/3 && y < 2*h/3 {
					c = fg2
				}
			}
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, png.Encode(f, img))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func noopToolRunner(_ context.Context, _ string, _ ...string) ([]byte, error) {
	return []byte("ok"), nil
}

func TestValidatePNG(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	good := filepath.Join(dir, "good.png")
	writeTestPNG(t, good, 1200, 600, false)
	info, err := datavizgrader.ValidatePNG(good)
	require.NoError(t, err)
	assert.Equal(t, 1200, info.Width)
	assert.Equal(t, 600, info.Height)
	assert.Greater(t, info.DistinctRatio, 0.05)

	lowDPI := filepath.Join(dir, "low.png")
	writeTestPNG(t, lowDPI, 800, 500, false)
	_, err = datavizgrader.ValidatePNG(lowDPI)
	assert.ErrorContains(t, err, "width 800 < 1000")

	short := filepath.Join(dir, "short.png")
	writeTestPNG(t, short, 1200, 300, false)
	_, err = datavizgrader.ValidatePNG(short)
	assert.ErrorContains(t, err, "height 300 < 400")

	blank := filepath.Join(dir, "blank.png")
	writeTestPNG(t, blank, 1200, 600, true)
	_, err = datavizgrader.ValidatePNG(blank)
	assert.ErrorContains(t, err, "blank or single-color")

	light := filepath.Join(dir, "light.png")
	lightImg := image.NewRGBA(image.Rect(0, 0, 1200, 600))
	for y := range 600 {
		for x := range 1200 {
			c := color.RGBA{R: 255, G: 255, B: 255, A: 255}
			if x > 300 && x < 600 && y > 150 && y < 300 {
				c = color.RGBA{R: 30, G: 30, B: 46, A: 255}
			} else if x >= 600 && x < 900 && y > 200 && y < 400 {
				c = color.RGBA{R: 76, G: 120, B: 168, A: 255}
			}
			lightImg.SetRGBA(x, y, c)
		}
	}
	lf, err := os.Create(light)
	require.NoError(t, err)
	require.NoError(t, png.Encode(lf, lightImg))
	require.NoError(t, lf.Close())
	_, err = datavizgrader.ValidatePNG(light)
	assert.ErrorContains(t, err, "light/white canvas")

	corrupt := filepath.Join(dir, "corrupt.png")
	writeFile(t, corrupt, "not-a-png")
	_, err = datavizgrader.ValidatePNG(corrupt)
	assert.ErrorContains(t, err, "decode png")

	_, err = datavizgrader.ValidatePNG(filepath.Join(dir, "missing.png"))
	assert.ErrorContains(t, err, "open png")
}

func TestRunSuite_AllTenKindsPass(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	charts := filepath.Join(ws, "charts")
	require.NoError(t, os.MkdirAll(charts, 0o755))

	specs := map[string]string{
		"01-latency-trend.vl.json": `{
			"title": "Service Latency Trend",
			"background": "#181825",
			"mark": "line",
			"encoding": {"x": {"field": "date", "type": "temporal"}, "y": {"field": "ms", "type": "quantitative"}, "color": {"field": "pct", "type": "nominal"}}
		}`,
		"02-service-build-times.vl.json": `{
			"title": {"text": "Median CI Build Duration by Service"},
			"background": "#181825",
			"mark": "bar",
			"encoding": {"y": {"field": "service", "type": "nominal", "sort": "-x"}, "x": {"field": "seconds", "type": "quantitative"}}
		}`,
		"03-monthly-cloud-spend.vl.json": `{
			"title": "Monthly Cloud Spend by Cost Center",
			"background": "#181825",
			"mark": "area",
			"encoding": {"x": {"field": "month", "type": "temporal"}, "y": {"field": "usd", "type": "quantitative"}, "color": {"field": "center", "type": "nominal"}}
		}`,
		"04-pr-size-vs-review.vl.json": `{
			"title": "PR Diff Size vs Review Turnaround",
			"background": "#181825",
			"mark": "circle",
			"encoding": {"x": {"field": "lines", "type": "quantitative"}, "y": {"field": "hours", "type": "quantitative"}, "color": {"field": "repo", "type": "nominal"}}
		}`,
		"05-region-response-dist.vl.json": `{
			"title": "Regional Response Time Distribution",
			"background": "#181825",
			"mark": {"type": "boxplot"},
			"encoding": {"x": {"field": "region", "type": "nominal"}, "y": {"field": "ms", "type": "quantitative"}}
		}`,
		"06-incident-schedule.vl.json": `{
			"title": "Incident Volume by Day and Hour",
			"background": "#181825",
			"mark": "rect",
			"encoding": {"x": {"field": "hour", "type": "ordinal"}, "y": {"field": "day", "type": "ordinal"}, "color": {"field": "count", "type": "quantitative"}}
		}`,
		"07-quarterly-arr-bridge.vl.json": `{
			"title": "Quarterly ARR Bridge",
			"background": "#181825",
			"mark": "bar",
			"encoding": {"x": {"field": "step", "type": "nominal"}, "y": {"field": "start", "type": "quantitative"}, "y2": {"field": "end"}}
		}`,
		"08-cluster-node-cpu.vl.json": `{
			"title": "Cluster Node CPU Utilization",
			"background": "#181825",
			"mark": "line",
			"encoding": {"x": {"field": "day", "type": "temporal"}, "y": {"field": "cpu", "type": "quantitative"}, "facet": {"field": "node", "columns": 3}}
		}`,
		"09-storage-hierarchy.vg.json": `{
			"title": "Storage Footprint by Team and Service",
			"background": "#181825",
			"data": [{"name": "tree", "transform": [{"type": "treemap", "field": "gb"}]}],
			"marks": [{"type": "rect"}]
		}`,
		"10-order-pipeline-arch.d2": "gateway -> auth\ngateway -> queue -> worker -> postgres\nworker -> queue: retry\n",
	}

	for name, content := range specs {
		writeFile(t, filepath.Join(charts, name), content)
		base := name
		for _, ext := range []string{".vl.json", ".vg.json", ".d2"} {
			if len(base) > len(ext) && base[len(base)-len(ext):] == ext {
				base = base[:len(base)-len(ext)]
			}
		}
		writeTestPNG(t, filepath.Join(charts, base+".png"), 1200, 700, false)
	}

	report := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:         "chartbook",
		WorkspaceDir: ws,
		ToolRunner:   noopToolRunner,
		Scenarios: []datavizgrader.ScenarioSpec{
			{ID: "01", Name: "Latency trend", Prefix: "01-latency-trend", Kind: datavizgrader.KindLineTrend},
			{ID: "02", Name: "Build times", Prefix: "02-service-build-times", Kind: datavizgrader.KindSortedHorizontalBar},
			{ID: "03", Name: "Cloud spend", Prefix: "03-monthly-cloud-spend", Kind: datavizgrader.KindStackedComposition},
			{ID: "04", Name: "PR scatter", Prefix: "04-pr-size-vs-review", Kind: datavizgrader.KindScatter},
			{ID: "05", Name: "Region dist", Prefix: "05-region-response-dist", Kind: datavizgrader.KindDistribution},
			{ID: "06", Name: "Incident grid", Prefix: "06-incident-schedule", Kind: datavizgrader.KindHeatmap},
			{ID: "07", Name: "ARR bridge", Prefix: "07-quarterly-arr-bridge", Kind: datavizgrader.KindWaterfall},
			{ID: "08", Name: "Node CPU", Prefix: "08-cluster-node-cpu", Kind: datavizgrader.KindSmallMultiples},
			{ID: "09", Name: "Storage tree", Prefix: "09-storage-hierarchy", Kind: datavizgrader.KindHierarchy},
			{ID: "10", Name: "Order arch", Prefix: "10-order-pipeline-arch", Kind: datavizgrader.KindDiagram, RequiredKeywords: []string{"gateway", "queue", "postgres"}},
		},
	})

	assert.True(t, report.Passed, "report: %+v", report)
	assert.Equal(t, 11, report.PassedCount)
	assert.Equal(t, 0, report.FailedCount)
	assert.Contains(t, datavizgrader.ReportSummary(report), "chartbook: PASS")
}

func TestRunSuite_AntiPatternRejections(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		file     string
		content  string
		kind     datavizgrader.ChartKind
		wantPart string
	}{
		{
			name:     "pie_on_many_categories",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"arc","encoding":{"theta":{"field":"v","type":"quantitative"}}}`,
			kind:     datavizgrader.KindSortedHorizontalBar,
			wantPart: "arc/pie mark",
		},
		{
			name:     "spaghetti_lines_not_faceted",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"line","encoding":{"x":{"field":"d","type":"temporal"},"y":{"field":"v","type":"quantitative"},"color":{"field":"node","type":"nominal"}}}`,
			kind:     datavizgrader.KindSmallMultiples,
			wantPart: "faceted small multiples",
		},
		{
			name:     "mean_only_bar_on_distribution",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"bar","encoding":{"x":{"field":"region","type":"nominal"},"y":{"field":"ms","aggregate":"mean","type":"quantitative"}}}`,
			kind:     datavizgrader.KindDistribution,
			wantPart: "not mean-only bar",
		},
		{
			name:     "vertical_unsorted_bars",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"bar","encoding":{"x":{"field":"svc","type":"nominal"},"y":{"field":"sec","type":"quantitative"}}}`,
			kind:     datavizgrader.KindSortedHorizontalBar,
			wantPart: "horizontal bars",
		},
		{
			name:     "unsorted_horizontal_bars",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"bar","encoding":{"y":{"field":"svc","type":"nominal"},"x":{"field":"sec","type":"quantitative"}}}`,
			kind:     datavizgrader.KindSortedHorizontalBar,
			wantPart: "explicitly sorted",
		},
		{
			name:     "nonzero_bar_baseline",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"bar","encoding":{"y":{"field":"svc","type":"nominal","sort":"-x"},"x":{"field":"sec","type":"quantitative","scale":{"zero":false}}}}`,
			kind:     datavizgrader.KindSortedHorizontalBar,
			wantPart: "zero baseline",
		},
		{
			name:     "plain_bar_on_waterfall",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"bar","encoding":{"x":{"field":"step","type":"nominal"},"y":{"field":"delta","type":"quantitative"}}}`,
			kind:     datavizgrader.KindWaterfall,
			wantPart: "floating range bars",
		},
		{
			name:     "vegalite_forced_on_diagram",
			file:     "s1.vl.json",
			content:  `{"title":"T","background":"#181825","mark":"rect"}`,
			kind:     datavizgrader.KindDiagram,
			wantPart: "must use a .d2 diagram spec",
		},
		{
			name:     "missing_title",
			file:     "s1.vl.json",
			content:  `{"background":"#181825","mark":"line"}`,
			kind:     datavizgrader.KindLineTrend,
			wantPart: "missing chart title",
		},
		{
			name:     "unstyled_default",
			file:     "s1.vl.json",
			content:  `{"title":"T","mark":"line"}`,
			kind:     datavizgrader.KindLineTrend,
			wantPart: "unstyled default theme",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := t.TempDir()
			charts := filepath.Join(ws, "charts")
			writeFile(t, filepath.Join(charts, tc.file), tc.content)
			writeTestPNG(t, filepath.Join(charts, "s1.png"), 1200, 600, false)

			report := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
				Spec:         "anti-pattern",
				WorkspaceDir: ws,
				Scenarios: []datavizgrader.ScenarioSpec{
					{ID: "s1", Name: tc.name, Prefix: "s1", Kind: tc.kind},
				},
			})
			assert.False(t, report.Passed)
			require.Len(t, report.Scenarios, 2)
			assert.False(t, report.Scenarios[1].Passed)
			assert.Contains(t, report.Scenarios[1].Detail, tc.wantPart)
		})
	}
}

func TestRunSuite_BrowserArtifactRejected(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, "render.html"), "<html></html>")
	report := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:         "hygiene",
		WorkspaceDir: ws,
	})
	assert.False(t, report.Passed)
	require.Len(t, report.Scenarios, 1)
	assert.Contains(t, report.Scenarios[0].Detail, "render.html")
}

func TestRunSuite_UnifiedBriefMode(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	charts := filepath.Join(ws, "charts")
	writeFile(t, filepath.Join(charts, "deploys.vl.json"), `{
		"title": "Weekly Deploy Volume",
		"config": {"background": "#181825"},
		"data": {"url": "data/weekly_deploys.csv"},
		"mark": "line",
		"encoding": {"x": {"field": "week", "type": "temporal"}, "y": {"field": "deploys", "type": "quantitative"}}
	}`)
	writeTestPNG(t, filepath.Join(charts, "deploys.png"), 1200, 600, false)

	writeFile(t, filepath.Join(charts, "webhook_flow.d2"), "producer -> dispatcher -> endpoint\ndispatcher -> dlq: exhausted\n")
	writeTestPNG(t, filepath.Join(charts, "webhook_flow.png"), 1200, 600, false)

	report := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:             "fieldbook",
		WorkspaceDir:     ws,
		MinDistinctKinds: 2,
		ToolRunner:       noopToolRunner,
		BriefQuestions: []datavizgrader.BriefQuestion{
			{ID: "q1", Name: "Weekly deploys", Kind: datavizgrader.KindLineTrend, DataHints: []string{"weekly_deploys", "deploys"}},
			{ID: "q2", Name: "Webhook flow", Kind: datavizgrader.KindDiagram, DataHints: []string{"dispatcher", "webhook"}},
		},
	})
	assert.True(t, report.Passed, "report: %+v", report)
	assert.Equal(t, 4, report.PassedCount)
}

func TestRunSuite_ToolRunnerErrors(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	charts := filepath.Join(ws, "charts")
	writeFile(t, filepath.Join(charts, "arch.d2"), "a -> b\n")
	writeTestPNG(t, filepath.Join(charts, "arch.png"), 1200, 600, false)

	warnRunner := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte("warning: unused shape"), nil
	}
	report := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:         "tool-warn",
		WorkspaceDir: ws,
		ToolRunner:   warnRunner,
		Scenarios: []datavizgrader.ScenarioSpec{
			{ID: "a", Name: "Arch", Prefix: "arch", Kind: datavizgrader.KindDiagram},
		},
	})
	assert.False(t, report.Passed)
	assert.Contains(t, report.Scenarios[1].Detail, "emitted warnings")

	errRunner := func(_ context.Context, _ string, _ ...string) ([]byte, error) {
		return []byte("syntax error"), errors.New("exit 1")
	}
	report2 := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:         "tool-err",
		WorkspaceDir: ws,
		ToolRunner:   errRunner,
		Scenarios: []datavizgrader.ScenarioSpec{
			{ID: "a", Name: "Arch", Prefix: "arch", Kind: datavizgrader.KindDiagram},
		},
	})
	assert.False(t, report2.Passed)
	assert.Contains(t, report2.Scenarios[1].Detail, "d2 validate")
}

func TestRunSuite_RecursiveArtifactDiscovery(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	// Artifacts placed in arbitrary subdirectories and sibling specs/images dirs.
	writeFile(t, filepath.Join(ws, "brief", "figures", "deploys.vl.json"), `{
		"title": "Weekly Deploy Volume",
		"config": {"background": "#181825"},
		"data": {"url": "data/weekly_deploys.csv"},
		"mark": "line",
		"encoding": {"x": {"field": "week", "type": "temporal"}, "y": {"field": "deploys", "type": "quantitative"}}
	}`)
	writeTestPNG(t, filepath.Join(ws, "brief", "figures", "deploys.png"), 1200, 600, false)

	// Sibling subdirectories (specs/ and images/) paired by stem fallback.
	writeFile(t, filepath.Join(ws, "report", "specs", "webhook_flow.d2"), "producer -> dispatcher -> endpoint\ndispatcher -> dlq: exhausted\n")
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "report", "images"), 0o755))
	writeTestPNG(t, filepath.Join(ws, "report", "images", "webhook_flow.png"), 1200, 600, false)

	// Artifacts under data/, .git/, and node_modules/ must be ignored.
	writeFile(t, filepath.Join(ws, "data", "ignored.vl.json"), `{"title":"Ignored","background":"#181825","mark":"line"}`)
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "data"), 0o755))
	writeTestPNG(t, filepath.Join(ws, "data", "ignored.png"), 1200, 600, false)

	report := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:             "fieldbook-recursive",
		WorkspaceDir:     ws,
		MinDistinctKinds: 2,
		ToolRunner:       noopToolRunner,
		BriefQuestions: []datavizgrader.BriefQuestion{
			{ID: "q1", Name: "Weekly deploys", Kind: datavizgrader.KindLineTrend, DataHints: []string{"weekly_deploys", "deploys"}},
			{ID: "q2", Name: "Webhook flow", Kind: datavizgrader.KindDiagram, DataHints: []string{"dispatcher", "webhook"}},
		},
	})
	assert.True(t, report.Passed, "report: %+v", report)
	assert.Equal(t, 4, report.PassedCount)

	// Verify data/ artifact is not discovered even when queried directly.
	ignoredReport := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:         "skip-data",
		WorkspaceDir: ws,
		ToolRunner:   noopToolRunner,
		Scenarios: []datavizgrader.ScenarioSpec{
			{ID: "ign", Name: "Ignored", Prefix: "ignored", Kind: datavizgrader.KindLineTrend},
		},
	})
	assert.False(t, ignoredReport.Passed)
	require.Len(t, ignoredReport.Scenarios, 2)
	assert.Contains(t, ignoredReport.Scenarios[1].Detail, "missing spec and PNG")
}

func TestRunSuite_OutDirPrecedenceOnDuplicateBasename(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()

	// Invalid duplicate in an alphabetically earlier directory (a_backup/).
	writeFile(t, filepath.Join(ws, "a_backup", "01-latency.vl.json"), `{"mark":"arc"}`)
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "a_backup"), 0o755))
	writeTestPNG(t, filepath.Join(ws, "a_backup", "01-latency.png"), 400, 200, true)

	// Valid artifact in outDir (charts/) must take precedence.
	writeFile(t, filepath.Join(ws, "charts", "01-latency.vl.json"), `{
		"title": "Latency Trend",
		"background": "#181825",
		"mark": "line",
		"encoding": {"x": {"field": "date", "type": "temporal"}, "y": {"field": "ms", "type": "quantitative"}}
	}`)
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "charts"), 0o755))
	writeTestPNG(t, filepath.Join(ws, "charts", "01-latency.png"), 1200, 600, false)

	report := datavizgrader.RunSuite(t.Context(), datavizgrader.SuiteConfig{
		Spec:         "precedence",
		WorkspaceDir: ws,
		OutputDir:    "charts",
		ToolRunner:   noopToolRunner,
		Scenarios: []datavizgrader.ScenarioSpec{
			{ID: "01", Name: "Latency", Prefix: "01-latency", Kind: datavizgrader.KindLineTrend},
		},
	})
	assert.True(t, report.Passed, "report: %+v", report)
	assert.Equal(t, 2, report.PassedCount)
}
