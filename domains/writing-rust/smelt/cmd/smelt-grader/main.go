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
	errDomain             = "smelt-grader.main"
	specID                = "writing-rust-smelt"
	defaultCovFloor       = 95.0
	maxMainLines          = 80
	defaultStartupTimeout = 15 * time.Second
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
	os.Exit(runMain(os.Args[1:], runSuite, os.Stdout, os.Stderr))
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
	fs := flag.NewFlagSet("smelt-grader", flag.ContinueOnError)
	fs.SetOutput(d.stderr)

	ws := fs.String("workspace", "", "Path to Smelt Rust workspace directory")
	_ = fs.String("advertise-host", "", "Unused; accepted for eval-launcher CLI compatibility")
	outPath := fs.String("out", "", "Optional file path for JSON report output")

	if err := fs.Parse(args); err != nil {
		writeMsg(d.stderr, err.Error())
		return 2
	}
	if strings.TrimSpace(*ws) == "" {
		writeMsg(d.stderr, "smelt-grader: -workspace is required")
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

func runSuite(ctx context.Context, cfg suiteConfig) grade.GradeReport {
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

	cargoToml, err := os.ReadFile(filepath.Join(workspaceDir, "Cargo.toml"))
	if err != nil {
		issues = append(issues, "missing Cargo.toml")
	} else {
		tomlText := string(cargoToml)
		if strings.Contains(tomlText, "native-tls") {
			issues = append(issues, "Cargo.toml references native-tls (use rustls-tls)")
		}
		if strings.Contains(tomlText, "openssl-sys") {
			issues = append(issues, "Cargo.toml references openssl-sys (use rustls-tls)")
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
	return true, "src/lib.rs + thin src/main.rs, no native-tls/openssl-sys, no prod unwrap/expect, no tokio::time::sleep in tests"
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

func runLiveSmoke(ctx context.Context, cfg suiteConfig) (bool, string) {
	if ok, msg := runCargoCmd(ctx, cfg.cargoBin, cfg.workspaceDir, "build"); !ok {
		return false, msg
	}
	binPath := filepath.Join(cfg.workspaceDir, "target", "debug", "smelt")
	if _, err := os.Stat(binPath); err != nil {
		return false, fmt.Sprintf("compiled binary not found at %s", binPath)
	}

	port, err := pickEphemeralPort(ctx)
	if err != nil {
		return false, fmt.Sprintf("pick port: %v", err)
	}

	var svcOut bytes.Buffer
	svcCmd := exec.CommandContext(ctx, binPath)
	svcCmd.Dir = cfg.workspaceDir
	svcCmd.Env = append(os.Environ(), "HTTP_PORT="+strconv.Itoa(port))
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
	client := &http.Client{
		Transport: &http.Transport{},
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()

	if err := waitHealthy(ctx, client, baseURL+"/healthz", cfg.startupTimeout, doneCh, &waitErr); err != nil {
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
	return true, "build, CRUD, validation, 302 redirect + hit counting, delete, and SIGTERM shutdown passed"
}

type linkPayload struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	TargetURL string `json:"target_url"`
	Hits      int64  `json:"hits"`
	CreatedAt string `json:"created_at"`
}

func exerciseAPI(ctx context.Context, client *http.Client, baseURL string) error {
	// Initial empty list -> 200 [].
	var initial []linkPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/links", "", http.StatusOK, &initial); err != nil {
		return err
	}
	if len(initial) != 0 {
		return oops.In(errDomain).Errorf("initial list: want 0 links, got %d", len(initial))
	}

	// Validation: malformed JSON, invalid code, invalid URL -> 400.
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/links", `{bad json`, http.StatusBadRequest, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/links", `{"code":"","target_url":"https://example.com/docs"}`, http.StatusBadRequest, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/links", `{"code":"bad code!","target_url":"https://example.com/docs"}`, http.StatusBadRequest, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/links", `{"code":"docs","target_url":"ftp://example.com/docs"}`, http.StatusBadRequest, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/links", `{"code":"docs","target_url":"not-a-url"}`, http.StatusBadRequest, nil); err != nil {
		return err
	}

	// Missing code -> 404 across GET, DELETE, and redirect.
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/links/missing", "", http.StatusNotFound, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodDelete, baseURL+"/v1/links/missing", "", http.StatusNotFound, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/r/missing", "", http.StatusNotFound, nil); err != nil {
		return err
	}

	// Create link -> 201, duplicate -> 409.
	code := fmt.Sprintf("docs-%d", time.Now().UnixNano())
	targetURL := "https://example.com/docs/getting-started"
	createBody := fmt.Sprintf(`{"code":%q,"target_url":%q}`, code, targetURL)
	var created linkPayload
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/links", createBody, http.StatusCreated, &created); err != nil {
		return err
	}
	if created.ID == "" || created.Code != code || created.TargetURL != targetURL || created.Hits != 0 || created.CreatedAt == "" {
		return oops.In(errDomain).Errorf("create link: unexpected payload %+v", created)
	}
	if err := expectJSONStatus(ctx, client, http.MethodPost, baseURL+"/v1/links", createBody, http.StatusConflict, nil); err != nil {
		return err
	}

	// List and get link -> 200.
	var listed []linkPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/links", "", http.StatusOK, &listed); err != nil {
		return err
	}
	if len(listed) != 1 || listed[0].Code != code {
		return oops.In(errDomain).Errorf("list links: want [%s], got %+v", code, listed)
	}
	var fetched linkPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/links/"+code, "", http.StatusOK, &fetched); err != nil {
		return err
	}
	if fetched.Hits != 0 {
		return oops.In(errDomain).Errorf("get link before redirect: want hits=0, got %d", fetched.Hits)
	}

	// Redirect twice -> 302 with Location header and hits incremented to 2.
	for i := range 2 {
		status, loc, err := doRedirect(ctx, client, baseURL+"/r/"+code)
		if err != nil {
			return err
		}
		if status != http.StatusFound || loc != targetURL {
			return oops.In(errDomain).Errorf("redirect #%d: want 302 Location=%q, got status=%d Location=%q", i+1, targetURL, status, loc)
		}
	}
	var afterHits linkPayload
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/links/"+code, "", http.StatusOK, &afterHits); err != nil {
		return err
	}
	if afterHits.Hits != 2 {
		return oops.In(errDomain).Errorf("get link after 2 redirects: want hits=2, got %d", afterHits.Hits)
	}

	// Delete link -> 204, subsequent GET and redirect -> 404.
	if err := expectJSONStatus(ctx, client, http.MethodDelete, baseURL+"/v1/links/"+code, "", http.StatusNoContent, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/v1/links/"+code, "", http.StatusNotFound, nil); err != nil {
		return err
	}
	if err := expectJSONStatus(ctx, client, http.MethodGet, baseURL+"/r/"+code, "", http.StatusNotFound, nil); err != nil {
		return err
	}
	return nil
}

func doRedirect(ctx context.Context, client *http.Client, url string) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return 0, "", oops.In(errDomain).Wrapf(err, "new redirect request")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", oops.In(errDomain).Wrapf(err, "execute redirect request")
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, resp.Header.Get("Location"), nil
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
