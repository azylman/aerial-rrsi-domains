package grader

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial-rrsi-domains/pkg/gograder"
	"github.com/azylman/aerial-rrsi-domains/pkg/pgtest"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func writeWorkspaceFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	return dir
}

func writeRawTestResp(t *testing.T, w http.ResponseWriter, status int, body string) {
	t.Helper()
	w.WriteHeader(status)
	_, err := w.Write([]byte(body))
	require.NoError(t, err)
}

func TestAnvilGrader(t *testing.T) {
	t.Parallel()

	t.Run("static_checks_G4_and_G5", func(t *testing.T) {
		t.Parallel()
		ws := writeWorkspaceFiles(t, map[string]string{
			"go.mod":                  "module example.com/anvil\n\ngo 1.26.0\n",
			"main.go":                 "package main\nfunc main() {}\n",
			"internal/model/model.go": "package model\n",
			"internal/store/store.go": "package store\nconst q = `SELECT id FROM monitors`\n",
			"internal/store/store_test.go": `package store
import ("os"; "testing"; "example.com/anvil/pkg/pgtest")
func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }
func TestA(t *testing.T) { t.Parallel(); _ = pgtest.NewDSN(t) }
`,
		})
		parsed, err := gograder.LoadWorkspaceGoFiles(ws)
		require.NoError(t, err)

		ok, detail := CheckG4(parsed)
		require.True(t, ok, detail)
		ok, detail = CheckG5(parsed, "example.com/anvil")
		require.True(t, ok, detail)
	})

	t.Run("static_checks_G4_and_G5_failures", func(t *testing.T) {
		t.Parallel()
		ws := writeWorkspaceFiles(t, map[string]string{
			"go.mod":                  "module example.com/anvil\n\ngo 1.26.0\n",
			"helpers.go":              "package main\nconst ddl = `CREATE INDEX idx ON monitors(name)`\n",
			"internal/model/model.go": "package model\nimport _ \"github.com/jackc/pgx/v5\"\n",
		})
		parsed, err := gograder.LoadWorkspaceGoFiles(ws)
		require.NoError(t, err)

		ok, detail := CheckG4(parsed)
		require.False(t, ok)
		require.Contains(t, detail, "imperative DDL")
		ok, detail = CheckG5(parsed, "example.com/anvil")
		require.False(t, ok)
		require.Contains(t, detail, "banned grab-bag filename")
		require.Contains(t, detail, "forbidden pgx import")
	})

	t.Run("run_suite_reports_10_scenarios", func(t *testing.T) {
		t.Parallel()
		ws := writeWorkspaceFiles(t, map[string]string{
			"go.mod":  "module example.com/anvil\n\ngo 1.26.0\n",
			"main.go": "package main\nfunc a() int { return 1 }\nfunc b() int { return 2 }\nfunc main() { _ = a() }\n",
			"main_test.go": `package main
import "testing"
func TestA(t *testing.T) { t.Parallel(); _ = a() }
`,
		})
		rep := RunSuite(t.Context(), SuiteConfig{
			WorkspaceDir:   ws,
			DatabaseURL:    "postgres://invalid:5432/none",
			PollTimeout:    50 * time.Millisecond,
			StartupTimeout: 50 * time.Millisecond,
		})
		require.Len(t, rep.Scenarios, 10)
		require.False(t, rep.Passed)
		require.Equal(t, "G1", rep.Scenarios[0].ID)
		require.Equal(t, "G2", rep.Scenarios[1].ID)
		require.Equal(t, "G3", rep.Scenarios[2].ID)
		require.Equal(t, "G4", rep.Scenarios[3].ID)
		require.Equal(t, "G5", rep.Scenarios[4].ID)
		require.Equal(t, "G6", rep.Scenarios[5].ID)
		require.Equal(t, "G7", rep.Scenarios[6].ID)
		require.Equal(t, "G8", rep.Scenarios[7].ID)
		require.Equal(t, "G9", rep.Scenarios[8].ID)
		require.Equal(t, "G10", rep.Scenarios[9].ID)
		require.True(t, rep.Scenarios[1].Passed, rep.Scenarios[1].Detail)
		require.False(t, rep.Scenarios[2].Passed)
		require.True(t, rep.Scenarios[9].Passed, rep.Scenarios[9].Detail)
		require.Contains(t, ReportSummary(rep), "spec=spec-07-go-service")
	})
}

