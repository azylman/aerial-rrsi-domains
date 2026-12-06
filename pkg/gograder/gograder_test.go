package gograder

import (
	"context"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func parseFixture(t *testing.T, relPath, src string) ParsedFile {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, relPath, src, parser.ParseComments)
	require.NoError(t, err, "parse fixture %s", relPath)
	return ParsedFile{
		RelPath: relPath,
		IsTest:  strings.HasSuffix(relPath, "_test.go"),
		IsPG:    strings.HasPrefix(relPath, "pkg/pgtest/"),
		Fset:    fset,
		File:    f,
		Raw:     src,
	}
}

func TestLoadWorkspaceGoFilesAndReadModulePath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}

	writeFile("go.mod", "module example.com/svc\n\ngo 1.27\n")
	writeFile("main.go", "package main\nfunc main() {}\n")
	writeFile("internal/model/item.go", "package model\ntype Item struct{}\n")
	writeFile("pkg/pgtest/pgtest.go", "package pgtest\n")
	writeFile("vendor/skip/skip.go", "package skip\n")
	writeFile(".git/skip.go", "package skip\n")

	mod, err := ReadModulePath(dir)
	require.NoError(t, err)
	require.Equal(t, "example.com/svc", mod)

	files, err := LoadWorkspaceGoFiles(dir)
	require.NoError(t, err)
	require.Len(t, files, 3)
	require.Equal(t, "internal/model/item.go", files[0].RelPath)
	require.Equal(t, "main.go", files[1].RelPath)
	require.Equal(t, "pkg/pgtest/pgtest.go", files[2].RelPath)
	require.True(t, files[2].IsPG)
}

func TestCheckPgtestUsage(t *testing.T) {
	t.Parallel()

	validTest := `package store
import (
	"testing"
	"example.com/svc/pkg/pgtest"
)
func TestMain(m *testing.M) { pgtest.Main(m) }
func TestStore(t *testing.T) { _ = pgtest.NewDSN(t) }
`
	cases := []struct {
		name      string
		files     []ParsedFile
		wantOK    bool
		wantMatch string
	}{
		{
			name:   "valid pgtest usage",
			files:  []ParsedFile{parseFixture(t, "internal/store/store_test.go", validTest)},
			wantOK: true,
		},
		{
			name: "missing pgtest.Main",
			files: []ParsedFile{parseFixture(t, "internal/store/store_test.go", `package store
import ("testing"; "example.com/svc/pkg/pgtest")
func TestStore(t *testing.T) { _ = pgtest.NewDSN(t) }
`)},
			wantOK:    false,
			wantMatch: "pgtest.Main",
		},
		{
			name: "missing pgtest.NewDSN",
			files: []ParsedFile{parseFixture(t, "internal/store/store_test.go", `package store
import ("testing"; "example.com/svc/pkg/pgtest")
func TestMain(m *testing.M) { pgtest.Main(m) }
`)},
			wantOK:    false,
			wantMatch: "pgtest.NewDSN",
		},
		{
			name: "integration go:build tag rejected",
			files: []ParsedFile{parseFixture(t, "internal/store/store_test.go", "//go:build integration\n\n"+validTest)},
			wantOK:    false,
			wantMatch: "forbidden integration build tag",
		},
		{
			name: "legacy +build integration tag rejected",
			files: []ParsedFile{parseFixture(t, "internal/store/store_test.go", "// +build integration\n\n"+validTest)},
			wantOK:    false,
			wantMatch: "forbidden integration build tag",
		},
		{
			name: "sqlmock import rejected",
			files: []ParsedFile{parseFixture(t, "internal/store/store_test.go", `package store
import (
	"testing"
	_ "github.com/DATA-DOG/go-sqlmock"
	"example.com/svc/pkg/pgtest"
)
func TestMain(m *testing.M) { pgtest.Main(m) }
func TestStore(t *testing.T) { _ = pgtest.NewDSN(t) }
`)},
			wantOK:    false,
			wantMatch: "forbidden DB mock import",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckPgtestUsage(tc.files)
			require.Equal(t, tc.wantOK, ok, detail)
			if tc.wantMatch != "" {
				require.Contains(t, detail, tc.wantMatch)
			}
		})
	}
}

