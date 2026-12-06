package grader

import (
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/mcpgrader"
)

func TestFindVaultTools(t *testing.T) {
	t.Parallel()
	tools := []mcpgrader.Tool{
		{
			Name: "vault_list_documents",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"limit": map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name: "vault_read_document",
			InputSchema: map[string]any{
				"properties": map[string]any{
					"path": map[string]any{"type": "string"},
				},
			},
		},
	}

	if got := findTool(tools, []string{"list"}, []string{"doc", "file"}); got == nil || got.Name != "vault_list_documents" {
		t.Fatalf("expected vault_list_documents, got %+v", got)
	}
	readTool := findTool(tools, []string{"read", "get"}, []string{"doc", "file"})
	if readTool == nil || readTool.Name != "vault_read_document" {
		t.Fatalf("expected vault_read_document, got %+v", readTool)
	}
	if got := findPropKey(readTool, "path", "file_path"); got != "path" {
		t.Fatalf("expected path, got %q", got)
	}
}
