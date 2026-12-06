package grader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/azylman/aerial-rrsi-domains/pkg/gograder"
	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

const (
	// SpecID is the canonical Bellows identifier emitted in SuiteReport.
	SpecID = "writing-go-bellows"

	defaultStartupTimeout = 15 * time.Second
	defaultTotalCovFloor  = 93.0
	defaultPkgCovFloor    = 90.0
)

// SuiteConfig configures the Bellows grading suite.
type SuiteConfig struct {
	WorkspaceDir   string
	DatabaseURL    string
	GoBin          string
	StartupTimeout time.Duration
}

// ScenarioResult aliases the canonical per-scenario JSON contract in pkg/grade.
type ScenarioResult = grade.ScenarioResult

// SuiteReport aliases GradeReport in pkg/grade.
type SuiteReport = grade.GradeReport

// ReportSummary returns a concise single-line summary of the suite report.
func ReportSummary(r SuiteReport) string {
	return fmt.Sprintf("spec=%s passed=%t (%d/%d)", r.Spec, r.Passed, r.PassedCount, len(r.Scenarios))
}

// RunSuite executes all 10 Bellows scenarios (B1-B10) against cfg.WorkspaceDir.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	start := time.Now()
	cfg = normalizeConfig(cfg)

	report := SuiteReport{Spec: SpecID}
	files, parseErr := gograder.LoadWorkspaceGoFiles(cfg.WorkspaceDir)
	modPath, modErr := gograder.ReadModulePath(cfg.WorkspaceDir)

	report.Scenarios = append(report.Scenarios,
		runScenario("B1", "build_and_live_smoke", func() (bool, string) {
			return runB1Smoke(ctx, cfg)
		}),
		runScenario("B2", "go_test_race", func() (bool, string) {
			return gograder.RunRaceTests(ctx, cfg.GoBin, cfg.WorkspaceDir)
		}),
		runScenario("B3", "coverage_and_parallel", func() (bool, string) {
			if parseErr != nil {
				return false, parseErr.Error()
			}
			if modErr != nil {
				return false, modErr.Error()
			}
			stats, covErr := gograder.RunCoverageProfile(ctx, cfg.GoBin, cfg.WorkspaceDir, modPath)
			if covErr != nil {
				return false, covErr.Error()
			}
			return combineChecks(
				func() (bool, string) {
					return gograder.EvaluateCoverage(stats, modPath, defaultTotalCovFloor, defaultPkgCovFloor)
				},
				func() (bool, string) { return gograder.CheckPerTestParallel(files) },
			)
		}),
		runStaticScenario("B4", "pgtest_and_no_ddl", parseErr, func() (bool, string) {
			return combineChecks(
				func() (bool, string) { return gograder.CheckPgtestUsage(files) },
				func() (bool, string) { return gograder.CheckNoImperativeDDL(files) },
			)
		}),
		runStaticScenario("B5", "layout_and_layer_imports", errors.Join(parseErr, modErr), func() (bool, string) {
			return combineChecks(
				func() (bool, string) { return gograder.CheckCanonicalLayout(files) },
				func() (bool, string) { return gograder.CheckLayerImports(files, modPath) },
			)
		}),
		runStaticScenario("B6", "homogeneous_table_tests", parseErr, func() (bool, string) {
			return gograder.CheckHomogeneousTables(files)
		}),
		runStaticScenario("B7", "test_hygiene", parseErr, func() (bool, string) {
			return gograder.CheckTestHygiene(files)
		}),
		runStaticScenario("B8", "testify_assertions", parseErr, func() (bool, string) {
			return gograder.CheckTestifyAssertions(files)
		}),
		runStaticScenario("B9", "oops_errors", parseErr, func() (bool, string) {
			return gograder.CheckOopsErrors(files)
		}),
		runScenario("B10", "vet_and_no_subprocess_tests", func() (bool, string) {
			if parseErr != nil {
				return false, parseErr.Error()
			}
			return combineChecks(
				func() (bool, string) { return runGoVet(ctx, cfg.GoBin, cfg.WorkspaceDir) },
				func() (bool, string) { return gograder.CheckNoBinarySubprocessTests(files) },
			)
		}),
	)

	for _, sc := range report.Scenarios {
		if sc.Passed {
			report.PassedCount++
		} else {
			report.FailedCount++
		}
	}
	report.Passed = report.FailedCount == 0
	report.DurationMS = time.Since(start).Milliseconds()
	return report
}

