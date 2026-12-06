package grader

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial-rrsi-domains/pkg/pgtest"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func TestBellowsGraderSeedFails(t *testing.T) {
	t.Parallel()

	seedDir, err := filepath.Abs("../seed")
	require.NoError(t, err)

	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:   seedDir,
		DatabaseURL:    pgtest.NewDSN(t),
		StartupTimeout: 500 * time.Millisecond,
	})
	require.Len(t, rep.Scenarios, 10)
	require.False(t, rep.Passed)
	require.Equal(t, "B1", rep.Scenarios[0].ID)
	require.False(t, rep.Scenarios[0].Passed)
	require.Contains(t, ReportSummary(rep), "spec=writing-go-bellows")
}

func TestBellowsGraderCleanFixturePassesStaticAndTests(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	seedDir, err := filepath.Abs("../seed")
	require.NoError(t, err)
	for _, rel := range []string{"go.mod", "go.sum", "schema.sql", "pkg/pgtest/pgtest.go"} {
		raw, rErr := os.ReadFile(filepath.Join(seedDir, rel))
		require.NoError(t, rErr)
		dst := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o755))
		require.NoError(t, os.WriteFile(dst, raw, 0o600))
	}

	files := map[string]string{
		"main.go": `package main
import "example.com/bellows/internal/evaluator"
func main() { _ = evaluator.Eval("gt", 1, 0) }
`,
		"main_test.go": `package main
import "testing"
func TestMainEntry(t *testing.T) { t.Parallel(); main() }
`,
		"internal/evaluator/eval.go": `package evaluator
import "github.com/samber/oops"
func Eval(op string, val, threshold float64) bool {
	if op == "gt" {
		return val > threshold
	}
	_ = oops.In("evaluator").Errorf("unsupported op %s", op)
	return false
}
`,
		"internal/evaluator/eval_test.go": `package evaluator
import (
	"testing"
	"github.com/stretchr/testify/require"
)
func TestEval(t *testing.T) {
	t.Parallel()
	require.True(t, Eval("gt", 90, 80))
	require.False(t, Eval("bad", 90, 80))
}
`,
		"internal/store/store.go": `package store
import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/samber/oops"
)
func Ping(ctx context.Context, dsn string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return oops.In("store").Wrap(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return oops.In("store").Wrap(err)
	}
	return nil
}
`,
		"internal/store/store_test.go": `package store
import (
	"os"
	"testing"
	"github.com/stretchr/testify/require"
	"example.com/bellows/pkg/pgtest"
)
func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }
func TestPing(t *testing.T) {
	t.Parallel()
	require.NoError(t, Ping(t.Context(), pgtest.NewDSN(t)))
	require.Error(t, Ping(t.Context(), "://bad-dsn"))
	require.Error(t, Ping(t.Context(), "postgres://127.0.0.1:1/bad"))
}
`,
	}
	for rel, content := range files {
		dst := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(dst), 0o755))
		require.NoError(t, os.WriteFile(dst, []byte(content), 0o600))
	}

	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:   dir,
		DatabaseURL:    pgtest.NewDSN(t),
		StartupTimeout: 200 * time.Millisecond,
	})
	require.Len(t, rep.Scenarios, 10)
	for _, sc := range rep.Scenarios[1:] {
		require.True(t, sc.Passed, "scenario %s (%s) failed: %s", sc.ID, sc.Name, sc.Detail)
	}
}