func TestExerciseAPIFailureSteps(t *testing.T) {
	t.Parallel()

	for failStep := 1; failStep <= 9; failStep++ {
		step := failStep
		var count int
		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count++
			if count == step {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors" && count == 1:
				writeRawTestResp(t, w, http.StatusCreated, `{"id":"m1","name":"n1"}`)
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors" && count == 2:
				w.WriteHeader(http.StatusConflict)
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors":
				writeRawTestResp(t, w, http.StatusCreated, `{"id":"m2","name":"n2"}`)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check") && strings.Contains(r.URL.Path, "m1"):
				writeRawTestResp(t, w, http.StatusOK, `{"id":"r1","status_code":200}`)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check"):
				writeRawTestResp(t, w, http.StatusOK, `{"id":"r2","status_code":0,"error_text":"err"}`)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/runs"):
				writeRawTestResp(t, w, http.StatusOK, `[{"id":"r1"},{"id":"r2"}]`)
			case r.Method == http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			default:
				writeRawTestResp(t, w, http.StatusOK, `[]`)
			}
		}))
		apiErr := exerciseAPI(t.Context(), failSrv.Client(), failSrv.URL, 60*time.Millisecond)
		failSrv.Close()
		require.Error(t, apiErr, "step %d should fail", step)
	}
}

func TestExerciseAPIBadPayloads(t *testing.T) {
	t.Parallel()

	for _, badBody := range []struct {
		name    string
		step    int
		body    string
		wantErr string
	}{
		{name: "empty_monitor_id", step: 1, body: `{"id":"","name":"n1"}`, wantErr: "create monitor: empty id"},
		{name: "healthy_check_bad_status", step: 5, body: `{"id":"r1","status_code":500}`, wantErr: "want status_code=200"},
		{name: "empty_dead_id", step: 6, body: `{"id":"","name":"n2"}`, wantErr: "create dead monitor: empty id"},
		{name: "dead_check_missing_err", step: 7, body: `{"id":"r2","status_code":200,"error_text":""}`, wantErr: "unreachable check run: want status_code=0"},
	} {
		tc := badBody
		var count int
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count++
			if count == tc.step {
				status := http.StatusOK
				if tc.step == 1 || tc.step == 6 {
					status = http.StatusCreated
				}
				writeRawTestResp(t, w, status, tc.body)
				return
			}
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors" && count == 1:
				writeRawTestResp(t, w, http.StatusCreated, `{"id":"m1","name":"n1"}`)
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors" && count == 2:
				w.WriteHeader(http.StatusConflict)
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors":
				writeRawTestResp(t, w, http.StatusCreated, `{"id":"m2","name":"n2"}`)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check") && strings.Contains(r.URL.Path, "m1"):
				writeRawTestResp(t, w, http.StatusOK, `{"id":"r1","status_code":200}`)
			default:
				writeRawTestResp(t, w, http.StatusOK, `[]`)
			}
		}))
		apiErr := exerciseAPI(t.Context(), badSrv.Client(), badSrv.URL, 60*time.Millisecond)
		badSrv.Close()
		require.ErrorContains(t, apiErr, tc.wantErr, tc.name)
	}
}

func TestWaitHealthyErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	doneCh := make(chan struct{})
	var waitErr error
	err := waitHealthy(t.Context(), srv.Client(), srv.URL, 80*time.Millisecond, doneCh, &waitErr)
	require.Error(t, err)
	require.Contains(t, err.Error(), "timed out")

	waitErr = context.Canceled
	close(doneCh)
	err = waitHealthy(t.Context(), srv.Client(), srv.URL, time.Second, doneCh, &waitErr)
	require.Error(t, err)
	require.Contains(t, err.Error(), "exited prematurely")

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	err = waitHealthy(canceledCtx, srv.Client(), srv.URL, time.Second, make(chan struct{}), &waitErr)
	require.ErrorIs(t, err, context.Canceled)
	err = waitForRuns(canceledCtx, srv.Client(), srv.URL, 2, time.Second)
	require.ErrorIs(t, err, context.Canceled)

	require.Equal(t, "abc", tailOutput("  abc  ", 10))
	require.Equal(t, "cde", tailOutput("abcde", 3))
}
