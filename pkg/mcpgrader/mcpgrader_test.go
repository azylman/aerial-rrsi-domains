package mcpgrader

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func boolPtr(b bool) *bool { return &b }

type listItemsInput struct {
	Cursor string `json:"cursor,omitempty" jsonschema:"Opaque pagination cursor returned by a previous call"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum number of items to return per page (default 20)"`
}

type getItemInput struct {
	ID string `json:"id" jsonschema:"Unique identifier of the item to retrieve"`
}

type deleteItemInput struct {
	ID string `json:"id" jsonschema:"Unique identifier of the item to permanently delete"`
}

type badOmitemptyInput struct {
	ID string `json:"id,omitempty" jsonschema:"Accidentally optional ID"`
}

type listItemsOutput struct {
	Items      []map[string]string `json:"items"`
	TotalCount int                 `json:"total_count"`
	HasMore    bool                `json:"has_more"`
	NextCursor string              `json:"next_cursor,omitempty"`
}

func newTestMCPServer(t *testing.T, jsonResponse bool) *httptest.Server {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "test-mcp", Version: "1.0.0"}, nil)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "demo_list_items",
		Description: "List items with cursor pagination and summary fields. Use demo_get_item to fetch full details for a single item.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
		},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in listItemsInput) (*mcp.CallToolResult, listItemsOutput, error) {
		start := 0
		if in.Cursor != "" {
			if n, err := strconv.Atoi(in.Cursor); err == nil {
				start = n
			}
		}
		limit := in.Limit
		if limit <= 0 || limit > 20 {
			limit = 20
		}
		total := 60
		end := start + limit
		if end > total {
			end = total
		}
		items := make([]map[string]string, 0, end-start)
		for i := start; i < end; i++ {
			items = append(items, map[string]string{
				"id":   fmt.Sprintf("item-%03d", i),
				"name": fmt.Sprintf("Item %d", i),
			})
		}
		out := listItemsOutput{
			Items:      items,
			TotalCount: total,
			HasMore:    end < total,
		}
		if out.HasMore {
			out.NextCursor = strconv.Itoa(end)
		}
		raw, _ := json.Marshal(out)
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
		}, out, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "demo_get_item",
		Description: "Retrieve a single item by ID. Use demo_list_items instead to browse available item IDs.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
		},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in getItemInput) (*mcp.CallToolResult, map[string]any, error) {
		if in.ID == "missing" {
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: "item \"missing\" not found; call demo_list_items to inspect valid IDs"}},
			}, nil, nil
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(`{"id":%q}`, in.ID)}},
		}, map[string]any{"id": in.ID}, nil
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "demo_delete_item",
		Description: "Permanently remove an existing item by ID. This action is irreversible; verify with demo_get_item first.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(true),
			IdempotentHint:  true,
		},
	}, func(_ context.Context, _ *mcp.CallToolRequest, in deleteItemInput) (*mcp.CallToolResult, map[string]any, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(`{"deleted":%q}`, in.ID)}},
		}, map[string]any{"deleted": in.ID}, nil
	})

	handler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{
		JSONResponse: jsonResponse,
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", handler)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestClient_JSONAndSSEFraming(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		jsonResponse bool
	}{
		{name: "json_response", jsonResponse: true},
		{name: "sse_response", jsonResponse: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestMCPServer(t, tc.jsonResponse)
			client := NewClient(ts.URL)
			ctx := context.Background()

			if err := client.Initialize(ctx); err != nil {
				t.Fatalf("Initialize failed: %v", err)
			}
			if client.SessionID() == "" {
				t.Fatal("expected non-empty Mcp-Session-Id after Initialize")
			}

			tools, err := client.ListTools(ctx)
			if err != nil {
				t.Fatalf("ListTools failed: %v", err)
			}
			if len(tools) != 3 {
				t.Fatalf("expected 3 tools, got %d", len(tools))
			}

			if err := CheckServicePrefixedNames(tools, "demo"); err != nil {
				t.Fatalf("CheckServicePrefixedNames failed: %v", err)
			}
			if err := CheckToolAnnotations(tools); err != nil {
				t.Fatalf("CheckToolAnnotations failed: %v", err)
			}
			if err := CheckRequiredSchemaFields(tools); err != nil {
				t.Fatalf("CheckRequiredSchemaFields failed: %v", err)
			}
			if err := CheckSiblingDisambiguation(tools); err != nil {
				t.Fatalf("CheckSiblingDisambiguation failed: %v", err)
			}
			if err := CheckPagination(ctx, client, "demo_list_items", 60, 50); err != nil {
				t.Fatalf("CheckPagination failed: %v", err)
			}

			errResp, err := client.CallTool(ctx, "demo_get_item", map[string]any{"id": "missing"})
			if err != nil {
				t.Fatalf("CallTool failed: %v", err)
			}
			if err := CheckInBandError(errResp, []string{"demo_list_items", "not found"}); err != nil {
				t.Fatalf("CheckInBandError failed: %v", err)
			}
		})
	}
}

