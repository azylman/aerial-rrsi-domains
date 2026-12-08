package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

const (
	errDomain             = "kiln-grader.main"
	specID                = "writing-rust-kiln"
	defaultCovFloor       = 95.0
	maxMainLines          = 80
	defaultStartupTimeout = 15 * time.Second
)

type suiteConfig struct {
	workspaceDir   string
	databaseURL    string
	cargoBin       string
	covFloor       float64
	startupTimeout time.Duration
}

type cliDeps struct {
	runSuite func(context.Context, suiteConfig) grade.GradeReport
	stdout   io.Writer
	stderr   io.Writer
}

func main() {
	os.Exit(runMain(os.Args[1:], runGrader, os.Stdout, os.Stderr))
}

func runMain(
	args []string,
	suiteFn func(context.Context, suiteConfig) grade.GradeReport,
	stdout, stderr io.Writer,
) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := cliDeps{
		runSuite: suiteFn,
		stdout:   stdout,
		stderr:   stderr,
	}
	return deps.execute(ctx, args)
}

func (d cliDeps) execute(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("kiln-grader", flag.ContinueOnError)
	fs.SetOutput(d.stderr)

	ws := fs.String("workspace", "", "Path to Kiln Rust workspace directory")
	dbURL := fs.String("database-url", os.Getenv("DATABASE_URL"), "PostgreSQL DATABASE_URL for live persistence tests")
	_ = fs.String("advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")
	outPath := fs.String("out", "", "Optional file path for JSON report output")

	if err := fs.Parse(args); err != nil {
		writeMsg(d.stderr, err.Error())
		return 2
	}
	if strings.TrimSpace(*ws) == "" {
		writeMsg(d.stderr, "kiln-grader: -workspace is required")
		return 2
	}

	report := d.runSuite(ctx, suiteConfig{
		workspaceDir:   *ws,
		databaseURL:    strings.TrimSpace(*dbURL),
		cargoBin:       "cargo",
		covFloor:       defaultCovFloor,
		startupTimeout: defaultStartupTimeout,
	})
	if err := d.emitReport(report, *outPath); err != nil {
		writeMsg(d.stderr, err.Error())
		return 1
	}
	if !report.Passed {
		return 1
	}
	return 0
}

func (d cliDeps) emitReport(report grade.GradeReport, outPath string) error {
	encoded, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "encode report")
	}
	if outPath != "" {
		if writeErr := os.WriteFile(outPath, append(encoded, '\n'), 0o600); writeErr != nil {
			return oops.In(errDomain).With("out_path", outPath).Wrapf(writeErr, "write report")
		}
	}
	writeMsg(d.stdout, string(encoded))
	writeMsg(d.stdout, reportSummary(report))
	return nil
}

func reportSummary(r grade.GradeReport) string {
	return fmt.Sprintf("spec=%s passed=%t (%d/%d)", r.Spec, r.Passed, r.PassedCount, len(r.Scenarios))
}

func writeMsg(w io.Writer, s string) {
	log.New(w, "", 0).Println(s)
}

