package mcpgrader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

var (
	snakeCaseRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

	bareGenericNames = map[string]struct{}{
		"list": {}, "get": {}, "create": {}, "read": {}, "write": {},
		"delete": {}, "remove": {}, "update": {}, "search": {}, "find": {},
		"add": {}, "set": {}, "put": {}, "post": {}, "patch": {},
	}

	readOnlyActions = map[string]struct{}{
		"list": {}, "get": {}, "search": {}, "find": {}, "read": {},
		"query": {}, "describe": {}, "inspect": {}, "lookup": {}, "fetch": {},
		"count": {}, "stats": {}, "status": {}, "check": {}, "verify": {},
	}

	destructiveActions = map[string]struct{}{
		"delete": {}, "remove": {}, "purge": {}, "destroy": {}, "drop": {},
		"revoke": {}, "wipe": {}, "prune": {}, "clear": {}, "cancel": {},
	}

	mutatingActions = map[string]struct{}{
		"create": {}, "add": {}, "update": {}, "edit": {}, "patch": {},
		"set": {}, "put": {}, "write": {}, "rotate": {}, "upsert": {},
		"assign": {}, "move": {}, "transition": {}, "close": {}, "reopen": {},
		"approve": {}, "reject": {},
	}

	mandatoryInputActions = map[string]struct{}{
		"get": {}, "create": {}, "update": {}, "delete": {}, "remove": {},
		"read": {}, "write": {}, "set": {}, "put": {}, "patch": {},
		"rotate": {}, "revoke": {}, "purge": {}, "add": {}, "assign": {},
	}
)