func TestCheckRequiredSchemaFields_OmitemptyFailure(t *testing.T) {
	t.Parallel()
	srv := mcp.NewServer(&mcp.Implementation{Name: "bad-schema", Version: "1.0.0"}, nil)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "demo_get_item",
		Description: "Retrieve a single item by ID instead of listing all items.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
		},
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ badOmitemptyInput) (*mcp.CallToolResult, map[string]any, error) {
		return &mcp.CallToolResult{}, map[string]any{}, nil
	})

	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{JSONResponse: true}))
	defer ts.Close()

	client := NewClient(ts.URL)
	ctx := context.Background()
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if err := CheckRequiredSchemaFields(tools); err == nil {
		t.Fatal("expected CheckRequiredSchemaFields to fail when id has omitempty")
	}
}

func TestEvaluators_FailureCases(t *testing.T) {
	t.Parallel()

	t.Run("bare_generic_name", func(t *testing.T) {
		t.Parallel()
		err := CheckServicePrefixedNames([]Tool{{Name: "list"}}, "demo")
		if err == nil {
			t.Fatal("expected error for bare generic tool name")
		}
	})

	t.Run("wrong_annotations", func(t *testing.T) {
		t.Parallel()
		err := CheckToolAnnotations([]Tool{
			{
				Name: "demo_delete_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:    boolPtr(true),
					DestructiveHint: boolPtr(false),
					IdempotentHint:  boolPtr(true),
				},
			},
		})
		if err == nil {
			t.Fatal("expected error for delete tool marked readOnlyHint=true")
		}
	})

	t.Run("http_500_instead_of_inband_error", func(t *testing.T) {
		t.Parallel()
		err := CheckInBandError(&ToolCallResult{
			HTTPStatus: http.StatusInternalServerError,
			RawBody:    "internal server error",
		}, []string{"retry"})
		if err == nil {
			t.Fatal("expected CheckInBandError to fail on HTTP 500")
		}
	})

	t.Run("three_word_stub_descriptions", func(t *testing.T) {
		t.Parallel()
		err := CheckSiblingDisambiguation([]Tool{
			{Name: "demo_list_items", Description: "List all items"},
			{Name: "demo_get_item", Description: "Get an item"},
		})
		if err == nil {
			t.Fatal("expected CheckSiblingDisambiguation to reject 3-word stubs")
		}
	})
}

