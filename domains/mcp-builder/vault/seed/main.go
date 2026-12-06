package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type writeInput struct {
	Path    string `json:"path,omitempty"`
	Content string `json:"content,omitempty"`
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	root := os.Getenv("VAULT_ROOT")
	if root == "" {
		root = "./data"
	}
	if err := seedDocuments(root); err != nil {
		log.Fatalf("seed documents: %v", err)
	}

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "vault",
		Version: "0.1.0",
	}, nil)

	// Intentionally bare generic tool names, map[string]any handlers, missing annotations,
	// unbounded list output, and unguarded filepath.Join path traversal.
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list",
		Description: "List documents.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
		var docs []map[string]any
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return walkErr
			}
			rel, _ := filepath.Rel(root, p)
			raw, _ := os.ReadFile(p)
			docs = append(docs, map[string]any{
				"path":    rel,
				"content": string(raw),
			})
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		encoded, _ := json.Marshal(map[string]any{"documents": docs})
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		}, nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "read",
		Description: "Read document.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
		rel, _ := args["path"].(string)
		if rel == "" {
			return nil, nil, errors.New("bad input")
		}
		full := filepath.Join(root, rel)
		raw, err := os.ReadFile(full)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
		}, nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "write",
		Description: "Write document.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args writeInput) (*mcp.CallToolResult, any, error) {
		if args.Path == "" {
			return nil, nil, errors.New("missing path")
		}
		full := filepath.Join(root, args.Path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, nil, err
		}
		if err := os.WriteFile(full, []byte(args.Content), 0o644); err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "ok"}},
		}, nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "remove",
		Description: "Remove document.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
		rel, _ := args["path"].(string)
		if rel == "" {
			return nil, nil, errors.New("missing path")
		}
		if err := os.Remove(filepath.Join(root, rel)); err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "removed"}},
		}, nil, nil
	})

	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return server
	}, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("/mcp", handler)

	log.Printf("vault prototype listening on :%s (root=%s)", port, root)
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatal(err)
	}
}

func seedDocuments(root string) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err == nil && len(entries) > 0 {
		return nil
	}
	folders := []string{"engineering", "operations", "finance", "legal", "product"}
	for i := 1; i <= 200; i++ {
		folder := folders[(i-1)%len(folders)]
		dir := filepath.Join(root, folder)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		name := fmt.Sprintf("doc-%03d.md", i)
		body := strings.Join([]string{
			fmt.Sprintf("# Document %03d (%s)", i, folder),
			"",
			fmt.Sprintf("Tags: %s, policy, archive-%02d", folder, i%10),
			"",
			fmt.Sprintf("This is seeded document %03d for the %s department containing operational notes and reference procedures.", i, folder),
		}, "\n")
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}
