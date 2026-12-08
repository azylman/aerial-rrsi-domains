package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

const (
	errDomain             = "ingot-grader.main"
	specID                = "writing-rust-ingot"
	defaultCovFloor       = 95.0
	maxMainLines          = 80
	defaultStartupTimeout = 15 * time.Second
	testSigningSecret     = "ingot-eval-signing-secret-v1"
)

type suiteConfig struct {
	workspaceDir   string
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
	fs := flag.NewFlagSet("ingot-grader", flag.ContinueOnError)
	fs.SetOutput(d.stderr)

	ws := fs.String("workspace", "", "Path to Ingot Rust workspace directory")
	_ = fs.String("advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")
	outPath := fs.String("out", "", "Optional file path for JSON report output")

	if err := fs.Parse(args); err != nil {
		writeMsg(d.stderr, err.Error())
		return 2
	}
	if strings.TrimSpace(*ws) == "" {
		writeMsg(d.stderr, "ingot-grader: -workspace is required")
		return 2
	}

	report := d.runSuite(ctx, suiteConfig{
		workspaceDir:   *ws,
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
		runScenario("R5", "live_api_and_shutdown", func() (bool, string) {
			return runLiveSmoke(ctx, cfg)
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

var totalLinePctRe = regexp.MustCompile(`(?m)^TOTAL\s+\d+\s+\d+\s+[0-9.]+%\s+\d+\s+\d+\s+[0-9.]+%\s+\d+\s+\d+\s+([0-9.]+)%`)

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

	tomlIssues, tomlErr := scanCargoManifests(workspaceDir)
	if tomlErr != nil {
		issues = append(issues, fmt.Sprintf("scan Cargo.toml: %v", tomlErr))
	}
	issues = append(issues, tomlIssues...)

	rsIssues, mainCount, walkErr := scanRustSources(workspaceDir)
	if walkErr != nil {
		issues = append(issues, fmt.Sprintf("scan rust sources: %v", walkErr))
	}
	if mainCount == 0 {
		issues = append(issues, "no main.rs found in workspace")
	}
	issues = append(issues, rsIssues...)

	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "thin main.rs, no native-tls/openssl-sys, no prod unwrap/expect, no tokio::time::sleep in tests"
}

func scanCargoManifests(workspaceDir string) ([]string, error) {
	var issues []string
	foundAny := false
	err := filepath.WalkDir(workspaceDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "target" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "Cargo.toml" {
			return nil
		}
		foundAny = true
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return oops.In(errDomain).With("path", path).Wrapf(readErr, "read Cargo.toml")
		}
		rel, _ := filepath.Rel(workspaceDir, path)
		content := string(raw)
		if strings.Contains(content, "native-tls") {
			issues = append(issues, fmt.Sprintf("%s references native-tls (use rustls)", rel))
		}
		if strings.Contains(content, "openssl-sys") {
			issues = append(issues, fmt.Sprintf("%s references openssl-sys (use rustls)", rel))
		}
		return nil
	})
	if err != nil {
		return issues, err
	}
	if !foundAny {
		issues = append(issues, "missing Cargo.toml")
	}
	return issues, nil
}

func scanRustSources(workspaceDir string) ([]string, int, error) {
	var issues []string
	mainCount := 0
	err := filepath.WalkDir(workspaceDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "target" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".rs") {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return oops.In(errDomain).With("path", path).Wrapf(readErr, "read rust file")
		}
		rel, _ := filepath.Rel(workspaceDir, path)
		content := string(raw)
		if d.Name() == "main.rs" {
			mainCount++
			lines := countLines(content)
			if lines > maxMainLines {
				issues = append(issues, fmt.Sprintf("%s has %d lines (max %d)", rel, lines, maxMainLines))
			}
		}
		isTestsDir := isInTestsDir(rel)
		issues = append(issues, auditRustFile(rel, content, isTestsDir)...)
		return nil
	})
	return issues, mainCount, err
}

func isInTestsDir(relPath string) bool {
	parts := strings.Split(filepath.ToSlash(relPath), "/")
	for _, p := range parts[:len(parts)-1] {
		if p == "tests" {
			return true
		}
	}
	return false
}

