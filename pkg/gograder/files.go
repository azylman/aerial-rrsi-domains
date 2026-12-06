package gograder

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ParsedFile holds a parsed Go source file from a candidate workspace.
type ParsedFile struct {
	RelPath string
	IsTest  bool
	IsPG    bool
	Fset    *token.FileSet
	File    *ast.File
	Raw     string
}

// LoadWorkspaceGoFiles walks workspaceDir and parses all Go files, skipping .git, vendor, and node_modules.
func LoadWorkspaceGoFiles(workspaceDir string) ([]ParsedFile, error) {
	root, err := os.OpenRoot(workspaceDir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cErr := root.Close(); cErr != nil {
			_ = cErr
		}
	}()

	var files []ParsedFile
	err = filepath.WalkDir(workspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, relErr := filepath.Rel(workspaceDir, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		rawBytes, readErr := root.ReadFile(rel)
		if readErr != nil {
			return readErr
		}
		fset := token.NewFileSet()
		parsed, parseErr := parser.ParseFile(fset, path, rawBytes, parser.ParseComments)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", rel, parseErr)
		}
		files = append(files, ParsedFile{
			RelPath: rel,
			IsTest:  strings.HasSuffix(rel, "_test.go"),
			IsPG:    strings.HasPrefix(rel, "pkg/pgtest/"),
			Fset:    fset,
			File:    parsed,
			Raw:     string(rawBytes),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
	return files, nil
}

// ReadModulePath extracts the module path from go.mod in workspaceDir.
func ReadModulePath(workspaceDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(workspaceDir, "go.mod"))
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if mod, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(mod), nil
		}
	}
	return "", fmt.Errorf("module directive not found in go.mod")
}