func runGrader(ctx context.Context, cfg suiteConfig) grade.GradeReport {
	start := time.Now()
	if cfg.cargoBin == "" {
		cfg.cargoBin = "cargo"
	}
	if cfg.covFloor <= 0 {
		cfg.covFloor = defaultCovFloor
	}
	if cfg.startupTimeout <= 0 {
		cfg.startupTimeout = defaultStartupTimeout
	}

	report := grade.GradeReport{Spec: specID}
	report.Scenarios = append(report.Scenarios,
		runScenario("R1", "cargo_fmt", func() (bool, string) {
			return runCargoCmd(ctx, cfg.cargoBin, cfg.workspaceDir, "fmt", "--check")
		}),
		runScenario("R2", "cargo_clippy", func() (bool, string) {
			return runCargoCmd(ctx, cfg.cargoBin, cfg.workspaceDir, "clippy", "--all-targets", "--", "-D", "warnings")
		}),
		runScenario("R3", "cargo_llvm_cov", func() (bool, string) {
			return checkCoverage(ctx, cfg)
		}),
		runScenario("R4", "structural_hygiene", func() (bool, string) {
			return checkStructuralHygiene(cfg.workspaceDir)
		}),
		runScenario("R5", "live_api_persistence_and_shutdown", func() (bool, string) {
			return runLivePersistenceSmoke(ctx, cfg)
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

func runScenario(id, name string, fn func() (bool, string)) grade.ScenarioResult {
	t0 := time.Now()
	passed, detail := fn()
	return grade.ScenarioResult{
		ID:         id,
		Name:       name,
		Passed:     passed,
		DurationMS: time.Since(t0).Milliseconds(),
		Detail:     detail,
	}
}

func runCargoCmd(ctx context.Context, cargoBin, dir string, args ...string) (bool, string) {
	cmd := exec.CommandContext(ctx, cargoBin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("cargo %s failed: %v: %s", strings.Join(args, " "), err, tailOutput(string(out), 600))
	}
	return true, fmt.Sprintf("cargo %s passed", strings.Join(args, " "))
}

func checkCoverage(ctx context.Context, cfg suiteConfig) (bool, string) {
	cmd := exec.CommandContext(ctx, cfg.cargoBin, "llvm-cov", "--all-targets", "--summary-only")
	cmd.Dir = cfg.workspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("cargo llvm-cov failed: %v: %s", err, tailOutput(string(out), 600))
	}
	pct, parseErr := parseLLVMCovTotalLines(string(out))
	if parseErr != nil {
		return false, fmt.Sprintf("parse llvm-cov summary: %v (output: %s)", parseErr, tailOutput(string(out), 400))
	}
	if pct < cfg.covFloor {
		return false, fmt.Sprintf("line coverage %.2f%% below floor %.1f%%", pct, cfg.covFloor)
	}
	return true, fmt.Sprintf("line coverage %.2f%% >= %.1f%%", pct, cfg.covFloor)
}

var (
	totalLinePctRe = regexp.MustCompile(`(?m)^TOTAL\s+\d+\s+\d+\s+[0-9.]+%\s+\d+\s+\d+\s+[0-9.]+%\s+\d+\s+\d+\s+([0-9.]+)%`)
	ddlPatternRe   = regexp.MustCompile(`(?i)\b(?:CREATE|ALTER|DROP)\s+(?:TABLE|INDEX)\b`)
)

func parseLLVMCovTotalLines(output string) (float64, error) {
	m := totalLinePctRe.FindStringSubmatch(output)
	if len(m) < 2 {
		return 0, oops.In(errDomain).New("TOTAL line coverage percentage not found in llvm-cov output")
	}
	pct, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, oops.In(errDomain).With("raw_pct", m[1]).Wrapf(err, "parse coverage float")
	}
	return pct, nil
}

func checkStructuralHygiene(workspaceDir string) (bool, string) {
	var issues []string

	libPath := filepath.Join(workspaceDir, "src", "lib.rs")
	if info, err := os.Stat(libPath); err != nil || info.IsDir() {
		issues = append(issues, "missing src/lib.rs")
	}

	mainPath := filepath.Join(workspaceDir, "src", "main.rs")
	mainBytes, err := os.ReadFile(mainPath)
	if err != nil {
		issues = append(issues, "missing src/main.rs")
	} else {
		lines := strings.Count(string(mainBytes), "\n")
		if len(mainBytes) > 0 && !strings.HasSuffix(string(mainBytes), "\n") {
			lines++
		}
		if lines > maxMainLines {
			issues = append(issues, fmt.Sprintf("src/main.rs has %d lines (max %d)", lines, maxMainLines))
		}
	}

	schemaPath := filepath.Join(workspaceDir, "schema.sql")
	if schemaBytes, schemaErr := os.ReadFile(schemaPath); schemaErr != nil || strings.TrimSpace(string(schemaBytes)) == "" {
		issues = append(issues, "missing or empty schema.sql")
	}

	cargoToml, err := os.ReadFile(filepath.Join(workspaceDir, "Cargo.toml"))
	if err != nil {
		issues = append(issues, "missing Cargo.toml")
	} else {
		tomlStr := string(cargoToml)
		if strings.Contains(tomlStr, "native-tls") {
			issues = append(issues, "Cargo.toml references native-tls (use tls-rustls)")
		}
		if strings.Contains(tomlStr, "openssl-sys") {
			issues = append(issues, "Cargo.toml references openssl-sys (use tls-rustls)")
		}
	}

	rsIssues, walkErr := scanRustSources(workspaceDir)
	if walkErr != nil {
		issues = append(issues, fmt.Sprintf("scan rust sources: %v", walkErr))
	}
	issues = append(issues, rsIssues...)

	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "src/lib.rs + thin src/main.rs, schema.sql present, no native-tls/openssl-sys, no DDL in .rs, no prod unwrap/expect, no tokio::time::sleep in tests"
}

func scanRustSources(workspaceDir string) ([]string, error) {
	var issues []string
	roots := []string{
		filepath.Join(workspaceDir, "src"),
		filepath.Join(workspaceDir, "tests"),
	}
	for _, root := range roots {
		if _, err := os.Stat(root); os.IsNotExist(err) {
			continue
		}
		isTestsDir := filepath.Base(root) == "tests"
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".rs") {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return oops.In(errDomain).With("path", path).Wrapf(readErr, "read rust file")
			}
			rel, _ := filepath.Rel(workspaceDir, path)
			issues = append(issues, auditRustFile(rel, string(raw), isTestsDir)...)
			return nil
		})
		if err != nil {
			return issues, err
		}
	}
	return issues, nil
}