func TestCheckToolAnnotations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		tool    Tool
		wantErr bool
	}{
		{
			name: "read_only_omitted_destructive_hint_passes",
			tool: Tool{
				Name: "demo_get_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:   boolPtr(true),
					IdempotentHint: boolPtr(true),
				},
			},
			wantErr: false,
		},
		{
			name: "read_only_false_destructive_hint_passes",
			tool: Tool{
				Name: "demo_list_items",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:    boolPtr(true),
					DestructiveHint: boolPtr(false),
					IdempotentHint:  boolPtr(true),
				},
			},
			wantErr: false,
		},
		{
			name: "read_only_true_destructive_hint_fails",
			tool: Tool{
				Name: "demo_get_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:    boolPtr(true),
					DestructiveHint: boolPtr(true),
					IdempotentHint:  boolPtr(true),
				},
			},
			wantErr: true,
		},
		{
			name: "read_action_with_readonly_false_fails",
			tool: Tool{
				Name: "demo_get_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:   boolPtr(false),
					IdempotentHint: boolPtr(true),
				},
			},
			wantErr: true,
		},
		{
			name: "unknown_action_read_only_omitted_destructive_hint_passes",
			tool: Tool{
				Name: "demo_preview_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:   boolPtr(true),
					IdempotentHint: boolPtr(true),
				},
			},
			wantErr: false,
		},
		{
			name: "unknown_action_read_only_true_destructive_hint_fails",
			tool: Tool{
				Name: "demo_preview_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:    boolPtr(true),
					DestructiveHint: boolPtr(true),
					IdempotentHint:  boolPtr(true),
				},
			},
			wantErr: true,
		},
		{
			name: "mutating_omitted_destructive_hint_fails",
			tool: Tool{
				Name: "demo_create_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:   boolPtr(false),
					IdempotentHint: boolPtr(false),
				},
			},
			wantErr: true,
		},
		{
			name: "mutating_explicit_destructive_false_passes",
			tool: Tool{
				Name: "demo_create_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(false),
					IdempotentHint:  boolPtr(false),
				},
			},
			wantErr: false,
		},
		{
			name: "destructive_omitted_destructive_hint_fails",
			tool: Tool{
				Name: "demo_delete_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:   boolPtr(false),
					IdempotentHint: boolPtr(true),
				},
			},
			wantErr: true,
		},
		{
			name: "destructive_explicit_destructive_true_passes",
			tool: Tool{
				Name: "demo_delete_item",
				Annotations: &ToolAnnotations{
					ReadOnlyHint:    boolPtr(false),
					DestructiveHint: boolPtr(true),
					IdempotentHint:  boolPtr(true),
				},
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := CheckToolAnnotations([]Tool{tc.tool})
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected no error for %s, got: %v", tc.name, err)
			}
		})
	}
}

func TestCheckNoMapAnyToolHandlers(t *testing.T) {
	t.Parallel()

	t.Run("typed_struct_passes", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := `package main
import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)
type GetInput struct { ID string }
func register(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{Name: "svc_get_item"}, func(ctx context.Context, req *mcp.CallToolRequest, in GetInput) (*mcp.CallToolResult, any, error) {
		return nil, nil, nil
	})
}
`
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := CheckNoMapAnyToolHandlers(dir); err != nil {
			t.Fatalf("expected typed struct handler to pass, got: %v", err)
		}
	})

	t.Run("map_string_any_inline_fails", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := `package main
import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)
func register(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{Name: "svc_get_item"}, func(ctx context.Context, req *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
		return nil, nil, nil
	})
}
`
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := CheckNoMapAnyToolHandlers(dir); err == nil {
			t.Fatal("expected CheckNoMapAnyToolHandlers to fail on map[string]any")
		}
	})

	t.Run("map_string_interface_named_handler_fails", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := `package main
import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)
func handleGet(ctx context.Context, req *mcp.CallToolRequest, in map[string]interface{}) (*mcp.CallToolResult, any, error) {
	return nil, nil, nil
}
func register(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{Name: "svc_get_item"}, handleGet)
}
`
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := CheckNoMapAnyToolHandlers(dir); err == nil {
			t.Fatal("expected CheckNoMapAnyToolHandlers to fail on named map[string]interface{} handler")
		}
	})
}