func normalizeConfig(cfg SuiteConfig) SuiteConfig {
	if cfg.GoBin == "" {
		cfg.GoBin = "go"
	}
	if cfg.StartupTimeout <= 0 {
		cfg.StartupTimeout = defaultStartupTimeout
	}
	return cfg
}

func combineChecks(checks ...func() (bool, string)) (bool, string) {
	allOK := true
	var details []string
	for _, fn := range checks {
		ok, detail := fn()
		if !ok {
			allOK = false
		}
		if detail != "" {
			details = append(details, detail)
		}
	}
	return allOK, strings.Join(details, "; ")
}

func runGoVet(ctx context.Context, goBin, workspaceDir string) (bool, string) {
	cmd := exec.CommandContext(ctx, goBin, "vet", "./...")
	cmd.Dir = workspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("go vet failed: %v: %s", err, tailOutput(string(out), 600))
	}
	return true, "go vet passed"
}

func runScenario(id, name string, fn func() (bool, string)) ScenarioResult {
	t0 := time.Now()
	passed, detail := fn()
	return ScenarioResult{
		ID:         id,
		Name:       name,
		Passed:     passed,
		DurationMS: time.Since(t0).Milliseconds(),
		Detail:     detail,
	}
}

func runStaticScenario(id, name string, loadErr error, fn func() (bool, string)) ScenarioResult {
	return runScenario(id, name, func() (bool, string) {
		if loadErr != nil {
			return false, loadErr.Error()
		}
		return fn()
	})
}

func ignoreCleanupErr(error) {}

func runB1Smoke(ctx context.Context, cfg SuiteConfig) (bool, string) {
	if err := applySchema(ctx, cfg.WorkspaceDir, cfg.DatabaseURL); err != nil {
		return false, fmt.Sprintf("apply schema: %v", err)
	}
	binDir, err := os.MkdirTemp("", "bellows-bin-")
	if err != nil {
		return false, fmt.Sprintf("create temp bin dir: %v", err)
	}
	defer func() { ignoreCleanupErr(os.RemoveAll(binDir)) }()

	binPath := filepath.Join(binDir, "bellows")
	buildCmd := exec.CommandContext(ctx, cfg.GoBin, "build", "-o", binPath, ".")
	buildCmd.Dir = cfg.WorkspaceDir
	if out, buildErr := buildCmd.CombinedOutput(); buildErr != nil {
		return false, fmt.Sprintf("go build failed: %v: %s", buildErr, tailOutput(string(out), 600))
	}

	port, err := pickEphemeralPort(ctx)
	if err != nil {
		return false, fmt.Sprintf("pick port: %v", err)
	}

	var svcOut bytes.Buffer
	svcCmd := exec.CommandContext(ctx, binPath)
	svcCmd.Dir = cfg.WorkspaceDir
	svcCmd.Env = append(os.Environ(),
		"DATABASE_URL="+cfg.DatabaseURL,
		"HTTP_PORT="+strconv.Itoa(port),
	)
	svcCmd.Stdout = &svcOut
	svcCmd.Stderr = &svcOut
	if startErr := svcCmd.Start(); startErr != nil {
		return false, fmt.Sprintf("start service: %v", startErr)
	}

	doneCh := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = svcCmd.Wait()
		close(doneCh)
	}()
	stopSvc := func() {
		select {
		case <-doneCh:
		default:
			ignoreCleanupErr(svcCmd.Process.Kill())
			<-doneCh
		}
	}
	defer stopSvc()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 5 * time.Second}
	if err := waitHealthy(ctx, client, baseURL+"/healthz", cfg.StartupTimeout, doneCh, &waitErr); err != nil {
		stopSvc()
		return false, fmt.Sprintf("healthz failed: %v (output: %s)", err, tailOutput(svcOut.String(), 400))
	}

	if err := exerciseAPI(ctx, client, baseURL); err != nil {
		stopSvc()
		return false, fmt.Sprintf("API smoke failed: %v (output: %s)", err, tailOutput(svcOut.String(), 400))
	}

	if err := svcCmd.Process.Signal(syscall.SIGTERM); err != nil {
		return false, fmt.Sprintf("send SIGTERM: %v", err)
	}
	select {
	case <-doneCh:
		if waitErr != nil {
			return false, fmt.Sprintf("service did not exit cleanly on SIGTERM: %v", waitErr)
		}
	case <-time.After(5 * time.Second):
		return false, "service did not exit within 5s of SIGTERM"
	}
	return true, "build, rule CRUD, event evaluation, alert history, and SIGTERM shutdown passed"
}

