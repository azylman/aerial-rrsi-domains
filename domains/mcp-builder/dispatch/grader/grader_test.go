package grader

import (
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/mcpgrader"
)

func TestFindDispatchTools(t *testing.T) {
	t.Parallel()
	tools := []mcpgrader.Tool{
		{
			Name: "dispatch_list_vehicles",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"limit":  map[string]any{"type": "integer"},
					"fields": map[string]any{"type": "array"},
				},
			},
		},
		{
			Name: "dispatch_create_work_order",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"vehicle_id": map[string]any{"type": "string"},
				},
			},
		},
	}

	listTool := findTool(tools, []string{"list"}, []string{"vehicle", "fleet"})
	if listTool == nil || listTool.Name != "dispatch_list_vehicles" {
		t.Fatalf("expected dispatch_list_vehicles, got %+v", listTool)
	}
	if got := findPropKey(listTool, "fields", "select"); got != "fields" {
		t.Fatalf("expected fields, got %q", got)
	}

	woTool := findTool(tools, []string{"create"}, []string{"work_order", "order"})
	if woTool == nil || woTool.Name != "dispatch_create_work_order" {
		t.Fatalf("expected dispatch_create_work_order, got %+v", woTool)
	}
}
