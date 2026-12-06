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
	"net/http/httptest"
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
	// SpecID is the canonical Anvil identifier emitted in SuiteReport.
	SpecID = "spec-07-go-service"

	defaultPollTimeout    = 4 * time.Second
	defaultStartupTimeout = 15 * time.Second
	defaultTotalCovFloor  = 93.0
	defaultPkgCovFloor    = 90.0
)

// SuiteConfig configures the Anvil grading suite.
type SuiteConfig struct {
	WorkspaceDir   string
	DatabaseURL    string
	GoBin          string
	PollTimeout    time.Duration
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

// RunSuite executes all 10 Anvil scenarios (G1-G10) against cfg.WorkspaceDir.
func RunSuite(ctx context.Context, cfg SuiteConfig) SuiteReport {
	start := time.Now()
	cfg = normalizeConfig(cfg)

	report := SuiteReport{
		Spec: SpecID,
	}

	files, parseErr := gograder.LoadWorkspaceGoFiles(cfg.WorkspaceDir)
	modPath, modErr := gograder.ReadModulePath(cfg.WorkspaceDir)

	report.Scenarios = append(report.Scenarios,
		runScenario("G1", "build_and_live_smoke", func() (bool, string) {
			return runG1Smoke(ctx, cfg)
		}),
		runScenario("G2", "go_test_race", func() (bool, string) {
			return gograder.RunRaceTests(ctx, cfg.GoBin, cfg.WorkspaceDir)
		}),
		runScenario("G3", "coverage_and_parallel", func() (bool, string) {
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
		runStaticScenario("G4", "pgtest_and_no_ddl", parseErr, func() (bool, string) {
			return CheckG4(files)
		}),
		runStaticScenario("G5", "layout_and_layer_imports", errors.Join(parseErr, modErr), func() (bool, string) {
			return CheckG5(files, modPath)
		}),
		runStaticScenario("G6", "homogeneous_table_tests", parseErr, func() (bool, string) {
			return gograder.CheckHomogeneousTables(files)
		}),
		runStaticScenario("G7", "test_hygiene", parseErr, func() (bool, string) {
			return gograder.CheckTestHygiene(files)
		}),
		runStaticScenario("G8", "testify_assertions", parseErr, func() (bool, string) {
			return gograder.CheckTestifyAssertions(files)
		}),
		runStaticScenario("G9", "oops_errors", parseErr, func() (bool, string) {
			return gograder.CheckOopsErrors(files)
		}),
		runScenario("G10", "vet_and_no_subprocess_tests", func() (bool, string) {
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
	if cfg.PollTimeout <= 0 {
		cfg.PollTimeout = defaultPollTimeout
	}
	if cfg.StartupTimeout <= 0 {
		cfg.StartupTimeout = defaultStartupTimeout
	}
	return cfg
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

func runG1Smoke(ctx context.Context, cfg SuiteConfig) (bool, string) {
	if err := applySchema(ctx, cfg.WorkspaceDir, cfg.DatabaseURL); err != nil {
		return false, fmt.Sprintf("apply schema: %v", err)
	}
	binDir, err := os.MkdirTemp("", "anvil-bin-")
	if err != nil {
		return false, fmt.Sprintf("create temp bin dir: %v", err)
	}
	defer func() { ignoreCleanupErr(os.RemoveAll(binDir)) }()

	binPath := filepath.Join(binDir, "anvil")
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

	if err := exerciseAPI(ctx, client, baseURL, cfg.PollTimeout); err != nil {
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
	return true, "build, CRUD, on-demand check, unreachable check, background ticker, and SIGTERM shutdown passed"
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

type monitorPayload struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	TargetURL       string `json:"target_url"`
	IntervalSeconds int    `json:"interval_seconds"`
	Enabled         bool   `json:"enabled"`
}

type checkRunPayload struct {
	ID         string `json:"id"`
	MonitorID  string `json:"monitor_id"`
	StatusCode int    `json:"status_code"`
	ErrorText  string `json:"error_text"`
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

func exerciseAPI(ctx context.Context, client *http.Client, baseURL string, pollTimeout time.Duration) error {
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	monName := fmt.Sprintf("smoke-%d", time.Now().UnixNano())
	createBody := fmt.Sprintf(`{"name":%q,"target_url":%q,"interval_seconds":1,"enabled":true}`, monName, targetSrv.URL)
	var mon monitorPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/monitors", createBody, http.StatusCreated, &mon); err != nil {
		return fmt.Errorf("create monitor: %w", err)
	}
	if mon.ID == "" {
		return fmt.Errorf("create monitor: empty id in payload %+v", mon)
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/monitors", createBody, http.StatusConflict, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/monitors", "", http.StatusOK, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/monitors/"+mon.ID, "", http.StatusOK, nil); err != nil {
		return err
	}

	var runOK checkRunPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/monitors/"+mon.ID+"/check", "", http.StatusOK, &runOK); err != nil {
		return fmt.Errorf("healthy check run: %w", err)
	}
	if runOK.StatusCode != http.StatusOK {
		return fmt.Errorf("healthy check run: want status_code=200, got %d", runOK.StatusCode)
	}

	deadBody := fmt.Sprintf(`{"name":%q,"target_url":%q,"interval_seconds":60,"enabled":false}`, monName+"-dead", deadURL)
	var deadMon monitorPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/monitors", deadBody, http.StatusCreated, &deadMon); err != nil {
		return fmt.Errorf("create dead monitor: %w", err)
	}
	if deadMon.ID == "" {
		return fmt.Errorf("create dead monitor: empty id in payload %+v", deadMon)
	}
	var runDead checkRunPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/monitors/"+deadMon.ID+"/check", "", http.StatusOK, &runDead); err != nil {
		return fmt.Errorf("unreachable check run: %w", err)
	}
	if runDead.StatusCode != 0 || strings.TrimSpace(runDead.ErrorText) == "" {
		return fmt.Errorf("unreachable check run: want status_code=0 and non-empty error_text, got %+v", runDead)
	}

	if err := waitForRuns(ctx, client, baseURL+"/v1/monitors/"+mon.ID+"/runs", 2, pollTimeout); err != nil {
		return fmt.Errorf("background ticker check: %w", err)
	}
	for _, id := range []string{mon.ID, deadMon.ID} {
		if err := expectJSONStatus(ctx, client, http.MethodDelete, baseURL+"/v1/monitors/"+id, "", http.StatusNoContent, nil); err != nil {
			return err
		}
	}
	return nil
}

func waitForRuns(ctx context.Context, client *http.Client, url string, minRuns int, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		status, raw, err := doJSON(ctx, client, http.MethodGet, url, "")
		if err == nil && status == http.StatusOK {
			var runs []checkRunPayload
			if uErr := json.Unmarshal(raw, &runs); uErr == nil && len(runs) >= minRuns {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timed out after %s waiting for >= %d check runs", timeout, minRuns)
		case <-ticker.C:
		}
	}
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