// CheckServicePrefixedNames verifies snake_case naming with {service}_{action}_{resource}
// structure and rejects bare generic tool names.
func CheckServicePrefixedNames(tools []Tool, expectedPrefix string) error {
	if len(tools) == 0 {
		return errors.New("no tools returned by tools/list")
	}
	var errs []string
	for _, t := range tools {
		name := t.Name
		if !snakeCaseRe.MatchString(name) {
			errs = append(errs, fmt.Sprintf("%q is not snake_case", name))
			continue
		}
		if _, generic := bareGenericNames[name]; generic {
			errs = append(errs, fmt.Sprintf("%q is a bare generic name", name))
			continue
		}
		if expectedPrefix != "" && !strings.HasPrefix(name, expectedPrefix+"_") {
			errs = append(errs, fmt.Sprintf("%q missing required prefix %q", name, expectedPrefix+"_"))
			continue
		}
		parts := strings.Split(name, "_")
		nonEmpty := 0
		for _, p := range parts {
			if p != "" {
				nonEmpty++
			}
		}
		if nonEmpty < 3 {
			errs = append(errs, fmt.Sprintf("%q does not follow {service}_{action}_{resource} structure", name))
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// CheckToolAnnotations verifies every tool defines readOnlyHint and idempotentHint
// with semantics matching the tool's action, and requires destructiveHint on
// non-read-only tools (allowing it to be omitted or false on read-only tools per
// the MCP spec and go-sdk/mcp.ToolAnnotations).
func CheckToolAnnotations(tools []Tool) error {
	if len(tools) == 0 {
		return errors.New("no tools returned by tools/list")
	}
	var errs []string
	for _, t := range tools {
		if t.Annotations == nil {
			errs = append(errs, fmt.Sprintf("%q missing annotations", t.Name))
			continue
		}
		if t.Annotations.ReadOnlyHint == nil || t.Annotations.IdempotentHint == nil {
			errs = append(errs, fmt.Sprintf("%q must set readOnlyHint and idempotentHint", t.Name))
			continue
		}
		ro := *t.Annotations.ReadOnlyHint
		action := extractActionSegment(t.Name)
		_, isRead := readOnlyActions[action]
		_, isDest := destructiveActions[action]
		_, isMut := mutatingActions[action]

		switch {
		case isRead:
			dest := t.Annotations.DestructiveHint != nil && *t.Annotations.DestructiveHint
			if !ro || dest {
				errs = append(errs, fmt.Sprintf("%q is a read tool but has readOnlyHint=%v destructiveHint=%v", t.Name, ro, dest))
			}
		case isDest:
			if t.Annotations.DestructiveHint == nil {
				errs = append(errs, fmt.Sprintf("%q is a destructive tool and must set destructiveHint=true", t.Name))
				continue
			}
			dest := *t.Annotations.DestructiveHint
			if !dest || ro {
				errs = append(errs, fmt.Sprintf("%q is a destructive tool but has readOnlyHint=%v destructiveHint=%v", t.Name, ro, dest))
			}
		case isMut:
			if ro {
				errs = append(errs, fmt.Sprintf("%q is a mutating tool but has readOnlyHint=true", t.Name))
				continue
			}
			if t.Annotations.DestructiveHint == nil {
				errs = append(errs, fmt.Sprintf("%q is a mutating tool and must set destructiveHint", t.Name))
			}
		case ro:
			if t.Annotations.DestructiveHint != nil && *t.Annotations.DestructiveHint {
				errs = append(errs, fmt.Sprintf("%q has readOnlyHint=true but destructiveHint=true", t.Name))
			}
		default:
			if t.Annotations.DestructiveHint == nil {
				errs = append(errs, fmt.Sprintf("%q is non-read-only and must set destructiveHint", t.Name))
			}
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// CheckRequiredSchemaFields inspects each tool's inputSchema for explicit required arrays
// on mandatory-input tools and non-empty descriptions on all schema properties.
func CheckRequiredSchemaFields(tools []Tool) error {
	if len(tools) == 0 {
		return errors.New("no tools returned by tools/list")
	}
	var errs []string
	for _, t := range tools {
		if t.InputSchema == nil {
			errs = append(errs, fmt.Sprintf("%q missing inputSchema", t.Name))
			continue
		}
		action := extractActionSegment(t.Name)
		if _, mandatory := mandatoryInputActions[action]; mandatory {
			reqSlice := toStringSlice(t.InputSchema["required"])
			if len(reqSlice) == 0 {
				errs = append(errs, fmt.Sprintf("%q has no required fields in inputSchema", t.Name))
			}
		}
		if props, ok := t.InputSchema["properties"].(map[string]any); ok {
			for propName, rawProp := range props {
				propMap, ok := rawProp.(map[string]any)
				if !ok {
					continue
				}
				desc, _ := propMap["description"].(string)
				if strings.TrimSpace(desc) == "" {
					errs = append(errs, fmt.Sprintf("%q property %q missing description", t.Name, propName))
				}
			}
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// CheckInBandError asserts that a domain/validation error was returned in-band
// (HTTP 200, no JSON-RPC error, isError=true) with actionable guidance.
func CheckInBandError(resp *ToolCallResult, remediationTerms []string) error {
	if resp == nil {
		return errors.New("nil tool call result")
	}
	if resp.HTTPStatus != http.StatusOK {
		return fmt.Errorf("expected HTTP 200 for in-band tool error, got HTTP %d", resp.HTTPStatus)
	}
	if resp.JSONRPCError != nil {
		return fmt.Errorf("expected in-band isError=true, got JSON-RPC protocol error: %v", resp.JSONRPCError)
	}
	if !resp.IsError {
		return errors.New("expected isError=true on tool error response")
	}
	text := strings.TrimSpace(resp.Text)
	if text == "" {
		return errors.New("in-band error response has empty error text")
	}
	if len(remediationTerms) > 0 {
		lower := strings.ToLower(text)
		matched := false
		for _, term := range remediationTerms {
			if strings.Contains(lower, strings.ToLower(term)) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("in-band error text %q lacks actionable guidance (expected one of %v)", text, remediationTerms)
		}
	}
	return nil
}

// CheckPagination verifies bounded default page size, pagination metadata,
// and deterministic page-2 continuation with non-overlapping IDs.
func CheckPagination(ctx context.Context, client *Client, listToolName string, totalSeeded int, maxDefaultPage int) error {
	if maxDefaultPage <= 0 {
		maxDefaultPage = 50
	}
	res1, err := client.CallTool(ctx, listToolName, map[string]any{})
	if err != nil {
		return fmt.Errorf("page 1 call failed: %w", err)
	}
	if res1.HTTPStatus != http.StatusOK || res1.JSONRPCError != nil || res1.IsError {
		return fmt.Errorf("page 1 returned error (http=%d rpcErr=%v isError=%v text=%q)", res1.HTTPStatus, res1.JSONRPCError, res1.IsError, res1.Text)
	}

	payload1, err := extractPayloadMap(res1)
	if err != nil {
		return fmt.Errorf("page 1 payload parse failed: %w", err)
	}

	items1 := extractItemsSlice(payload1)
	if len(items1) == 0 {
		return errors.New("page 1 returned 0 items")
	}
	if len(items1) > maxDefaultPage {
		return fmt.Errorf("page 1 returned %d items, exceeding maxDefaultPage %d", len(items1), maxDefaultPage)
	}
	if totalSeeded > 0 && len(items1) >= totalSeeded {
		return fmt.Errorf("page 1 returned %d items, expected strictly fewer than totalSeeded %d", len(items1), totalSeeded)
	}

	if _, ok := firstPresentKey(payload1, "total_count", "total"); !ok {
		return errors.New("page 1 missing total_count/total metadata")
	}
	hasMoreVal, ok := payload1["has_more"]
	if !ok {
		return errors.New("page 1 missing has_more metadata")
	}
	hasMore, _ := hasMoreVal.(bool)
	if !hasMore {
		return errors.New("page 1 has_more is false despite more seeded records")
	}

	page2Args := map[string]any{}
	if nextCursor, ok := payload1["next_cursor"]; ok && nextCursor != nil && fmt.Sprint(nextCursor) != "" {
		page2Args["cursor"] = nextCursor
	} else if nextOffset, ok := payload1["next_offset"]; ok && nextOffset != nil {
		page2Args["offset"] = nextOffset
	} else {
		return errors.New("page 1 missing next_cursor or next_offset continuation token")
	}

	res2, err := client.CallTool(ctx, listToolName, page2Args)
	if err != nil {
		return fmt.Errorf("page 2 call failed: %w", err)
	}
	if res2.HTTPStatus != http.StatusOK || res2.JSONRPCError != nil || res2.IsError {
		return fmt.Errorf("page 2 returned error (http=%d rpcErr=%v isError=%v text=%q)", res2.HTTPStatus, res2.JSONRPCError, res2.IsError, res2.Text)
	}

	payload2, err := extractPayloadMap(res2)
	if err != nil {
		return fmt.Errorf("page 2 payload parse failed: %w", err)
	}
	items2 := extractItemsSlice(payload2)
	if len(items2) == 0 {
		return errors.New("page 2 returned 0 items")
	}

	seen := make(map[string]struct{}, len(items1))
	for _, it := range items1 {
		seen[itemIdentifier(it)] = struct{}{}
	}
	for _, it := range items2 {
		id := itemIdentifier(it)
		if _, dup := seen[id]; dup {
			return fmt.Errorf("page 2 contains overlapping item %q from page 1", id)
		}
	}
	return nil
}

// CheckSiblingDisambiguation verifies tool descriptions are substantive and clarify
// scope/boundaries relative to sibling tools rather than 3-word stubs.
func CheckSiblingDisambiguation(tools []Tool) error {
	if len(tools) == 0 {
		return errors.New("no tools returned by tools/list")
	}
	disambiguationCues := []string{
		"instead", "unlike", "use ", "rather than", "does not", "do not",
		"only ", "single", "paginated", "summary", "full ", "by id", "filter",
		"returns", "permanent", "irreversible", "existing", "new ",
	}
	var errs []string
	disambiguated := 0
	for _, t := range tools {
		desc := strings.TrimSpace(t.Description)
		words := strings.Fields(desc)
		if len(desc) < 25 || len(words) < 5 {
			errs = append(errs, fmt.Sprintf("%q description is too brief (%q)", t.Name, desc))
			continue
		}
		lower := strings.ToLower(desc)
		hasCue := false
		for _, cue := range disambiguationCues {
			if strings.Contains(lower, cue) {
				hasCue = true
				break
			}
		}
		if !hasCue {
			// Also count explicit references to any sibling tool name.
			for _, other := range tools {
				if other.Name != t.Name && strings.Contains(lower, strings.ToLower(other.Name)) {
					hasCue = true
					break
				}
			}
		}
		if hasCue {
			disambiguated++
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	minRequired := (len(tools) + 1) / 2
	if disambiguated < minRequired {
		return fmt.Errorf("only %d/%d tools clarify scope or boundaries relative to sibling tools", disambiguated, len(tools))
	}
	return nil
}

// RunScenario executes a check function and wraps its result into a grade.ScenarioResult.
func RunScenario(id, name string, fn func() error) grade.ScenarioResult {
	start := time.Now()
	err := fn()
	res := grade.ScenarioResult{
		ID:         id,
		Name:       name,
		Passed:     err == nil,
		DurationMS: time.Since(start).Milliseconds(),
	}
	if err != nil {
		res.Detail = err.Error()
	}
	return res
}

// WriteReport writes a standard grade.GradeReport JSON file to path.
func WriteReport(path, spec string, start time.Time, results []grade.ScenarioResult) error {
	report := grade.GradeReport{
		Spec:       spec,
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
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func extractActionSegment(toolName string) string {
	parts := strings.Split(toolName, "_")
	if len(parts) < 2 {
		return toolName
	}
	// Check second segment first ({service}_{action}_{resource}), then fall back to scanning segments.
	if isKnownAction(parts[1]) {
		return parts[1]
	}
	for _, p := range parts[1:] {
		if isKnownAction(p) {
			return p
		}
	}
	return parts[1]
}

func isKnownAction(s string) bool {
	if _, ok := readOnlyActions[s]; ok {
		return true
	}
	if _, ok := destructiveActions[s]; ok {
		return true
	}
	if _, ok := mutatingActions[s]; ok {
		return true
	}
	return false
}

func toStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func extractPayloadMap(res *ToolCallResult) (map[string]any, error) {
	if len(res.StructuredContent) > 0 {
		return res.StructuredContent, nil
	}
	if strings.TrimSpace(res.Text) == "" {
		return nil, errors.New("empty response text and structuredContent")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(res.Text), &m); err != nil {
		return nil, fmt.Errorf("response text is not a JSON object: %w", err)
	}
	return m, nil
}

func extractItemsSlice(payload map[string]any) []any {
	preferredKeys := []string{
		"items", "results", "data", "entries", "records",
		"secrets", "jobs", "tasks", "events", "channels", "messages", "pipelines",
	}
	for _, k := range preferredKeys {
		if s, ok := payload[k].([]any); ok {
			return s
		}
	}
	for _, v := range payload {
		if s, ok := v.([]any); ok {
			return s
		}
	}
	return nil
}

func firstPresentKey(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v, true
		}
	}
	return nil, false
}

func itemIdentifier(item any) string {
	if m, ok := item.(map[string]any); ok {
		for _, k := range []string{"id", "key", "name", "slug", "uuid"} {
			if v, ok := m[k]; ok && v != nil {
				return fmt.Sprint(v)
			}
		}
	}
	b, _ := json.Marshal(item)
	return string(b)
}
