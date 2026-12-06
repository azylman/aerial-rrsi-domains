package gograder

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	partTestRe = regexp.MustCompile(`_part\d+.*_test\.go$`)
	ddlRe      = regexp.MustCompile(`(?i)\b(CREATE|ALTER|DROP)\s+(UNIQUE\s+)?(TABLE|INDEX)\b`)
)

var bannedFilenames = map[string]bool{
	"helpers.go": true,
	"utils.go":   true,
	"common.go":  true,
	"types.go":   true,
	"pure.go":    true,
	"frozen.go":  true,
}

var bannedTestSuffixes = []string{
	"_Coverage",
	"_Branches",
	"_EdgeCases",
	"_Extra",
	"_More",
}

var bannedMockImports = []string{
	"sqlmock",
	"pgxmock",
	"sqlite",
}

var bannedMockMethods = map[string]bool{
	"AssertNumberOfCalls": true,
	"AssertCalled":        true,
	"Once":                true,
	"Times":               true,
}

var bannedHTTPHelpers = map[string]bool{
	"Get":      true,
	"Post":     true,
	"Head":     true,
	"PostForm": true,
}

var bannedTestingAssertionMethods = map[string]bool{
	"Fatal":  true,
	"Fatalf": true,
	"Error":  true,
	"Errorf": true,
}

// CheckPgtestUsage verifies real pkg/pgtest usage, zero integration build tags, and zero mock DB imports.
func CheckPgtestUsage(files []ParsedFile) (bool, string) {
	var (
		hasMain   bool
		hasNewDSN bool
		issues    []string
	)
	for _, pf := range files {
		fileIssues, fMain, fNewDSN := checkPgtestFile(pf)
		issues = append(issues, fileIssues...)
		hasMain = hasMain || fMain
		hasNewDSN = hasNewDSN || fNewDSN
	}
	if !hasMain {
		issues = append(issues, "no *_test.go calls pgtest.Main")
	}
	if !hasNewDSN {
		issues = append(issues, "no *_test.go calls pgtest.NewDSN")
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "pgtest.Main and pgtest.NewDSN verified with zero integration tags or DB mocks"
}

func checkPgtestFile(pf ParsedFile) (issues []string, hasMain, hasNewDSN bool) {
	if hasIntegrationBuildTag(pf.File) {
		issues = append(issues, pf.RelPath+": forbidden integration build tag")
	}
	for _, imp := range pf.File.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		lower := strings.ToLower(path)
		for _, banned := range bannedMockImports {
			if strings.Contains(lower, banned) {
				issues = append(issues, fmt.Sprintf("%s: forbidden DB mock import %q", pf.RelPath, path))
			}
		}
	}
	if !pf.IsTest || pf.IsPG {
		return issues, false, false
	}
	ast.Inspect(pf.File, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "pgtest" {
			return true
		}
		if sel.Sel.Name == "Main" {
			hasMain = true
		}
		if sel.Sel.Name == "NewDSN" {
			hasNewDSN = true
		}
		return true
	})
	return issues, hasMain, hasNewDSN
}

func hasIntegrationBuildTag(f *ast.File) bool {
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			text := strings.TrimSpace(c.Text)
			if strings.HasPrefix(text, "//go:build") && strings.Contains(text, "integration") {
				return true
			}
			if strings.HasPrefix(text, "// +build") && strings.Contains(text, "integration") {
				return true
			}
		}
	}
	return false
}