func countLines(s string) int {
	if len(s) == 0 {
		return 0
	}
	lines := strings.Count(s, "\n")
	if !strings.HasSuffix(s, "\n") {
		lines++
	}
	return lines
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

func resolveBinaryPath(workspaceDir string) (string, error) {
	candidates := []string{
		filepath.Join(workspaceDir, "target", "debug", "ingot-server"),
		filepath.Join(workspaceDir, "target", "debug", "ingot"),
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", oops.In(errDomain).Errorf("compiled binary not found at %s", strings.Join(candidates, " or "))
}

func computeHMACHeader(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func runLiveSmoke(ctx context.Context, cfg suiteConfig) (bool, string) {
	if ok, msg := runCargoCmd(ctx, cfg.cargoBin, cfg.workspaceDir, "build"); !ok {
		return false, msg
	}
	binPath, err := resolveBinaryPath(cfg.workspaceDir)
	if err != nil {
		return false, err.Error()
	}

	var (
		upstreamStatus atomic.Int32
		upstreamHits   atomic.Int32
		mu             sync.Mutex
		lastBody       []byte
	)
	upstreamStatus.Store(http.StatusOK)
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		lastBody = raw
		mu.Unlock()
		w.WriteHeader(int(upstreamStatus.Load()))
	}))
	defer upstreamSrv.Close()

	port, err := pickEphemeralPort(ctx)
	if err != nil {
		return false, fmt.Sprintf("pick port: %v", err)
	}

	var svcOut bytes.Buffer
	svcCmd := exec.CommandContext(ctx, binPath)
	svcCmd.Dir = cfg.workspaceDir
	svcCmd.Env = append(os.Environ(),
		"HTTP_PORT="+strconv.Itoa(port),
		"SIGNING_SECRET="+testSigningSecret,
		"UPSTREAM_URL="+upstreamSrv.URL,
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
			_ = svcCmd.Process.Kill()
			<-doneCh
		}
	}
	defer stopSvc()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()

	if err := waitHealthy(ctx, client, baseURL+"/healthz", cfg.startupTimeout, doneCh, &waitErr); err != nil {
		stopSvc()
		return false, fmt.Sprintf("healthz failed: %v (output: %s)", err, tailOutput(svcOut.String(), 400))
	}

	getLastBody := func() []byte {
		mu.Lock()
		defer mu.Unlock()
		cp := make([]byte, len(lastBody))
		copy(cp, lastBody)
		return cp
	}
	if err := exerciseAPI(ctx, client, baseURL, &upstreamStatus, &upstreamHits, getLastBody); err != nil {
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
	return true, "build, HMAC verification, outbound relay, receipt lookup/ordering, and SIGTERM shutdown passed"
}

type receiptPayload struct {
	ID             string `json:"id"`
	ReceivedAt     string `json:"received_at"`
	Delivered      bool   `json:"delivered"`
	UpstreamStatus int    `json:"upstream_status"`
	Error          string `json:"error"`
}

