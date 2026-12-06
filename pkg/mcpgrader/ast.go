package mcpgrader

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
)

// CheckNoMapAnyToolHandlers scans non-test Go source files in workspaceDir using go/parser
// and go/ast to verify that mcp.AddTool handlers use typed Go structs rather than
// map[string]any or map[string]interface{} as their input argument type.
func CheckNoMapAnyToolHandlers(workspaceDir string) error {
	fset := token.NewFileSet()
	var parsedFiles []*ast.File
	funcDecls := make(map[string]*ast.FuncDecl)
	typeAliases := make(map[string]ast.Expr)

	err := filepath.WalkDir(workspaceDir, func(path string, d fs.DirEntry, walkErr error) error {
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
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		parsedFiles = append(parsedFiles, file)
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name != nil {
					funcDecls[d.Name.Name] = d
				}
			case *ast.GenDecl:
				if d.Tok == token.TYPE {
					for _, spec := range d.Specs {
						if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name != nil {
							typeAliases[ts.Name.Name] = ts.Type
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(parsedFiles) == 0 {
		return errors.New("no non-test .go files found in workspace")
	}

	var violations []string
	for _, file := range parsedFiles {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			isAddTool, typeArgs := matchAddToolCall(call.Fun)
			if !isAddTool {
				return true
			}
			pos := fset.Position(call.Pos())

			// Check explicit generic type arguments (e.g. mcp.AddTool[map[string]any, Out](...)).
			if len(typeArgs) > 0 && isMapStringAny(typeArgs[0], typeAliases) {
				violations = append(violations, fmt.Sprintf("%s:%d uses map[string]any type argument in AddTool", filepath.Base(pos.Filename), pos.Line))
				return true
			}

			// Check handler argument (3rd argument to mcp.AddTool(server, tool, handler)).
			if len(call.Args) >= 3 {
				if badType := inspectHandlerArg(call.Args[2], funcDecls, typeAliases); badType != "" {
					violations = append(violations, fmt.Sprintf("%s:%d AddTool handler uses %s input type", filepath.Base(pos.Filename), pos.Line, badType))
				}
			}
			return true
		})
	}

	if len(violations) > 0 {
		return errors.New(strings.Join(violations, "; "))
	}
	return nil
}

func matchAddToolCall(fun ast.Expr) (bool, []ast.Expr) {
	switch f := fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel != nil && f.Sel.Name == "AddTool", nil
	case *ast.IndexExpr:
		ok, _ := matchAddToolCall(f.X)
		return ok, []ast.Expr{f.Index}
	case *ast.IndexListExpr:
		ok, _ := matchAddToolCall(f.X)
		return ok, f.Indices
	default:
		return false, nil
	}
}

func inspectHandlerArg(arg ast.Expr, funcDecls map[string]*ast.FuncDecl, typeAliases map[string]ast.Expr) string {
	switch h := arg.(type) {
	case *ast.FuncLit:
		return checkHandlerFuncType(h.Type, typeAliases)
	case *ast.Ident:
		if decl, ok := funcDecls[h.Name]; ok {
			return checkHandlerFuncType(decl.Type, typeAliases)
		}
	case *ast.SelectorExpr:
		if h.Sel != nil {
			if decl, ok := funcDecls[h.Sel.Name]; ok {
				return checkHandlerFuncType(decl.Type, typeAliases)
			}
		}
	}
	return ""
}

func checkHandlerFuncType(ft *ast.FuncType, typeAliases map[string]ast.Expr) string {
	if ft == nil || ft.Params == nil {
		return ""
	}
	var paramTypes []ast.Expr
	for _, field := range ft.Params.List {
		if len(field.Names) == 0 {
			paramTypes = append(paramTypes, field.Type)
			continue
		}
		for range field.Names {
			paramTypes = append(paramTypes, field.Type)
		}
	}
	// mcp.AddTool handler signature: func(ctx context.Context, req *mcp.CallToolRequest, input In) (...)
	if len(paramTypes) >= 3 && isMapStringAny(paramTypes[2], typeAliases) {
		return "map[string]any"
	}
	return ""
}

func isMapStringAny(expr ast.Expr, typeAliases map[string]ast.Expr) bool {
	return isMapStringAnyDepth(expr, typeAliases, 0)
}

func isMapStringAnyDepth(expr ast.Expr, typeAliases map[string]ast.Expr, depth int) bool {
	if expr == nil || depth > 4 {
		return false
	}
	switch t := expr.(type) {
	case *ast.StarExpr:
		return isMapStringAnyDepth(t.X, typeAliases, depth+1)
	case *ast.Ident:
		if underlying, ok := typeAliases[t.Name]; ok {
			return isMapStringAnyDepth(underlying, typeAliases, depth+1)
		}
		return false
	case *ast.MapType:
		keyIdent, ok := t.Key.(*ast.Ident)
		if !ok || keyIdent.Name != "string" {
			return false
		}
		switch v := t.Value.(type) {
		case *ast.Ident:
			return v.Name == "any"
		case *ast.InterfaceType:
			return v.Methods == nil || len(v.Methods.List) == 0
		}
	}
	return false
}