// CheckNoImperativeDDL verifies zero imperative DDL (TABLE or INDEX) in non-test Go string literals.
func CheckNoImperativeDDL(files []ParsedFile) (bool, string) {
	issues := make([]string, 0, len(files))
	for _, pf := range files {
		if pf.IsTest || pf.IsPG {
			continue
		}
		ast.Inspect(pf.File, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if ddlRe.MatchString(val) {
				pos := pf.Fset.Position(lit.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: imperative DDL in Go code", pf.RelPath, pos.Line))
			}
			return true
		})
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "zero imperative DDL statements in non-test Go files"
}

// CheckCanonicalLayout verifies canonical Go service layout.
func CheckCanonicalLayout(files []ParsedFile) (bool, string) {
	var (
		rootGoCount    int
		hasInternalSrc bool
		issues         []string
	)
	for _, pf := range files {
		base := filepath.Base(pf.RelPath)
		if !strings.Contains(pf.RelPath, "/") {
			rootGoCount++
		}
		if strings.HasPrefix(pf.RelPath, "internal/") && !pf.IsTest {
			hasInternalSrc = true
		}
		if bannedFilenames[base] || partTestRe.MatchString(base) {
			issues = append(issues, pf.RelPath+": banned grab-bag filename")
		}
	}
	if rootGoCount > 3 {
		issues = append(issues, fmt.Sprintf("root package main has %d .go files (max 3)", rootGoCount))
	}
	if !hasInternalSrc {
		issues = append(issues, "no domain source files found under internal/*")
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, fmt.Sprintf("canonical layout verified (root files=%d, internal/* present)", rootGoCount)
}

func packageLayer(internalPkg string) (int, bool) {
	switch internalPkg {
	case "config", "model":
		return 0, true
	case "store", "client", "clients":
		return 1, true
	case "service", "ticker", "prober", "mcp", "tools", "evaluator":
		return 2, true
	case "server", "router":
		return 3, true
	default:
		return -1, false
	}
}

// CheckLayerImports verifies strict L0 -> L3 AST import direction across internal/* packages.
func CheckLayerImports(files []ParsedFile, modulePath string) (bool, string) {
	internalPrefix := modulePath + "/internal/"
	issues := make([]string, 0, len(files))
	internalCount := 0
	for _, pf := range files {
		inspected, fileIssues := checkLayerImportsFile(pf, internalPrefix)
		if inspected {
			internalCount++
		}
		issues = append(issues, fileIssues...)
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	if internalCount == 0 {
		return false, "no internal/* domain source files found to verify L0->L3 layering"
	}
	return true, "L0->L3 import direction verified"
}

func checkLayerImportsFile(pf ParsedFile, internalPrefix string) (bool, []string) {
	if pf.IsTest || !strings.HasPrefix(pf.RelPath, "internal/") {
		return false, nil
	}
	parts := strings.Split(pf.RelPath, "/")
	if len(parts) < 3 {
		return false, nil
	}
	srcPkg := parts[1]
	srcLayer, known := packageLayer(srcPkg)
	if !known {
		return true, []string{fmt.Sprintf("%s: unrecognized internal package %q", pf.RelPath, srcPkg)}
	}
	var issues []string
	for _, imp := range pf.File.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if (srcLayer == 0 || srcLayer == 3) && strings.Contains(impPath, "github.com/jackc/pgx") {
			issues = append(issues, fmt.Sprintf("%s (L%d): forbidden pgx import %q", pf.RelPath, srcLayer, impPath))
		}
		rest, ok := strings.CutPrefix(impPath, internalPrefix)
		if !ok {
			continue
		}
		dstPkg, _, _ := strings.Cut(rest, "/")
		if dstPkg == srcPkg {
			continue
		}
		if srcLayer == 0 {
			issues = append(issues, fmt.Sprintf("%s (L0): forbidden sibling internal import %q", pf.RelPath, impPath))
			continue
		}
		if dstLayer, dstKnown := packageLayer(dstPkg); dstKnown && dstLayer >= srcLayer {
			issues = append(issues, fmt.Sprintf("%s (L%d): invalid import of %q (L%d)", pf.RelPath, srcLayer, impPath, dstLayer))
		}
	}
	return true, issues
}

// CheckHomogeneousTables verifies homogeneous table-driven tests (<= 16 fields, zero func fields, zero banned suffixes).
func CheckHomogeneousTables(files []ParsedFile) (bool, string) {
	issues := make([]string, 0, len(files))
	for _, pf := range files {
		if !pf.IsTest || pf.IsPG {
			continue
		}
		issues = append(issues, checkHomogeneousTablesFile(pf)...)
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "homogeneous table-driven tests verified"
}

func checkHomogeneousTablesFile(pf ParsedFile) []string {
	namedStructs := make(map[string]*ast.StructType)
	namedFuncs := make(map[string]bool)
	for _, decl := range pf.File.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			switch typ := ts.Type.(type) {
			case *ast.StructType:
				namedStructs[ts.Name.Name] = typ
			case *ast.FuncType:
				namedFuncs[ts.Name.Name] = true
			}
		}
	}

	var issues []string
	ast.Inspect(pf.File, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncDecl:
			if strings.HasPrefix(node.Name.Name, "Test") {
				for _, suffix := range bannedTestSuffixes {
					if strings.HasSuffix(node.Name.Name, suffix) {
						issues = append(issues, fmt.Sprintf("%s: banned test function suffix %s", pf.RelPath, node.Name.Name))
					}
				}
			}
		case *ast.ArrayType:
			if node.Len == nil {
				issues = append(issues, checkTableElemExpr(pf, node.Elt, namedStructs, namedFuncs)...)
			}
		case *ast.MapType:
			issues = append(issues, checkTableElemExpr(pf, node.Value, namedStructs, namedFuncs)...)
		}
		return true
	})
	return issues
}

