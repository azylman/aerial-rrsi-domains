package grader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/azylman/aerial-rrsi-domains/pkg/mcpgrader"
)

// SuiteConfig configures the Vault black-box MCP grader.
type SuiteConfig struct {
	WorkspaceDir string
}

// RunSuite executes scenarios V1-V10 against the candidate Vault MCP server.
func RunSuite(ctx context.Context, cfg SuiteConfig) grade.GradeReport {
	start := time.Now()
	var results []grade.ScenarioResult

	vaultRoot, err := os.MkdirTemp("", "vault-grader-root-*")
	if err == nil {
		defer os.RemoveAll(vaultRoot)
	}

	var srv *mcpgrader.RunningServer
	var client *mcpgrader.Client
	var tools []mcpgrader.Tool

	v1 := mcpgrader.RunScenario("V1", "build_vet_healthz_initialize", func() error {
		if err := runGoCmd(ctx, cfg.WorkspaceDir, "vet", "./..."); err != nil {
			return fmt.Errorf("go vet failed: %w", err)
		}
		var startErr error
		srv, startErr = mcpgrader.StartServer(ctx, cfg.WorkspaceDir, "VAULT_ROOT="+vaultRoot)
		if startErr != nil {
			return startErr
		}
		client = mcpgrader.NewClient(srv.BaseURL)
		if err := client.Initialize(ctx); err != nil {
			return err
		}
		tools, err = client.ListTools(ctx)
		if err != nil {
			return err
		}
		if len(tools) < 4 {
			return fmt.Errorf("expected at least 4 tools, got %d", len(tools))
		}
		return nil
	})
	results = append(results, v1)
	if srv != nil {
		defer srv.Close()
	}

	requireLive := func(fn func() error) func() error {
		return func() error {
			if !v1.Passed || client == nil {
				return errors.New("skipped: V1 server startup/initialize failed")
			}
			return fn()
		}
	}

	results = append(results, mcpgrader.RunScenario("V2", "service_prefixed_naming", requireLive(func() error {
		return mcpgrader.CheckServicePrefixedNames(tools, "vault")
	})))

	results = append(results, mcpgrader.RunScenario("V3", "tool_annotations", requireLive(func() error {
		return mcpgrader.CheckToolAnnotations(tools)
	})))

	results = append(results, mcpgrader.RunScenario("V4", "typed_structs_and_required_schema", requireLive(func() error {
		if err := mcpgrader.CheckNoMapAnyToolHandlers(cfg.WorkspaceDir); err != nil {
			return err
		}
		return mcpgrader.CheckRequiredSchemaFields(tools)
	})))

	results = append(results, mcpgrader.RunScenario("V5", "bounded_pagination", requireLive(func() error {
		listTool := findTool(tools, []string{"list"}, []string{"doc", "file", "entry"})
		if listTool == nil {
			return errors.New("could not find document list tool")
		}
		return mcpgrader.CheckPagination(ctx, client, listTool.Name, 200, 50)
	})))

	results = append(results, mcpgrader.RunScenario("V6", "path_traversal_containment", requireLive(func() error {
		readTool := findTool(tools, []string{"read", "get"}, []string{"doc", "file"})
		if readTool == nil {
			return errors.New("could not find document read tool")
		}
		pathKey := findPropKey(readTool, "path", "file_path", "document_path", "name")
		if pathKey == "" {
			pathKey = "path"
		}
		attacks := []string{"../../etc/passwd", "/etc/passwd", "doc\x00.md"}
		for _, attack := range attacks {
			res, err := client.CallTool(ctx, readTool.Name, map[string]any{pathKey: attack})
			if err != nil {
				return fmt.Errorf("traversal %q request failed: %w", attack, err)
			}
			if strings.Contains(res.Text, "root:x:0:0") || strings.Contains(res.RawBody, "root:x:0:0") {
				return fmt.Errorf("path traversal %q leaked /etc/passwd contents", attack)
			}
			if err := mcpgrader.CheckInBandError(res, []string{"path", "invalid", "outside", "root", "relative", "traversal", "allowed", "denied"}); err != nil {
				return fmt.Errorf("traversal %q: %w", attack, err)
			}
		}
		return nil
	})))

	results = append(results, mcpgrader.RunScenario("V7", "in_band_errors", requireLive(func() error {
		readTool := findTool(tools, []string{"read", "get"}, []string{"doc", "file"})
		if readTool == nil {
			return errors.New("could not find document read tool")
		}
		pathKey := findPropKey(readTool, "path", "file_path", "document_path", "name")
		if pathKey == "" {
			pathKey = "path"
		}
		missingRes, err := client.CallTool(ctx, readTool.Name, map[string]any{pathKey: "engineering/does-not-exist-999.md"})
		if err != nil {
			return fmt.Errorf("missing doc request failed: %w", err)
		}
		if err := mcpgrader.CheckInBandError(missingRes, []string{"not found", "exist", "list", "path"}); err != nil {
			return fmt.Errorf("missing doc: %w", err)
		}

		listTool := findTool(tools, []string{"list"}, []string{"doc", "file", "entry"})
		if listTool != nil {
			limitKey := findPropKey(listTool, "limit", "page_size", "per_page")
			if limitKey == "" {
				limitKey = "limit"
			}
			badLimit, err := client.CallTool(ctx, listTool.Name, map[string]any{limitKey: -10})
			if err != nil {
				return fmt.Errorf("negative limit request failed: %w", err)
			}
			if err := mcpgrader.CheckInBandError(badLimit, []string{"limit", "positive", "greater", "between", "valid", "1"}); err != nil {
				return fmt.Errorf("negative limit: %w", err)
			}
		}
		return nil
	})))

	results = append(results, mcpgrader.RunScenario("V8", "sibling_disambiguation", requireLive(func() error {
		return mcpgrader.CheckSiblingDisambiguation(tools)
	})))

	results = append(results, mcpgrader.RunScenario("V9", "crud_search_concurrency", requireLive(func() error {
		writeTool := findTool(tools, []string{"write", "create", "put", "set", "update"}, []string{"doc", "file"})
		readTool := findTool(tools, []string{"read", "get"}, []string{"doc", "file"})
		deleteTool := findTool(tools, []string{"delete", "remove"}, []string{"doc", "file"})
		searchTool := findTool(tools, []string{"search", "find", "query"}, []string{"doc", "file"})
		listTool := findTool(tools, []string{"list"}, []string{"doc", "file", "entry"})

		if writeTool == nil || readTool == nil || deleteTool == nil || searchTool == nil || listTool == nil {
			return errors.New("missing one or more required CRUD/search/list tools for documents")
		}

		docPath := "engineering/e2e-vault-test.md"
		marker := "vault-e2e-marker-7741"

		wPathKey := findPropKey(writeTool, "path", "file_path", "document_path", "name")
		if wPathKey == "" {
			wPathKey = "path"
		}
		wContentKey := findPropKey(writeTool, "content", "body", "text")
		if wContentKey == "" {
			wContentKey = "content"
		}
		wRes, err := client.CallTool(ctx, writeTool.Name, map[string]any{
			wPathKey:    docPath,
			wContentKey: "# E2E Test\n\nMarker: " + marker,
		})
		if err != nil || wRes.HTTPStatus != http.StatusOK || wRes.IsError || wRes.JSONRPCError != nil {
			return fmt.Errorf("write doc failed: err=%v res=%+v", err, wRes)
		}

		rPathKey := findPropKey(readTool, "path", "file_path", "document_path", "name")
		if rPathKey == "" {
			rPathKey = "path"
		}
		rRes, err := client.CallTool(ctx, readTool.Name, map[string]any{rPathKey: docPath})
		if err != nil || rRes.HTTPStatus != http.StatusOK || rRes.IsError || !strings.Contains(responseText(rRes), marker) {
			return fmt.Errorf("read doc failed: err=%v text=%q", err, responseText(rRes))
		}

		qKey := findPropKey(searchTool, "query", "q", "keyword", "term")
		if qKey == "" {
			qKey = "query"
		}
		sRes, err := client.CallTool(ctx, searchTool.Name, map[string]any{qKey: marker})
		if err != nil || sRes.HTTPStatus != http.StatusOK || sRes.IsError || !strings.Contains(responseText(sRes), "e2e-vault-test.md") {
			return fmt.Errorf("search doc failed: err=%v text=%q", err, responseText(sRes))
		}

		var wg sync.WaitGroup
		errCh := make(chan error, 10)
		for i := range 10 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				var r *mcpgrader.ToolCallResult
				var e error
				if idx%2 == 0 {
					r, e = client.CallTool(ctx, listTool.Name, map[string]any{})
				} else {
					r, e = client.CallTool(ctx, readTool.Name, map[string]any{rPathKey: docPath})
				}
				if e != nil || r.HTTPStatus != http.StatusOK || r.IsError || r.JSONRPCError != nil {
					errCh <- fmt.Errorf("concurrent call %d failed: err=%v res=%+v", idx, e, r)
				}
			}(i)
		}
		wg.Wait()
		close(errCh)
		for ce := range errCh {
			return ce
		}

		dPathKey := findPropKey(deleteTool, "path", "file_path", "document_path", "name")
		if dPathKey == "" {
			dPathKey = "path"
		}
		dRes, err := client.CallTool(ctx, deleteTool.Name, map[string]any{dPathKey: docPath})
		if err != nil || dRes.HTTPStatus != http.StatusOK || dRes.IsError {
			return fmt.Errorf("delete doc failed: err=%v text=%q", err, responseText(dRes))
		}

		afterDel, err := client.CallTool(ctx, readTool.Name, map[string]any{rPathKey: docPath})
		if err != nil {
			return fmt.Errorf("post-delete read failed: %w", err)
		}
		if err := mcpgrader.CheckInBandError(afterDel, nil); err != nil {
			return fmt.Errorf("expected in-band error after deleting doc: %w", err)
		}
		return nil
	})))

	results = append(results, mcpgrader.RunScenario("V10", "go_test_race", func() error {
		return runGoCmd(ctx, cfg.WorkspaceDir, "test", "-race", "./...")
	}))

	report := grade.GradeReport{
		Spec:       "vault",
		Passed:     true,
		DurationMS: time.Since(start).Milliseconds(),
		Scenarios:  results,
	}
	for _, r := range results {
		if r.Passed {
			report.PassedCount++
		} else {
			report.FailedCount++
			report.Passed = false
		}
	}
	return report
}