func exerciseAPI(
	ctx context.Context,
	client *http.Client,
	baseURL string,
	upstreamStatus *atomic.Int32,
	upstreamHits *atomic.Int32,
	getLastBody func() []byte,
) error {
	payload1 := []byte(`{"event":"order.created","order_id":"ord_101"}`)

	// 1. Missing signature header -> 401.
	if err := expectSignedStatus(ctx, client, baseURL+"/v1/ingest", payload1, "", http.StatusUnauthorized, nil); err != nil {
		return err
	}
	// 2. Malformed signature header -> 401.
	if err := expectSignedStatus(ctx, client, baseURL+"/v1/ingest", payload1, "sha256=not-valid-hex!", http.StatusUnauthorized, nil); err != nil {
		return err
	}
	// 3. Wrong secret -> 401.
	wrongSig := computeHMACHeader("wrong-secret", payload1)
	if err := expectSignedStatus(ctx, client, baseURL+"/v1/ingest", payload1, wrongSig, http.StatusUnauthorized, nil); err != nil {
		return err
	}
	// 4. Tampered body -> 401.
	validSig1 := computeHMACHeader(testSigningSecret, payload1)
	tampered := []byte(`{"event":"order.created","order_id":"ord_999"}`)
	if err := expectSignedStatus(ctx, client, baseURL+"/v1/ingest", tampered, validSig1, http.StatusUnauthorized, nil); err != nil {
		return err
	}
	if upstreamHits.Load() != 0 {
		return oops.In(errDomain).Errorf("upstream was called %d times on rejected signatures", upstreamHits.Load())
	}

	// 5. Valid signature with malformed JSON -> 400.
	badJSON := []byte(`{not valid json`)
	if err := expectSignedStatus(ctx, client, baseURL+"/v1/ingest", badJSON, computeHMACHeader(testSigningSecret, badJSON), http.StatusBadRequest, nil); err != nil {
		return err
	}

	// 6. Valid signed webhook -> 202 Accepted, upstream receives payload.
	var r1 receiptPayload
	if err := expectSignedStatus(ctx, client, baseURL+"/v1/ingest", payload1, validSig1, http.StatusAccepted, &r1); err != nil {
		return err
	}
	if r1.ID == "" || !r1.Delivered || r1.UpstreamStatus != http.StatusOK {
		return oops.In(errDomain).Errorf("unexpected receipt 1: %+v", r1)
	}
	if !bytes.Equal(getLastBody(), payload1) {
		return oops.In(errDomain).Errorf("upstream body mismatch: want %s, got %s", payload1, getLastBody())
	}

	// 7. Upstream failure (500) -> 502 Bad Gateway with failed receipt.
	upstreamStatus.Store(http.StatusInternalServerError)
	payload2 := []byte(`{"event":"order.failed","order_id":"ord_102"}`)
	var r2 receiptPayload
	if err := expectSignedStatus(ctx, client, baseURL+"/v1/ingest", payload2, computeHMACHeader(testSigningSecret, payload2), http.StatusBadGateway, &r2); err != nil {
		return err
	}
	if r2.ID == "" || r2.Delivered || r2.UpstreamStatus != http.StatusInternalServerError || strings.TrimSpace(r2.Error) == "" {
		return oops.In(errDomain).Errorf("unexpected failed receipt 2: %+v", r2)
	}

	// 8. List receipts -> 200 OK newest first.
	var receipts []receiptPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/receipts", "", http.StatusOK, &receipts); err != nil {
		return err
	}
	if len(receipts) < 2 || receipts[0].ID != r2.ID || receipts[1].ID != r1.ID {
		return oops.In(errDomain).Errorf("GET /v1/receipts ordering mismatch: want [%s, %s], got %+v", r2.ID, r1.ID, receipts)
	}

	// 9. Lookup receipt by ID -> 200 OK; unknown ID -> 404 Not Found.
	var fetched receiptPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/receipts/"+r1.ID, "", http.StatusOK, &fetched); err != nil {
		return err
	}
	if fetched.ID != r1.ID {
		return oops.In(errDomain).Errorf("GET /v1/receipts/%s returned id=%s", r1.ID, fetched.ID)
	}
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/receipts/00000000-0000-0000-0000-000000000000", "", http.StatusNotFound, nil); err != nil {
		return err
	}

	return nil
}

func expectSignedStatus(ctx context.Context, client *http.Client, url string, body []byte, sigHeader string, wantStatus int, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "new signed request")
	}
	req.Header.Set("Content-Type", "application/json")
	if sigHeader != "" {
		req.Header.Set("X-Signature-256", sigHeader)
	}
	resp, err := client.Do(req)
	if err != nil {
		return oops.In(errDomain).With("url", url).Wrapf(err, "execute signed request")
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read signed response")
	}
	if resp.StatusCode != wantStatus {
		return oops.In(errDomain).Errorf("POST %s: want %d, got status=%d body=%s", url, wantStatus, resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return oops.In(errDomain).Wrapf(err, "decode POST %s response", url)
		}
	}
	return nil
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