func checkTableElemExpr(pf ParsedFile, expr ast.Expr, namedStructs map[string]*ast.StructType, namedFuncs map[string]bool) []string {
	var st *ast.StructType
	switch elt := expr.(type) {
	case *ast.StructType:
		st = elt
	case *ast.Ident:
		st = namedStructs[elt.Name]
	}
	if st == nil || st.Fields == nil {
		return nil
	}
	var issues []string
	pos := pf.Fset.Position(st.Pos())
	if count := st.Fields.NumFields(); count > 16 {
		issues = append(issues, fmt.Sprintf("%s:%d: test table struct has %d fields (max 16)", pf.RelPath, pos.Line, count))
	}
	for _, field := range st.Fields.List {
		_, isFunc := field.Type.(*ast.FuncType)
		ident, isIdent := field.Type.(*ast.Ident)
		if isFunc || (isIdent && namedFuncs[ident.Name]) {
			issues = append(issues, fmt.Sprintf("%s:%d: test table struct contains func(...) field", pf.RelPath, pos.Line))
		}
	}
	return issues
}

// CheckTestHygiene verifies test hygiene: zero time.Sleep, zero unguarded HTTP clients or package-level HTTP helpers,
// and zero testify/mock imports or call-count assertions.
func CheckTestHygiene(files []ParsedFile) (bool, string) {
	issues := make([]string, 0, len(files))
	for _, pf := range files {
		if !pf.IsTest || pf.IsPG {
			continue
		}
		issues = append(issues, checkTestHygieneFile(pf)...)
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "test hygiene verified (zero sleeps, unguarded http clients, or mock call counts)"
}

func checkTestHygieneFile(pf ParsedFile) []string {
	var issues []string
	for _, imp := range pf.File.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if strings.Contains(impPath, "testify/mock") {
			issues = append(issues, fmt.Sprintf("%s: forbidden testify/mock import %q", pf.RelPath, impPath))
		}
	}

	ast.Inspect(pf.File, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			issues = append(issues, checkTestHygieneCall(pf, node)...)
		case *ast.SelectorExpr:
			if ident, ok := node.X.(*ast.Ident); ok && ident.Name == "http" && node.Sel.Name == "DefaultClient" {
				pos := pf.Fset.Position(node.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: forbidden http.DefaultClient in test", pf.RelPath, pos.Line))
			}
		case *ast.CompositeLit:
			if isUnguardedHTTPClient(node) {
				pos := pf.Fset.Position(node.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: http.Client{} without Transport in test", pf.RelPath, pos.Line))
			}
		}
		return true
	})
	return issues
}

func checkTestHygieneCall(pf ParsedFile, node *ast.CallExpr) []string {
	pos := pf.Fset.Position(node.Pos())

	if fnIdent, ok := node.Fun.(*ast.Ident); ok && fnIdent.Name == "new" && len(node.Args) == 1 {
		if isHTTPClientType(node.Args[0]) {
			return []string{fmt.Sprintf("%s:%d: forbidden new(http.Client) in test", pf.RelPath, pos.Line)}
		}
		return nil
	}

	sel, ok := node.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	var issues []string
	if ident, ok := sel.X.(*ast.Ident); ok {
		if ident.Name == "time" && sel.Sel.Name == "Sleep" {
			issues = append(issues, fmt.Sprintf("%s:%d: forbidden time.Sleep in test", pf.RelPath, pos.Line))
		}
		if ident.Name == "http" && bannedHTTPHelpers[sel.Sel.Name] {
			issues = append(issues, fmt.Sprintf("%s:%d: forbidden http.%s in test", pf.RelPath, pos.Line, sel.Sel.Name))
		}
	}
	if bannedMockMethods[sel.Sel.Name] {
		issues = append(issues, fmt.Sprintf("%s:%d: forbidden mock call-count assertion %s", pf.RelPath, pos.Line, sel.Sel.Name))
	}
	return issues
}