func auditRustFile(relPath, content string, isTestsDir bool) []string {
	var issues []string
	lines := strings.Split(content, "\n")
	inCfgTest := isTestsDir
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.Contains(trimmed, "#[cfg(test)]") {
			inCfgTest = true
		}
		if ddlPatternRe.MatchString(trimmed) {
			issues = append(issues, fmt.Sprintf("%s:%d: inline DDL statement in Rust source (use schema.sql)", relPath, i+1))
		}
		if !inCfgTest {
			if strings.Contains(trimmed, ".unwrap(") || strings.Contains(trimmed, ".expect(") {
				issues = append(issues, fmt.Sprintf("%s:%d: unwrap/expect in production code", relPath, i+1))
			}
		} else {
			if strings.Contains(trimmed, "tokio::time::sleep") {
				issues = append(issues, fmt.Sprintf("%s:%d: tokio::time::sleep in test code", relPath, i+1))
			}
		}
	}
	return issues
}

type runningService struct {
	cmd     *exec.Cmd
	baseURL string
	out     *bytes.Buffer
	doneCh  chan struct{}
	waitErr *error
}

func startService(ctx context.Context, binPath, workspaceDir, dbURL string, startupTimeout time.Duration, client *http.Client) (*runningService, error) {
	port, err := pickEphemeralPort(ctx)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "pick port")
	}

	var svcOut bytes.Buffer
	svcCmd := exec.CommandContext(ctx, binPath)
	svcCmd.Dir = workspaceDir
	env := append(os.Environ(), "HTTP_PORT="+strconv.Itoa(port))
	if dbURL != "" {
		env = append(env, "DATABASE_URL="+dbURL)
	}
	svcCmd.Env = env
	svcCmd.Stdout = &svcOut
	svcCmd.Stderr = &svcOut
	if startErr := svcCmd.Start(); startErr != nil {
		return nil, oops.In(errDomain).Wrapf(startErr, "start service")
	}

	doneCh := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = svcCmd.Wait()
		close(doneCh)
	}()

	svc := &runningService{
		cmd:     svcCmd,
		baseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		out:     &svcOut,
		doneCh:  doneCh,
		waitErr: &waitErr,
	}

	if err := waitHealthy(ctx, client, svc.baseURL+"/healthz", startupTimeout, doneCh, &waitErr); err != nil {
		svc.kill()
		return nil, oops.In(errDomain).Errorf("healthz failed: %v (output: %s)", err, tailOutput(svcOut.String(), 400))
	}
	return svc, nil
}

func (s *runningService) kill() {
	select {
	case <-s.doneCh:
	default:
		_ = s.cmd.Process.Kill()
		<-s.doneCh
	}
}

func (s *runningService) gracefulStop() error {
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		return oops.In(errDomain).Wrapf(err, "send SIGTERM")
	}
	select {
	case <-s.doneCh:
		if *s.waitErr != nil {
			return oops.In(errDomain).Wrapf(*s.waitErr, "service did not exit cleanly on SIGTERM")
		}
		return nil
	case <-time.After(5 * time.Second):
		s.kill()
		return oops.In(errDomain).New("service did not exit within 5s of SIGTERM")
	}
}