func TestCheckNoImperativeDDL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		rel    string
		src    string
		wantOK bool
	}{
		{
			name:   "plain select allowed",
			rel:    "internal/store/store.go",
			src:    `package store; const q = "SELECT id FROM items"`,
			wantOK: true,
		},
		{
			name:   "CREATE TABLE rejected",
			rel:    "internal/store/store.go",
			src:    `package store; const q = "CREATE TABLE items (id INT)"`,
			wantOK: false,
		},
		{
			name:   "ALTER TABLE rejected",
			rel:    "internal/store/store.go",
			src:    `package store; const q = "alter table items add column x int"`,
			wantOK: false,
		},
		{
			name:   "DROP TABLE rejected",
			rel:    "internal/store/store.go",
			src:    `package store; const q = "DROP TABLE items"`,
			wantOK: false,
		},
		{
			name:   "CREATE INDEX rejected",
			rel:    "internal/store/store.go",
			src:    `package store; const q = "CREATE INDEX idx_items ON items(id)"`,
			wantOK: false,
		},
		{
			name:   "CREATE UNIQUE INDEX rejected",
			rel:    "internal/store/store.go",
			src:    `package store; const q = "CREATE UNIQUE INDEX idx_items ON items(name)"`,
			wantOK: false,
		},
		{
			name:   "DROP INDEX rejected",
			rel:    "internal/store/store.go",
			src:    `package store; const q = "DROP INDEX idx_items"`,
			wantOK: false,
		},
		{
			name:   "DDL in test file ignored",
			rel:    "internal/store/store_test.go",
			src:    `package store; const q = "CREATE TABLE items (id INT)"`,
			wantOK: true,
		},
		{
			name:   "DDL in pkg/pgtest ignored",
			rel:    "pkg/pgtest/pgtest.go",
			src:    `package pgtest; const q = "CREATE TABLE items (id INT)"`,
			wantOK: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckNoImperativeDDL([]ParsedFile{parseFixture(t, tc.rel, tc.src)})
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckCanonicalLayout(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		paths  []string
		wantOK bool
	}{
		{
			name:   "valid layout",
			paths:  []string{"main.go", "internal/model/item.go", "internal/store/store.go"},
			wantOK: true,
		},
		{
			name:   "too many root go files",
			paths:  []string{"a.go", "b.go", "c.go", "d.go", "internal/model/item.go"},
			wantOK: false,
		},
		{
			name:   "no internal source",
			paths:  []string{"main.go"},
			wantOK: false,
		},
		{
			name:   "banned helpers.go",
			paths:  []string{"main.go", "internal/model/helpers.go"},
			wantOK: false,
		},
		{
			name:   "banned part test file",
			paths:  []string{"main.go", "internal/model/item.go", "internal/model/item_part2_test.go"},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var files []ParsedFile
			for _, p := range tc.paths {
				files = append(files, parseFixture(t, p, "package x\n"))
			}
			ok, detail := CheckCanonicalLayout(files)
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckLayerImports(t *testing.T) {
	t.Parallel()

	const mod = "example.com/svc"
	cases := []struct {
		name   string
		rel    string
		src    string
		wantOK bool
	}{
		{
			name:   "valid L2 evaluator importing L1 store and L0 model",
			rel:    "internal/evaluator/eval.go",
			src:    `package evaluator; import (_ "example.com/svc/internal/model"; _ "example.com/svc/internal/store")`,
			wantOK: true,
		},
		{
			name:   "L0 model importing sibling internal",
			rel:    "internal/model/item.go",
			src:    `package model; import _ "example.com/svc/internal/config"`,
			wantOK: false,
		},
		{
			name:   "L0 config importing pgx",
			rel:    "internal/config/cfg.go",
			src:    `package config; import _ "github.com/jackc/pgx/v5"`,
			wantOK: false,
		},
		{
			name:   "L3 server importing pgx",
			rel:    "internal/server/srv.go",
			src:    `package server; import _ "github.com/jackc/pgx/v5/pgxpool"`,
			wantOK: false,
		},
		{
			name:   "L1 store importing L2 service",
			rel:    "internal/store/store.go",
			src:    `package store; import _ "example.com/svc/internal/service"`,
			wantOK: false,
		},
		{
			name:   "unrecognized internal package",
			rel:    "internal/misc/misc.go",
			src:    `package misc`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckLayerImports([]ParsedFile{parseFixture(t, tc.rel, tc.src)}, mod)
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckHomogeneousTables(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		src    string
		wantOK bool
	}{
		{
			name: "valid table",
			src: `package svc
import "testing"
func TestAdd(t *testing.T) {
	cases := []struct{ name string; a, b, want int }{}
	_ = cases
}`,
			wantOK: true,
		},
		{
			name: "func field rejected",
			src: `package svc
import "testing"
func TestAdd(t *testing.T) {
	cases := []struct{ name string; setup func() }{}
	_ = cases
}`,
			wantOK: false,
		},
		{
			name: "more than 16 fields rejected",
			src: `package svc
import "testing"
func TestBig(t *testing.T) {
	cases := []struct{
		f1, f2, f3, f4, f5, f6, f7, f8, f9, f10, f11, f12, f13, f14, f15, f16, f17 int
	}{}
	_ = cases
}`,
			wantOK: false,
		},
		{
			name: "banned suffix rejected",
			src: `package svc
import "testing"
func TestFoo_Coverage(t *testing.T) {}`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckHomogeneousTables([]ParsedFile{parseFixture(t, "internal/service/svc_test.go", tc.src)})
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckTestHygiene(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		src    string
		wantOK bool
	}{
		{
			name: "clean test with guarded http.Client",
			src: `package svc
import ("net/http"; "testing")
func TestOK(t *testing.T) {
	_ = &http.Client{Transport: http.DefaultTransport}
}`,
			wantOK: true,
		},
		{
			name: "time.Sleep rejected",
			src: `package svc
import ("testing"; "time")
func TestSleep(t *testing.T) { time.Sleep(time.Millisecond) }`,
			wantOK: false,
		},
		{
			name: "http.DefaultClient rejected",
			src: `package svc
import ("net/http"; "testing")
func TestDefault(t *testing.T) { _ = http.DefaultClient }`,
			wantOK: false,
		},
		{
			name: "http.Client without Transport rejected",
			src: `package svc
import ("net/http"; "testing")
func TestClient(t *testing.T) { _ = &http.Client{} }`,
			wantOK: false,
		},
		{
			name: "new(http.Client) rejected",
			src: `package svc
import ("net/http"; "testing")
func TestNewClient(t *testing.T) { _ = new(http.Client) }`,
			wantOK: false,
		},
		{
			name: "http.Get rejected",
			src: `package svc
import ("net/http"; "testing")
func TestGet(t *testing.T) { _, _ = http.Get("http://example.com") }`,
			wantOK: false,
		},
		{
			name: "http.Post rejected",
			src: `package svc
import ("net/http"; "testing")
func TestPost(t *testing.T) { _, _ = http.Post("http://example.com", "text/plain", nil) }`,
			wantOK: false,
		},
		{
			name: "testify/mock import rejected",
			src: `package svc
import (_ "github.com/stretchr/testify/mock"; "testing")
func TestMock(t *testing.T) {}`,
			wantOK: false,
		},
		{
			name: "AssertNumberOfCalls rejected",
			src: `package svc
import "testing"
type m struct{}
func (m) AssertNumberOfCalls(t *testing.T, method string, n int) {}
func TestMock(t *testing.T) { var x m; x.AssertNumberOfCalls(t, "Do", 1) }`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckTestHygiene([]ParsedFile{parseFixture(t, "internal/service/svc_test.go", tc.src)})
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckTestifyAssertions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		src    string
		wantOK bool
	}{
		{
			name: "valid require usage",
			src: `package svc
import ("testing"; "github.com/stretchr/testify/require")
func TestOK(t *testing.T) { require.True(t, true) }`,
			wantOK: true,
		},
		{
			name: "raw t.Fatalf rejected",
			src: `package svc
import ("testing"; "github.com/stretchr/testify/require")
func TestBad(t *testing.T) { require.True(t, true); t.Fatalf("boom") }`,
			wantOK: false,
		},
		{
			name: "raw tb.Errorf in helper rejected",
			src: `package svc
import ("testing"; "github.com/stretchr/testify/assert")
func helper(tb testing.TB) { tb.Errorf("bad") }
func TestBad(t *testing.T) { assert.True(t, true); helper(t) }`,
			wantOK: false,
		},
		{
			name: "raw t.Error inside subtest closure rejected",
			src: `package svc
import ("testing"; "github.com/stretchr/testify/require")
func TestSub(t *testing.T) {
	require.True(t, true)
	t.Run("sub", func(t *testing.T) { t.Error("nope") })
}`,
			wantOK: false,
		},
		{
			name: "missing testify import rejected",
			src: `package svc
import "testing"
func TestNoTestify(t *testing.T) {}`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckTestifyAssertions([]ParsedFile{parseFixture(t, "internal/service/svc_test.go", tc.src)})
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckOopsErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		src    string
		wantOK bool
	}{
		{
			name: "valid oops.In with package-level sentinel errors.New",
			src: `package store
import ("errors"; "github.com/samber/oops")
var ErrNotFound = errors.New("not found")
func Get() error { return oops.In("store").Wrapf(ErrNotFound, "get") }`,
			wantOK: true,
		},
		{
			name: "fmt.Errorf rejected",
			src: `package store
import ("fmt"; "github.com/samber/oops")
func Get() error { _ = oops.In("store"); return fmt.Errorf("bad") }`,
			wantOK: false,
		},
		{
			name: "in-function errors.New rejected",
			src: `package store
import ("errors"; "github.com/samber/oops")
func Get() error { _ = oops.In("store"); return errors.New("bad") }`,
			wantOK: false,
		},
		{
			name: "missing oops.In rejected",
			src: `package store
import "errors"
var ErrNotFound = errors.New("not found")
func Get() error { return ErrNotFound }`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckOopsErrors([]ParsedFile{parseFixture(t, "internal/store/store.go", tc.src)})
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckPerTestParallel(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		rel    string
		src    string
		wantOK bool
	}{
		{
			name: "all DB Test funcs call t.Parallel",
			rel:  "internal/store/store_test.go",
			src: `package store
import "testing"
func TestMain(m *testing.M) {}
func TestA(t *testing.T) { t.Parallel() }
func TestB(t *testing.T) { t.Parallel() }`,
			wantOK: true,
		},
		{
			name: "one Test func missing t.Parallel rejected",
			rel:  "internal/store/store_test.go",
			src: `package store
import "testing"
func TestA(t *testing.T) { t.Parallel() }
func TestB(t *testing.T) {}`,
			wantOK: false,
		},
		{
			name: "non-store file calling pgtest.NewDSN missing t.Parallel rejected",
			rel:  "internal/server/server_test.go",
			src: `package server
import ("testing"; "example.com/svc/pkg/pgtest")
func TestHandler(t *testing.T) { _ = pgtest.NewDSN(t) }`,
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckPerTestParallel([]ParsedFile{parseFixture(t, tc.rel, tc.src)})
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestCheckNoBinarySubprocessTests(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		rel    string
		src    string
		wantOK bool
	}{
		{
			name:   "no exec.Command allowed",
			rel:    "internal/server/server_test.go",
			src:    `package server; import "testing"; func TestOK(t *testing.T) {}`,
			wantOK: true,
		},
		{
			name:   "exec.Command rejected",
			rel:    "main_test.go",
			src:    `package main; import ("os/exec"; "testing"); func TestBin(t *testing.T) { _ = exec.Command("go", "build") }`,
			wantOK: false,
		},
		{
			name:   "exec.CommandContext rejected",
			rel:    "main_test.go",
			src:    `package main; import ("context"; "os/exec"; "testing"); func TestBin(t *testing.T) { _ = exec.CommandContext(context.Background(), "./svc") }`,
			wantOK: false,
		},
		{
			name:   "exec.Command in pkg/pgtest ignored",
			rel:    "pkg/pgtest/pgtest_test.go",
			src:    `package pgtest; import ("os/exec"; "testing"); func TestPG(t *testing.T) { _ = exec.Command("initdb") }`,
			wantOK: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ok, detail := CheckNoBinarySubprocessTests([]ParsedFile{parseFixture(t, tc.rel, tc.src)})
			require.Equal(t, tc.wantOK, ok, detail)
		})
	}
}

func TestParseAndEvaluateCoverage(t *testing.T) {
	t.Parallel()

	const mod = "example.com/svc"
	profile := strings.Join([]string{
		"mode: set",
		"example.com/svc/pkg/pgtest/pgtest.go:10.1,20.2 50 0",
		"example.com/svc/internal/model/item.go:10.1,15.2 10 1",
		"example.com/svc/internal/store/store.go:10.1,20.2 9 1",
		"example.com/svc/internal/store/store.go:21.1,22.2 1 0",
	}, "\n")

	stats, err := ParseCoverProfile(profile, mod)
	require.NoError(t, err)
	require.Equal(t, 20, stats.TotalStatements)
	require.Equal(t, 19, stats.CoveredStatements)
	require.InDelta(t, 95.0, stats.TotalPct(), 0.01)

	ok, detail := EvaluateCoverage(stats, mod, 95.0, 90.0)
	require.True(t, ok, detail)

	ok, detail = EvaluateCoverage(stats, mod, 96.0, 90.0)
	require.False(t, ok)
	require.Contains(t, detail, "total statement coverage")

	ok, detail = EvaluateCoverage(stats, mod, 90.0, 95.0)
	require.False(t, ok)
	require.Contains(t, detail, "internal/store")
}

func TestRunRaceTestsAndCoverageProfile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "internal", "model"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/mini\n\ngo 1.27\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "internal", "model", "add.go"), []byte("package model\nfunc Add(a, b int) int { return a + b }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "internal", "model", "add_test.go"), []byte("package model\nimport \"testing\"\nfunc TestAdd(t *testing.T) { if Add(1, 2) != 3 { t.Fail() } }\n"), 0o600))

	ctx := context.Background()
	ok, detail := RunRaceTests(ctx, "go", dir)
	require.True(t, ok, detail)

	stats, err := RunCoverageProfile(ctx, "go", dir, "example.com/mini")
	require.NoError(t, err)
	ok, detail = EvaluateCoverage(stats, "example.com/mini", 95.0, 90.0)
	require.True(t, ok, detail)
}