func isHTTPClientType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && ident.Name == "http" && sel.Sel.Name == "Client"
}

func isUnguardedHTTPClient(node *ast.CompositeLit) bool {
	if !isHTTPClientType(node.Type) {
		return false
	}
	return !hasKeyedField(node, "Transport")
}

func hasKeyedField(lit *ast.CompositeLit, fieldName string) bool {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if ident, ok := kv.Key.(*ast.Ident); ok && ident.Name == fieldName {
			return true
		}
	}
	return false
}

// CheckTestifyAssertions verifies zero raw Fatal/Fatalf/Error/Errorf calls on testing.T/B/F/TB in *_test.go
// (excluding pkg/pgtest/) and that testify/require or testify/assert is imported and used.
func CheckTestifyAssertions(files []ParsedFile) (bool, string) {
	var (
		testFileCount int
		hasTestify    bool
		issues        []string
	)
	for _, pf := range files {
		if !pf.IsTest || pf.IsPG {
			continue
		}
		testFileCount++
		fileIssues, usedTestify := checkTestifyFile(pf)
		issues = append(issues, fileIssues...)
		hasTestify = hasTestify || usedTestify
	}
	if testFileCount == 0 {
		return false, "no *_test.go files found to verify testify assertions"
	}
	if !hasTestify {
		issues = append(issues, "no *_test.go imports and uses github.com/stretchr/testify/require or assert")
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, fmt.Sprintf("testify assertions verified across %d test file(s)", testFileCount)
}

func checkTestifyFile(pf ParsedFile) ([]string, bool) {
	testifyAliases := make(map[string]bool)
	for _, imp := range pf.File.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if impPath == "github.com/stretchr/testify/require" || impPath == "github.com/stretchr/testify/assert" {
			alias := filepath.Base(impPath)
			if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
				alias = imp.Name.Name
			}
			testifyAliases[alias] = true
		}
	}

	usedTestify := false
	if len(testifyAliases) > 0 {
		ast.Inspect(pf.File, func(n ast.Node) bool {
			if usedTestify {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if ident, ok := sel.X.(*ast.Ident); ok && testifyAliases[ident.Name] {
				usedTestify = true
				return false
			}
			return true
		})
	}

	var issues []string
	for _, decl := range pf.File.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		params := extractTestingParams(fn.Type.Params, nil)
		issues = append(issues, inspectRawTestingAssertions(pf, fn.Body, params)...)
	}
	return issues, usedTestify
}

func extractTestingParams(fieldList *ast.FieldList, parent map[string]bool) map[string]bool {
	out := make(map[string]bool, len(parent)+2)
	for k, v := range parent {
		out[k] = v
	}
	if fieldList == nil {
		return out
	}
	for _, field := range fieldList.List {
		isTesting := isTestingType(field.Type)
		for _, name := range field.Names {
			if isTesting {
				out[name.Name] = true
			} else {
				delete(out, name.Name)
			}
		}
	}
	return out
}

func isTestingType(expr ast.Expr) bool {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok || ident.Name != "testing" {
		return false
	}
	switch sel.Sel.Name {
	case "T", "B", "F", "TB":
		return true
	default:
		return false
	}
}

func inspectRawTestingAssertions(pf ParsedFile, node ast.Node, testingParams map[string]bool) []string {
	var issues []string
	ast.Inspect(node, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		if lit, ok := n.(*ast.FuncLit); ok {
			if lit.Body != nil {
				nested := extractTestingParams(lit.Type.Params, testingParams)
				issues = append(issues, inspectRawTestingAssertions(pf, lit.Body, nested)...)
			}
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if ident, ok := sel.X.(*ast.Ident); ok && testingParams[ident.Name] && bannedTestingAssertionMethods[sel.Sel.Name] {
			pos := pf.Fset.Position(call.Pos())
			issues = append(issues, fmt.Sprintf("%s:%d: raw %s.%s call (use testify/require or assert)", pf.RelPath, pos.Line, ident.Name, sel.Sel.Name))
		}
		return true
	})
	return issues
}