func runLivePersistenceSmoke(ctx context.Context, cfg suiteConfig) (bool, string) {
	if cfg.databaseURL == "" {
		return false, "DATABASE_URL is required for live persistence smoke test"
	}
	if ok, msg := runCargoCmd(ctx, cfg.cargoBin, cfg.workspaceDir, "build"); !ok {
		return false, msg
	}
	binPath := filepath.Join(cfg.workspaceDir, "target", "debug", "kiln")
	if _, err := os.Stat(binPath); err != nil {
		return false, fmt.Sprintf("compiled binary not found at %s", binPath)
	}

	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()

	svc1, err := startService(ctx, binPath, cfg.workspaceDir, cfg.databaseURL, cfg.startupTimeout, client)
	if err != nil {
		return false, err.Error()
	}
	defer svc1.kill()

	policyID, ev1ID, ev2ID, err := exerciseWritePhase(ctx, client, svc1.baseURL)
	if err != nil {
		return false, fmt.Sprintf("API write phase failed: %v (output: %s)", err, tailOutput(svc1.out.String(), 400))
	}

	if err := svc1.gracefulStop(); err != nil {
		return false, err.Error()
	}

	// Restart service to verify PostgreSQL persistence across process lifecycles.
	svc2, err := startService(ctx, binPath, cfg.workspaceDir, cfg.databaseURL, cfg.startupTimeout, client)
	if err != nil {
		return false, fmt.Sprintf("restart failed: %v", err)
	}
	defer svc2.kill()

	if err := exercisePersistencePhase(ctx, client, svc2.baseURL, policyID, ev1ID, ev2ID); err != nil {
		return false, fmt.Sprintf("persistence verification failed: %v (output: %s)", err, tailOutput(svc2.out.String(), 400))
	}

	if err := svc2.gracefulStop(); err != nil {
		return false, err.Error()
	}

	return true, "build, CRUD, validation, event filtering/ordering, restart persistence, delete, and SIGTERM shutdown passed"
}

type policyPayload struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	RetentionDays int    `json:"retention_days"`
	CreatedAt     string `json:"created_at"`
}

type eventPayload struct {
	ID         string         `json:"id"`
	PolicyID   string         `json:"policy_id"`
	Actor      string         `json:"actor"`
	Action     string         `json:"action"`
	Payload    map[string]any `json:"payload"`
	RecordedAt string         `json:"recorded_at"`
}

func exerciseWritePhase(ctx context.Context, client *http.Client, baseURL string) (string, string, string, error) {
	// Validation: bad JSON, empty name, non-positive retention_days -> 400.
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/policies", `{bad json`, http.StatusBadRequest, nil); err != nil {
		return "", "", "", err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/policies", `{"name":"","retention_days":30}`, http.StatusBadRequest, nil); err != nil {
		return "", "", "", err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/policies", `{"name":"bad-days","retention_days":0}`, http.StatusBadRequest, nil); err != nil {
		return "", "", "", err
	}

	// Create policy -> 201, duplicate name -> 409.
	polName := fmt.Sprintf("audit-%d", time.Now().UnixNano())
	createPolBody := fmt.Sprintf(`{"name":%q,"retention_days":90}`, polName)
	var pol policyPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/policies", createPolBody, http.StatusCreated, &pol); err != nil {
		return "", "", "", err
	}
	if pol.ID == "" {
		return "", "", "", oops.In(errDomain).New("create policy returned empty id")
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/policies", createPolBody, http.StatusConflict, nil); err != nil {
		return "", "", "", err
	}

	// List policies -> 200 containing created policy.
	var policies []policyPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/policies", "", http.StatusOK, &policies); err != nil {
		return "", "", "", err
	}
	if !containsPolicy(policies, pol.ID) {
		return "", "", "", oops.In(errDomain).Errorf("GET /v1/policies missing created policy %s", pol.ID)
	}

	// Event validation & missing policy -> 400 / 404.
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/events", `{"policy_id":"00000000-0000-0000-0000-000000000000","actor":"svc","action":"login"}`, http.StatusNotFound, nil); err != nil {
		return "", "", "", err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/events", fmt.Sprintf(`{"policy_id":%q,"actor":"","action":"login"}`, pol.ID), http.StatusBadRequest, nil); err != nil {
		return "", "", "", err
	}

	// Record two events -> 201.
	var ev1, ev2 eventPayload
	ev1Body := fmt.Sprintf(`{"policy_id":%q,"actor":"svc-auth","action":"user.login","payload":{"seq":1}}`, pol.ID)
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/events", ev1Body, http.StatusCreated, &ev1); err != nil {
		return "", "", "", err
	}
	ev2Body := fmt.Sprintf(`{"policy_id":%q,"actor":"svc-auth","action":"user.logout","payload":{"seq":2}}`, pol.ID)
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/events", ev2Body, http.StatusCreated, &ev2); err != nil {
		return "", "", "", err
	}
	if ev1.ID == "" || ev2.ID == "" {
		return "", "", "", oops.In(errDomain).New("create event returned empty id")
	}

	// Filter by policy_id and limit=1 -> newest first.
	var limited []eventPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, fmt.Sprintf("%s/v1/events?policy_id=%s&limit=1", baseURL, pol.ID), "", http.StatusOK, &limited); err != nil {
		return "", "", "", err
	}
	if len(limited) != 1 || limited[0].ID != ev2.ID {
		return "", "", "", oops.In(errDomain).Errorf("GET /v1/events?limit=1: want [%s], got %+v", ev2.ID, limited)
	}

	return pol.ID, ev1.ID, ev2.ID, nil
}