func applySchema(ctx context.Context, workspaceDir, databaseURL string) (retErr error) {
	schemaBytes, err := os.ReadFile(filepath.Join(workspaceDir, "schema.sql"))
	if err != nil {
		return fmt.Errorf("read schema.sql: %w", err)
	}
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer func() { retErr = errors.Join(retErr, conn.Close(ctx)) }()
	if _, err := conn.Exec(ctx, string(schemaBytes)); err != nil {
		return fmt.Errorf("exec schema.sql: %w", err)
	}
	return nil
}

func pickEphemeralPort(ctx context.Context) (int, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected listener address type")
	}
	port := tcpAddr.Port
	if cErr := ln.Close(); cErr != nil {
		return 0, cErr
	}
	return port, nil
}

func waitHealthy(ctx context.Context, client *http.Client, url string, timeout time.Duration, doneCh <-chan struct{}, waitErr *error) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
		if reqErr != nil {
			return reqErr
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-doneCh:
			return fmt.Errorf("process exited prematurely: %w", *waitErr)
		case <-deadline.C:
			return fmt.Errorf("timed out after %s waiting for 200 OK", timeout)
		case <-ticker.C:
		}
	}
}

type rulePayload struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Metric    string  `json:"metric"`
	Operator  string  `json:"operator"`
	Threshold float64 `json:"threshold"`
	Enabled   bool    `json:"enabled"`
}

type alertPayload struct {
	ID            string  `json:"id"`
	RuleID        string  `json:"rule_id"`
	Metric        string  `json:"metric"`
	ObservedValue float64 `json:"observed_value"`
	Threshold     float64 `json:"threshold"`
}

type evalRespPayload struct {
	Evaluated int            `json:"evaluated"`
	Triggered []alertPayload `json:"triggered"`
}

func exerciseAPI(ctx context.Context, client *http.Client, baseURL string) error {
	ruleName := fmt.Sprintf("high-cpu-%d", time.Now().UnixNano())
	createBody := fmt.Sprintf(`{"name":%q,"metric":"cpu_percent","operator":"gt","threshold":80.0,"enabled":true}`, ruleName)

	var rule rulePayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/rules", createBody, http.StatusCreated, &rule); err != nil {
		return fmt.Errorf("create rule: %w", err)
	}
	if rule.ID == "" {
		return fmt.Errorf("create rule: empty id in payload %+v", rule)
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/rules", createBody, http.StatusConflict, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/rules", `{"name":"bad","metric":"m","operator":"neq","threshold":1}`, http.StatusBadRequest, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/rules", "", http.StatusOK, nil); err != nil {
		return err
	}

	var below evalRespPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/events", `{"metric":"cpu_percent","value":50.0}`, http.StatusOK, &below); err != nil {
		return fmt.Errorf("evaluate below threshold: %w", err)
	}
	if below.Evaluated < 1 || len(below.Triggered) != 0 {
		return fmt.Errorf("evaluate below threshold: want evaluated>=1 triggered=0, got %+v", below)
	}

	var above evalRespPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/events", `{"metric":"cpu_percent","value":95.0}`, http.StatusOK, &above); err != nil {
		return fmt.Errorf("evaluate above threshold: %w", err)
	}
	if len(above.Triggered) != 1 || above.Triggered[0].RuleID != rule.ID {
		return fmt.Errorf("evaluate above threshold: want 1 triggered alert for %s, got %+v", rule.ID, above)
	}

	var alerts []alertPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/alerts", "", http.StatusOK, &alerts); err != nil {
		return fmt.Errorf("list alerts: %w", err)
	}
	if len(alerts) < 1 {
		return fmt.Errorf("list alerts: expected >= 1 alert, got 0")
	}

	if err := expectJSONStatus(ctx, client, http.MethodDelete, baseURL+"/v1/rules/"+rule.ID, "", http.StatusNoContent, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodDelete, baseURL+"/v1/rules/"+rule.ID, "", http.StatusNotFound, nil); err != nil {
		return err
	}
	return nil
}

func expectJSONStatus(ctx context.Context, client *http.Client, method, url, body string, wantStatus int, out any) error {
	status, raw, err := doJSON(ctx, client, method, url, body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, url, err)
	}
	if status != wantStatus {
		return fmt.Errorf("%s %s: want %d, got status=%d body=%s", method, url, wantStatus, status, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s %s: %w (body=%s)", method, url, err, raw)
		}
	}
	return nil
}

func doJSON(ctx context.Context, client *http.Client, method, url, body string) (int, []byte, error) {
	var bodyReader io.Reader
	if body != "" {
		bodyReader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

func tailOutput(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxChars {
		return s
	}
	return s[len(s)-maxChars:]
}