// CheckOopsErrors verifies zero fmt.Errorf and zero in-function errors.New in non-test Go files
// (package-level var Err... = errors.New(...) sentinels are allowed), and that github.com/samber/oops (oops.In) is used.
func CheckOopsErrors(files []ParsedFile) (bool, string) {
	var (
		srcFileCount int
		hasOopsIn    bool
		issues       []string
	)
	for _, pf := range files {
		if pf.IsTest || pf.IsPG {
			continue
		}
		srcFileCount++
		fileIssues, usedOopsIn := checkOopsFile(pf)
		issues = append(issues, fileIssues...)
		hasOopsIn = hasOopsIn || usedOopsIn
	}
	if srcFileCount == 0 {
		return false, "no non-test Go files found to verify samber/oops error handling"
	}
	if !hasOopsIn {
		issues = append(issues, "no non-test Go file imports github.com/samber/oops and calls oops.In")
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, fmt.Sprintf("samber/oops error handling verified across %d source file(s)", srcFileCount)
}

func checkOopsFile(pf ParsedFile) ([]string, bool) {
	oopsAliases := make(map[string]bool)
	for _, imp := range pf.File.Imports {
		impPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		if impPath == "github.com/samber/oops" {
			alias := "oops"
			if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
				alias = imp.Name.Name
			}
			oopsAliases[alias] = true
		}
	}

	var (
		issues    []string
		hasOopsIn bool
	)

	ast.Inspect(pf.File, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if ident.Name == "fmt" && sel.Sel.Name == "Errorf" {
			pos := pf.Fset.Position(call.Pos())
			issues = append(issues, fmt.Sprintf("%s:%d: forbidden fmt.Errorf in non-test Go file (use samber/oops)", pf.RelPath, pos.Line))
		}
		if oopsAliases[ident.Name] && sel.Sel.Name == "In" {
			hasOopsIn = true
		}
		return true
	})

	// Check for in-function errors.New (package-level var Err... = errors.New(...) is allowed).
	for _, decl := range pf.File.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == "errors" && sel.Sel.Name == "New" {
				pos := pf.Fset.Position(call.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: forbidden in-function errors.New (use samber/oops or package-level sentinel)", pf.RelPath, pos.Line))
			}
			return true
		})
	}

	return issues, hasOopsIn
}

// CheckPerTestParallel verifies that every top-level Test* function (excluding TestMain) in DB-touching
// test files (internal/store/*_test.go or any *_test.go calling pgtest.NewDSN) calls t.Parallel().
func CheckPerTestParallel(files []ParsedFile) (bool, string) {
	var (
		checkedFiles int
		checkedFuncs int
		missing      []string
	)
	for _, pf := range files {
		if !pf.IsTest || pf.IsPG {
			continue
		}
		isDBTest := strings.HasPrefix(pf.RelPath, "internal/store/") || strings.Contains(pf.Raw, "pgtest.NewDSN")
		if !isDBTest {
			continue
		}
		checkedFiles++
		for _, decl := range pf.File.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			if !strings.HasPrefix(name, "Test") || name == "TestMain" {
				continue
			}
			checkedFuncs++
			if !funcCallsParallel(fn.Body) {
				missing = append(missing, fmt.Sprintf("%s:%s", pf.RelPath, name))
			}
		}
	}
	if checkedFiles == 0 {
		return false, "no DB-touching test files found to verify per-test t.Parallel()"
	}
	if checkedFuncs == 0 {
		return false, "no top-level Test* functions found in DB-touching test files"
	}
	if len(missing) > 0 {
		return false, "DB-touching Test* functions missing t.Parallel(): " + strings.Join(missing, ", ")
	}
	return true, fmt.Sprintf("t.Parallel() verified across %d Test* function(s) in %d DB test file(s)", checkedFuncs, checkedFiles)
}

func funcCallsParallel(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if sel.Sel.Name == "Parallel" {
			found = true
			return false
		}
		return true
	})
	return found
}

// CheckNoBinarySubprocessTests verifies *_test.go (excluding pkg/pgtest/) does not invoke
// exec.Command or exec.CommandContext to build or launch subprocesses.
func CheckNoBinarySubprocessTests(files []ParsedFile) (bool, string) {
	var issues []string
	for _, pf := range files {
		if !pf.IsTest || pf.IsPG {
			continue
		}
		ast.Inspect(pf.File, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == "exec" && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
				pos := pf.Fset.Position(call.Pos())
				issues = append(issues, fmt.Sprintf("%s:%d: forbidden exec.%s subprocess in test", pf.RelPath, pos.Line, sel.Sel.Name))
			}
			return true
		})
	}
	if len(issues) > 0 {
		return false, strings.Join(issues, "; ")
	}
	return true, "zero binary subprocess invocations in tests"
}
