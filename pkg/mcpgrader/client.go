// Package mcpgrader provides a black-box Streamable HTTP JSON-RPC 2.0 client,
// server lifecycle harness, and reusable evaluators for grading MCP servers.
package mcpgrader

import (
	"bufio"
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
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ToolAnnotations mirrors the MCP tool annotation hints.
type ToolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    *bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool  `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool  `json:"openWorldHint,omitempty"`
}

// Tool represents a tool entry returned by tools/list.
type Tool struct {
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	InputSchema map[string]any   `json:"inputSchema,omitempty"`
	Annotations *ToolAnnotations `json:"annotations,omitempty"`
}

// JSONRPCError represents a JSON-RPC 2.0 error object.
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *JSONRPCError) Error() string {
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// ToolCallResult captures both transport-level and MCP-level outcomes of tools/call.
type ToolCallResult struct {
	HTTPStatus        int
	JSONRPCError      *JSONRPCError
	IsError           bool
	Text              string
	StructuredContent map[string]any
	RawBody           string
}

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

// Client is a Streamable HTTP JSON-RPC 2.0 client for MCP servers.
type Client struct {
	endpoint   string
	httpClient *http.Client
	mu         sync.RWMutex
	sessionID  string
	nextID     atomic.Int64
}

// NewClient creates a Streamable HTTP MCP client targeting baseURL (appending /mcp if needed).
func NewClient(baseURL string) *Client {
	endpoint := strings.TrimRight(baseURL, "/")
	if !strings.HasSuffix(endpoint, "/mcp") {
		endpoint += "/mcp"
	}
	return &Client{
		endpoint: endpoint,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// SessionID returns the Mcp-Session-Id captured from the server, if any.
func (c *Client) SessionID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessionID
}

// Initialize performs the MCP initialize handshake and sends notifications/initialized.
func (c *Client) Initialize(ctx context.Context) error {
	params := map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "mcpgrader",
			"version": "1.0.0",
		},
	}
	status, resp, _, err := c.doRPC(ctx, "initialize", params, false)
	if err != nil {
		return fmt.Errorf("initialize request failed: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("initialize returned HTTP %d", status)
	}
	if resp == nil {
		return errors.New("initialize returned empty JSON-RPC response")
	}
	if resp.Error != nil {
		return fmt.Errorf("initialize failed: %w", resp.Error)
	}

	// Best-effort notifications/initialized (202 Accepted or 200 OK).
	_, _, _, _ = c.doRPC(ctx, "notifications/initialized", nil, true)
	return nil
}

// ListTools calls tools/list and returns the advertised tools.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	status, resp, raw, err := c.doRPC(ctx, "tools/list", map[string]any{}, false)
	if err != nil {
		return nil, fmt.Errorf("tools/list request failed: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("tools/list returned HTTP %d: %s", status, raw)
	}
	if resp == nil {
		return nil, errors.New("tools/list returned empty JSON-RPC response")
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("tools/list failed: %w", resp.Error)
	}

	var parsed struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(resp.Result, &parsed); err != nil {
		return nil, fmt.Errorf("unmarshal tools/list result: %w", err)
	}
	return parsed.Tools, nil
}

// CallTool invokes tools/call and returns the full transport and MCP result.
func (c *Client) CallTool(ctx context.Context, name string, args map[string]any) (*ToolCallResult, error) {
	if args == nil {
		args = map[string]any{}
	}
	params := map[string]any{
		"name":      name,
		"arguments": args,
	}
	status, resp, raw, err := c.doRPC(ctx, "tools/call", params, false)
	if err != nil {
		return nil, fmt.Errorf("tools/call %q request failed: %w", name, err)
	}

	out := &ToolCallResult{
		HTTPStatus: status,
		RawBody:    raw,
	}
	if resp == nil {
		return out, nil
	}
	if resp.Error != nil {
		out.JSONRPCError = resp.Error
		return out, nil
	}
	if len(resp.Result) == 0 {
		return out, nil
	}

	var callRes struct {
		IsError           bool           `json:"isError"`
		StructuredContent map[string]any `json:"structuredContent"`
		Content           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(resp.Result, &callRes); err != nil {
		return out, fmt.Errorf("unmarshal tools/call %q result: %w", name, err)
	}

	out.IsError = callRes.IsError
	out.StructuredContent = callRes.StructuredContent
	var texts []string
	for _, item := range callRes.Content {
		if item.Text != "" {
			texts = append(texts, item.Text)
		}
	}
	out.Text = strings.Join(texts, "\n")
	return out, nil
}

func (c *Client) doRPC(ctx context.Context, method string, params any, notification bool) (int, *jsonRPCResponse, string, error) {
	reqPayload := jsonRPCRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	if !notification {
		reqPayload.ID = c.nextID.Add(1)
	}

	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return 0, nil, "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if sid := c.SessionID(); sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.mu.Lock()
		c.sessionID = sid
		c.mu.Unlock()
	}

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, "", err
	}
	raw := string(rawBytes)

	if notification || len(bytes.TrimSpace(rawBytes)) == 0 {
		return resp.StatusCode, nil, raw, nil
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		rpcResp, parseErr := parseSSEResponse(rawBytes)
		if parseErr != nil {
			return resp.StatusCode, nil, raw, parseErr
		}
		return resp.StatusCode, rpcResp, raw, nil
	}

	var rpcResp jsonRPCResponse
	if err := json.Unmarshal(rawBytes, &rpcResp); err != nil {
		// Non-JSON error body (e.g. HTTP 500 plain text) should still return status cleanly.
		if resp.StatusCode != http.StatusOK {
			return resp.StatusCode, nil, raw, nil
		}
		return resp.StatusCode, nil, raw, fmt.Errorf("decode jsonrpc response: %w", err)
	}
	return resp.StatusCode, &rpcResp, raw, nil
}

// parseSSEResponse extracts the last JSON-RPC response frame from a text/event-stream body.
func parseSSEResponse(body []byte) (*jsonRPCResponse, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var dataLines []string
	var lastResp *jsonRPCResponse

	flush := func() {
		if len(dataLines) == 0 {
			return
		}
		payload := strings.Join(dataLines, "\n")
		dataLines = nil
		var candidate jsonRPCResponse
		if err := json.Unmarshal([]byte(payload), &candidate); err == nil {
			if candidate.JSONRPC != "" || len(candidate.Result) > 0 || candidate.Error != nil {
				c := candidate
				lastResp = &c
			}
		}
	}

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	flush()

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan SSE body: %w", err)
	}
	if lastResp == nil {
		return nil, errors.New("no JSON-RPC payload found in SSE stream")
	}
	return lastResp, nil
}

// RunningServer represents a compiled and running candidate MCP server process.
type RunningServer struct {
	BaseURL string
	Port    int
	cmd     *exec.Cmd
	binPath string
	logBuf  *syncBuffer
	doneCh  chan error
	once    sync.Once
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Logs returns the combined stdout/stderr captured from the candidate server.
func (s *RunningServer) Logs() string {
	if s == nil || s.logBuf == nil {
		return ""
	}
	return s.logBuf.String()
}

// Close terminates the candidate server process and removes the temporary binary.
func (s *RunningServer) Close() error {
	var closeErr error
	s.once.Do(func() {
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-s.doneCh:
			case <-time.After(3 * time.Second):
				_ = s.cmd.Process.Kill()
				<-s.doneCh
			}
		}
		if s.binPath != "" {
			_ = os.Remove(s.binPath)
		}
	})
	return closeErr
}

// StartServer compiles the Go module in workspaceDir, starts it on an ephemeral PORT,
// and waits until GET /healthz returns 200 OK.
func StartServer(ctx context.Context, workspaceDir string, extraEnv ...string) (*RunningServer, error) {
	mainPkg, err := resolveMainPackage(ctx, workspaceDir)
	if err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp("", "mcpgrader-bin-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	binPath := filepath.Join(tmpDir, "candidate-server")

	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", binPath, mainPkg)
	buildCmd.Dir = workspaceDir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("go build %s failed: %w\n%s", mainPkg, err, string(out))
	}

	port, err := freePort()
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("allocate free port: %w", err)
	}

	logBuf := &syncBuffer{}
	cmd := exec.Command(binPath)
	cmd.Dir = workspaceDir
	cmd.Stdout = logBuf
	cmd.Stderr = logBuf
	cmd.Env = append(os.Environ(), "PORT="+strconv.Itoa(port))
	cmd.Env = append(cmd.Env, extraEnv...)

	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("start server: %w", err)
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	srv := &RunningServer{
		BaseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		Port:    port,
		cmd:     cmd,
		binPath: binPath,
		logBuf:  logBuf,
		doneCh:  doneCh,
	}

	healthClient := &http.Client{Timeout: 1 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			_ = srv.Close()
			return nil, ctx.Err()
		case waitErr := <-doneCh:
			_ = os.Remove(binPath)
			return nil, fmt.Errorf("server exited before /healthz became ready: %v\nlogs:\n%s", waitErr, logBuf.String())
		default:
		}

		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.BaseURL+"/healthz", nil)
		resp, err := healthClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return srv, nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}

	_ = srv.Close()
	return nil, fmt.Errorf("timed out waiting for %s/healthz to return 200 OK\nlogs:\n%s", srv.BaseURL, logBuf.String())
}

func resolveMainPackage(ctx context.Context, workspaceDir string) (string, error) {
	cmd := exec.CommandContext(ctx, "go", "list", "-f", "{{.Name}} {{.ImportPath}}", "./...")
	cmd.Dir = workspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go list ./... failed: %w\n%s", err, string(out))
	}

	var mains []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "main" {
			mains = append(mains, fields[1])
		}
	}
	if len(mains) == 0 {
		return "", errors.New("no main package found in workspace")
	}
	return mains[0], nil
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