func exercisePersistencePhase(ctx context.Context, client *http.Client, baseURL, policyID, ev1ID, ev2ID string) error {
	var policies []policyPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/policies", "", http.StatusOK, &policies); err != nil {
		return err
	}
	if !containsPolicy(policies, policyID) {
		return oops.In(errDomain).Errorf("policy %s did not persist across restart", policyID)
	}

	var events []eventPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, fmt.Sprintf("%s/v1/events?policy_id=%s", baseURL, policyID), "", http.StatusOK, &events); err != nil {
		return err
	}
	if len(events) < 2 || events[0].ID != ev2ID || events[1].ID != ev1ID {
		return oops.In(errDomain).Errorf("events did not persist in newest-first order across restart: want [%s, %s], got %+v", ev2ID, ev1ID, events)
	}

	// Delete policy -> 204, second delete -> 404.
	if err := expectJSONStatus(ctx, client, http.MethodDelete, baseURL+"/v1/policies/"+policyID, "", http.StatusNoContent, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodDelete, baseURL+"/v1/policies/"+policyID, "", http.StatusNotFound, nil); err != nil {
		return err
	}
	return nil
}

func containsPolicy(policies []policyPayload, id string) bool {
	for _, p := range policies {
		if p.ID == id {
			return true
		}
	}
	return false
}

func pickEphemeralPort(ctx context.Context) (int, error) {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "listen ephemeral port")
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return 0, oops.In(errDomain).New("unexpected listener address type")
	}
	port := tcpAddr.Port
	if err := ln.Close(); err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "close ephemeral listener")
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
			return oops.In(errDomain).Wrapf(reqErr, "build healthz request")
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
			return oops.In(errDomain).Wrapf(ctx.Err(), "healthz context cancelled")
		case <-doneCh:
			return oops.In(errDomain).Wrapf(*waitErr, "process exited prematurely")
		case <-deadline.C:
			return oops.In(errDomain).Errorf("timed out after %s waiting for 200 OK", timeout)
		case <-ticker.C:
		}
	}
}

func expectJSONStatus(ctx context.Context, client *http.Client, method, url, body string, wantStatus int, out any) error {
	status, raw, err := doJSON(ctx, client, method, url, body)
	if err != nil {
		return oops.In(errDomain).With("method", method).With("url", url).Wrapf(err, "http request")
	}
	if status != wantStatus {
		return oops.In(errDomain).Errorf("%s %s: want %d, got status=%d body=%s", method, url, wantStatus, status, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return oops.In(errDomain).Wrapf(err, "decode %s %s response", method, url)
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
		return 0, nil, oops.In(errDomain).Wrapf(err, "new request")
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, oops.In(errDomain).Wrapf(err, "execute request")
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, oops.In(errDomain).Wrapf(err, "read response body")
	}
	return resp.StatusCode, raw, nil
}

func tailOutput(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxChars {
		return s
	}
	return s[len(s)-maxChars:]
}