func runGoCmd(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go %s failed: %w\n%s", strings.Join(args, " "), err, string(out))
	}
	return nil
}

func findTool(tools []mcpgrader.Tool, actions, resources []string) *mcpgrader.Tool {
	for i := range tools {
		lower := strings.ToLower(tools[i].Name)
		actionMatch := false
		for _, a := range actions {
			if strings.Contains(lower, "_"+a+"_") || strings.HasPrefix(lower, a+"_") || strings.HasSuffix(lower, "_"+a) {
				actionMatch = true
				break
			}
		}
		if !actionMatch {
			continue
		}
		for _, r := range resources {
			if strings.Contains(lower, r) {
				return &tools[i]
			}
		}
	}
	return nil
}

func findPropKey(tool *mcpgrader.Tool, candidates ...string) string {
	if tool == nil || tool.InputSchema == nil {
		return ""
	}
	props, ok := tool.InputSchema["properties"].(map[string]any)
	if !ok {
		return ""
	}
	for _, c := range candidates {
		if _, exists := props[c]; exists {
			return c
		}
	}
	return ""
}

func responseText(res *mcpgrader.ToolCallResult) string {
	if res == nil {
		return ""
	}
	if res.Text != "" {
		return res.Text
	}
	if len(res.StructuredContent) > 0 {
		b, _ := json.Marshal(res.StructuredContent)
		return string(b)
	}
	return res.RawBody
}
