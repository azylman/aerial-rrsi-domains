package grader

import (
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/mcpgrader"
)

func TestFindToolAndPropKey(t *testing.T) {
	t.Parallel()
	tools := []mcpgrader.Tool{
		{
			Name: "conduit_list_tickets",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"limit":  map[string]any{"type": "integer"},
					"fields": map[string]any{"type": "array"},
				},
			},
		},
		{
			Name: "conduit_get_ticket",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"ticket_id": map[string]any{"type": "string"},
				},
			},
		},
	}

	listTool := findTool(tools, []string{"list"}, []string{"ticket", "issue"})
	if listTool == nil || listTool.Name != "conduit_list_tickets" {
		t.Fatalf("expected conduit_list_tickets, got %+v", listTool)
	}
	if got := findPropKey(listTool, "fields", "select"); got != "fields" {
		t.Fatalf("expected fields, got %q", got)
	}

	getTool := findTool(tools, []string{"get"}, []string{"ticket"})
	if getTool == nil || getTool.Name != "conduit_get_ticket" {
		t.Fatalf("expected conduit_get_ticket, got %+v", getTool)
	}
	if got := findPropKey(getTool, "id", "ticket_id"); got != "ticket_id" {
		t.Fatalf("expected ticket_id, got %q", got)
	}
}

func TestExtractID(t *testing.T) {
	t.Parallel()
	res := &mcpgrader.ToolCallResult{
		Text: `{"ticket":{"id":"COND-151","title":"Test"}}`,
	}
	if got := extractID(res); got != "COND-151" {
		t.Fatalf("expected COND-151, got %q", got)
	}
}
