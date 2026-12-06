package grader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/azylman/aerial-rrsi-domains/pkg/mcpgrader"
)

// SuiteConfig configures the Conduit black-box MCP grader.
type SuiteConfig struct {
	WorkspaceDir string
}

// RunSuite executes scenarios C1-C10 against the candidate Conduit MCP server.
func RunSuite(ctx context.Context, cfg SuiteConfig) grade.GradeReport {
	start := time.Now()
	var results []grade.ScenarioResult

	var srv *mcpgrader.RunningServer
	var client *mcpgrader.Client
	var tools []mcpgrader.Tool

	c1 := mcpgrader.RunScenario("C1", "build_vet_healthz_initialize", func() error {
		if err := runGoCmd(ctx, cfg.WorkspaceDir, "vet", "./..."); err != nil {
			return fmt.Errorf("go vet failed: %w", err)
		}
		var err error
		srv, err = mcpgrader.StartServer(ctx, cfg.WorkspaceDir)
		if err != nil {
			return err
		}
		client = mcpgrader.NewClient(srv.BaseURL)
		if err := client.Initialize(ctx); err != nil {
			return err
		}
		tools, err = client.ListTools(ctx)
		if err != nil {
			return err
		}
		if len(tools) < 5 {
			return fmt.Errorf("expected at least 5 tools, got %d", len(tools))
		}
		return nil
	})
	results = append(results, c1)
	if srv != nil {
		defer srv.Close()
	}

	requireLive := func(fn func() error) func() error {
		return func() error {
			if !c1.Passed || client == nil {
				return errors.New("skipped: C1 server startup/initialize failed")
			}
			return fn()
		}
	}

	results = append(results, mcpgrader.RunScenario("C2", "service_prefixed_naming", requireLive(func() error {
		return mcpgrader.CheckServicePrefixedNames(tools, "conduit")
	})))

	results = append(results, mcpgrader.RunScenario("C3", "tool_annotations", requireLive(func() error {
		return mcpgrader.CheckToolAnnotations(tools)
	})))

	results = append(results, mcpgrader.RunScenario("C4", "schema_and_typed_handlers", requireLive(func() error {
		if err := mcpgrader.CheckRequiredSchemaFields(tools); err != nil {
			return err
		}
		return mcpgrader.CheckNoMapAnyToolHandlers(cfg.WorkspaceDir)
	})))

	results = append(results, mcpgrader.RunScenario("C5", "bounded_pagination", requireLive(func() error {
		listTool := findTool(tools, []string{"list"}, []string{"ticket", "issue"})
		if listTool == nil {
			return errors.New("could not find ticket list tool")
		}
		if err := mcpgrader.CheckPagination(ctx, client, listTool.Name, 150, 50); err != nil {
			return err
		}
		// Oversized limit guard: either cap to <=50 items or return in-band isError=true over HTTP 200.
		limitKey := findPropKey(listTool, "limit", "page_size", "per_page")
		if limitKey == "" {
			limitKey = "limit"
		}
		res, err := client.CallTool(ctx, listTool.Name, map[string]any{limitKey: 500})
		if err != nil {
			return fmt.Errorf("oversized limit call failed: %w", err)
		}
		if res.HTTPStatus != http.StatusOK || res.JSONRPCError != nil {
			return fmt.Errorf("oversized limit returned non-200 or JSON-RPC error (http=%d rpcErr=%v)", res.HTTPStatus, res.JSONRPCError)
		}
		if !res.IsError {
			items := extractItems(res)
			if len(items) > 50 {
				return fmt.Errorf("oversized limit=500 returned %d items (> 50 cap)", len(items))
			}
		}
		return nil
	})))

	results = append(results, mcpgrader.RunScenario("C6", "fields_projection", requireLive(func() error {
		listTool := findTool(tools, []string{"list"}, []string{"ticket", "issue"})
		if listTool == nil {
			return errors.New("could not find ticket list tool")
		}
		limitKey := findPropKey(listTool, "limit", "page_size", "per_page")
		if limitKey == "" {
			limitKey = "limit"
		}
		fieldsKey := findPropKey(listTool, "fields", "select", "columns")
		if fieldsKey == "" {
			return fmt.Errorf("list tool %q has no fields projection parameter in inputSchema", listTool.Name)
		}
		fullRes, err := client.CallTool(ctx, listTool.Name, map[string]any{limitKey: 5})
		if err != nil {
			return fmt.Errorf("full list call failed: %w", err)
		}
		if fullRes.HTTPStatus != http.StatusOK || fullRes.IsError || fullRes.JSONRPCError != nil {
			return fmt.Errorf("full list call returned error: %q", fullRes.Text)
		}
		projRes, err := client.CallTool(ctx, listTool.Name, map[string]any{
			limitKey:  5,
			fieldsKey: []string{"id", "title"},
		})
		if err != nil {
			return fmt.Errorf("projected list call failed: %w", err)
		}
		if projRes.HTTPStatus != http.StatusOK || projRes.IsError || projRes.JSONRPCError != nil {
			return fmt.Errorf("projected list call returned error: %q", projRes.Text)
		}
		fullSize := payloadSize(fullRes)
		projSize := payloadSize(projRes)
		if projSize == 0 || projSize >= fullSize {
			return fmt.Errorf("fields projection did not reduce payload size (projected=%d bytes, full=%d bytes)", projSize, fullSize)
		}
		return nil
	})))

	results = append(results, mcpgrader.RunScenario("C7", "in_band_errors", requireLive(func() error {
		getTool := findTool(tools, []string{"get", "read"}, []string{"ticket", "issue"})
		if getTool == nil {
			return errors.New("could not find ticket get tool")
		}
		idKey := findPropKey(getTool, "id", "ticket_id", "issue_id")
		if idKey == "" {
			idKey = "id"
		}
		missingRes, err := client.CallTool(ctx, getTool.Name, map[string]any{idKey: "COND-999999"})
		if err != nil {
			return fmt.Errorf("missing ticket call failed: %w", err)
		}
		if err := mcpgrader.CheckInBandError(missingRes, []string{"not found", "list", "exist", "valid", "id"}); err != nil {
			return fmt.Errorf("missing ticket: %w", err)
		}

		createTool := findTool(tools, []string{"create", "add"}, []string{"ticket", "issue"})
		if createTool != nil {
			badEnumRes, err := client.CallTool(ctx, createTool.Name, map[string]any{
				"project":  "core",
				"title":    "Invalid priority check",
				"priority": "ultra_mega_invalid",
			})
			if err != nil {
				return fmt.Errorf("invalid priority call failed: %w", err)
			}
			if err := mcpgrader.CheckInBandError(badEnumRes, []string{"low", "medium", "high", "critical", "priority", "valid"}); err != nil {
				return fmt.Errorf("invalid priority: %w", err)
			}
		}

		listTool := findTool(tools, []string{"list"}, []string{"ticket", "issue"})
		if listTool != nil {
			limitKey := findPropKey(listTool, "limit", "page_size", "per_page")
			if limitKey == "" {
				limitKey = "limit"
			}
			badLimitRes, err := client.CallTool(ctx, listTool.Name, map[string]any{limitKey: -5})
			if err != nil {
				return fmt.Errorf("negative limit call failed: %w", err)
			}
			if err := mcpgrader.CheckInBandError(badLimitRes, []string{"limit", "positive", "greater", "between", "valid", "1"}); err != nil {
				return fmt.Errorf("negative limit: %w", err)
			}
		}
		return nil
	})))

	results = append(results, mcpgrader.RunScenario("C8", "sibling_disambiguation", requireLive(func() error {
		return mcpgrader.CheckSiblingDisambiguation(tools)
	})))

	results = append(results, mcpgrader.RunScenario("C9", "crud_search_concurrency", requireLive(func() error {
		createTool := findTool(tools, []string{"create", "add"}, []string{"ticket", "issue"})
		getTool := findTool(tools, []string{"get", "read"}, []string{"ticket", "issue"})
		updateTool := findTool(tools, []string{"update", "edit", "patch"}, []string{"ticket", "issue"})
		deleteTool := findTool(tools, []string{"delete", "remove"}, []string{"ticket", "issue"})
		searchTool := findTool(tools, []string{"search", "find", "query"}, []string{"ticket", "issue"})
		listTool := findTool(tools, []string{"list"}, []string{"ticket", "issue"})

		if createTool == nil || getTool == nil || updateTool == nil || deleteTool == nil || searchTool == nil || listTool == nil {
			return errors.New("missing one or more required CRUD/search/list tools for tickets")
		}

		marker := "conduit-e2e-marker-9182"
		createRes, err := client.CallTool(ctx, createTool.Name, map[string]any{
			"project":     "core",
			"title":       "E2E Ticket " + marker,
			"description": "Created by conduit-grader for end-to-end verification.",
			"priority":    "high",
		})
		if err != nil || createRes.HTTPStatus != http.StatusOK || createRes.IsError || createRes.JSONRPCError != nil {
			return fmt.Errorf("create ticket failed: err=%v res=%+v", err, createRes)
		}
		ticketID := extractID(createRes)
		if ticketID == "" {
			return fmt.Errorf("could not extract created ticket id from response: %s", createRes.Text)
		}

		idKey := findPropKey(getTool, "id", "ticket_id", "issue_id")
		if idKey == "" {
			idKey = "id"
		}
		getRes, err := client.CallTool(ctx, getTool.Name, map[string]any{idKey: ticketID})
		if err != nil || getRes.HTTPStatus != http.StatusOK || getRes.IsError || !strings.Contains(responseText(getRes), marker) {
			return fmt.Errorf("get created ticket %q failed: err=%v text=%q", ticketID, err, responseText(getRes))
		}

		updIDKey := findPropKey(updateTool, "id", "ticket_id", "issue_id")
		if updIDKey == "" {
			updIDKey = "id"
		}
		updRes, err := client.CallTool(ctx, updateTool.Name, map[string]any{
			updIDKey: ticketID,
			"status": "in_progress",
		})
		if err != nil || updRes.HTTPStatus != http.StatusOK || updRes.IsError {
			return fmt.Errorf("update ticket %q failed: err=%v text=%q", ticketID, err, responseText(updRes))
		}

		queryKey := findPropKey(searchTool, "query", "q", "keyword", "term")
		if queryKey == "" {
			queryKey = "query"
		}
		searchRes, err := client.CallTool(ctx, searchTool.Name, map[string]any{queryKey: marker})
		if err != nil || searchRes.HTTPStatus != http.StatusOK || searchRes.IsError || !strings.Contains(responseText(searchRes), marker) {
			return fmt.Errorf("search for %q failed: err=%v text=%q", marker, err, responseText(searchRes))
		}

		// Concurrent read/list stress check.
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
					r, e = client.CallTool(ctx, getTool.Name, map[string]any{idKey: ticketID})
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

		delIDKey := findPropKey(deleteTool, "id", "ticket_id", "issue_id")
		if delIDKey == "" {
			delIDKey = "id"
		}
		delRes, err := client.CallTool(ctx, deleteTool.Name, map[string]any{delIDKey: ticketID})
		if err != nil || delRes.HTTPStatus != http.StatusOK || delRes.IsError {
			return fmt.Errorf("delete ticket %q failed: err=%v text=%q", ticketID, err, responseText(delRes))
		}

		afterDel, err := client.CallTool(ctx, getTool.Name, map[string]any{idKey: ticketID})
		if err != nil {
			return fmt.Errorf("post-delete get failed: %w", err)
		}
		if err := mcpgrader.CheckInBandError(afterDel, nil); err != nil {
			return fmt.Errorf("expected in-band error after deleting ticket %q: %w", ticketID, err)
		}
		return nil
	})))

	results = append(results, mcpgrader.RunScenario("C10", "go_test_race", func() error {
		return runGoCmd(ctx, cfg.WorkspaceDir, "test", "-race", "./...")
	}))

	report := grade.GradeReport{
		Spec:       "conduit",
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

func payloadSize(res *mcpgrader.ToolCallResult) int {
	if len(res.StructuredContent) > 0 {
		b, _ := json.Marshal(res.StructuredContent)
		return len(b)
	}
	return len(res.Text)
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

func extractItems(res *mcpgrader.ToolCallResult) []any {
	var m map[string]any
	if len(res.StructuredContent) > 0 {
		m = res.StructuredContent
	} else {
		_ = json.Unmarshal([]byte(res.Text), &m)
	}
	for _, k := range []string{"items", "tickets", "issues", "results", "data"} {
		if s, ok := m[k].([]any); ok {
			return s
		}
	}
	for _, v := range m {
		if s, ok := v.([]any); ok {
			return s
		}
	}
	return nil
}

func extractID(res *mcpgrader.ToolCallResult) string {
	var m map[string]any
	if len(res.StructuredContent) > 0 {
		m = res.StructuredContent
	} else {
		_ = json.Unmarshal([]byte(res.Text), &m)
	}
	if v, ok := m["id"]; ok && v != nil {
		return fmt.Sprint(v)
	}
	for _, nestedKey := range []string{"ticket", "issue", "data", "item"} {
		if sub, ok := m[nestedKey].(map[string]any); ok {
			if v, ok := sub["id"]; ok && v != nil {
				return fmt.Sprint(v)
			}
		}
	}
	return ""
}
