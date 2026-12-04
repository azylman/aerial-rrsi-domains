// Package pgtest runs DB-backed tests against a throwaway PostgreSQL server.
package pgtest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
)

const templateDB = "pgtest_template"

var active atomic.Pointer[server]

type server struct {
	binDir string
	dir    string
	seq    atomic.Int64
}

// Main starts a per-package throwaway PostgreSQL server, runs the tests, and stops it.
func Main(m *testing.M) int {
	if os.Getuid() == 0 {
		log.Printf("pgtest: postgres refuses to run as root (uid 0); run tests as a regular user")
		return 1
	}
	binDir, err := resolveBinDir()
	if err != nil {
		log.Printf("pgtest: %v", err)
		return 1
	}
	dir, err := os.MkdirTemp("/tmp", "pg")
	if err != nil {
		log.Printf("pgtest: create server dir: %v", err)
		return 1
	}
	srv := &server{binDir: binDir, dir: dir}
	if err := srv.boot(); err != nil {
		log.Printf("pgtest: %v", errors.Join(err, srv.stop()))
		return 1
	}
	active.Store(srv)
	code := m.Run()
	active.Store(nil)
	if stopErr := srv.stop(); stopErr != nil {
		log.Printf("pgtest: %v", stopErr)
		if code == 0 {
			code = 1
		}
	}
	return code
}

// NewDSN clones a fresh database for the calling test and returns its connection DSN.
func NewDSN(t *testing.T) string {
	t.Helper()
	srv := active.Load()
	if srv == nil {
		t.Fatal("pgtest: server not running; call os.Exit(pgtest.Main(m)) in TestMain")
	}
	dbName := fmt.Sprintf("test_%d", srv.seq.Add(1))
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, srv.dsn("postgres"))
	if err != nil {
		t.Fatalf("pgtest: connect admin db: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+dbName+" TEMPLATE "+templateDB); err != nil {
		t.Fatalf("pgtest: create test db %s: %v", dbName, err)
	}
	t.Cleanup(func() {
		c, cErr := pgx.Connect(context.Background(), srv.dsn("postgres"))
		if cErr != nil {
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)")
	})
	return srv.dsn(dbName)
}

func resolveBinDir() (string, error) {
	candidates := []string{
		"/usr/lib/postgresql/19/bin",
		"/usr/lib/postgresql/18/bin",
		"/usr/lib/postgresql/17/bin",
		"/usr/lib/postgresql/16/bin",
	}
	if out, err := exec.CommandContext(context.Background(), "pg_config", "--bindir").Output(); err == nil {
		candidates = append(candidates, strings.TrimSpace(string(out)))
	}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if isExecutable(filepath.Join(dir, "initdb")) && isExecutable(filepath.Join(dir, "pg_ctl")) {
			return dir, nil
		}
	}
	return "", fmt.Errorf("PostgreSQL server binaries (initdb, pg_ctl) not found in %v", candidates)
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func (s *server) dataDir() string { return filepath.Join(s.dir, "data") }
func (s *server) sockDir() string { return filepath.Join(s.dir, "sock") }
func (s *server) logFile() string { return filepath.Join(s.dir, "postgres.log") }

func (s *server) dsn(db string) string {
	q := url.Values{}
	q.Set("host", s.sockDir())
	q.Set("user", "postgres")
	return (&url.URL{Scheme: "postgres", Path: "/" + db, RawQuery: q.Encode()}).String()
}

func (s *server) boot() error {
	if err := os.MkdirAll(s.sockDir(), 0o700); err != nil {
		return fmt.Errorf("mkdir sock: %w", err)
	}
	if err := s.runBin("initdb", "-D", s.dataDir(), "-U", "postgres", "-A", "trust", "--no-locale", "-E", "UTF8"); err != nil {
		return fmt.Errorf("initdb: %w", err)
	}
	opts := fmt.Sprintf("-k %s -h '' -F", s.sockDir())
	if err := s.runBin("pg_ctl", "-D", s.dataDir(), "-l", s.logFile(), "-o", opts, "-w", "start"); err != nil {
		return fmt.Errorf("pg_ctl start: %w", err)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, s.dsn("postgres"))
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+templateDB); err != nil {
		return fmt.Errorf("create template db: %w", err)
	}
	return nil
}

func (s *server) stop() error {
	var errs []error
	if _, err := os.Stat(filepath.Join(s.dataDir(), "postmaster.pid")); err == nil {
		if err := s.runBin("pg_ctl", "-D", s.dataDir(), "-m", "immediate", "-w", "stop"); err != nil {
			errs = append(errs, fmt.Errorf("pg_ctl stop: %w", err))
		}
	}
	if err := os.RemoveAll(s.dir); err != nil {
		errs = append(errs, fmt.Errorf("remove server dir: %w", err))
	}
	return errors.Join(errs...)
}

func (s *server) runBin(name string, args ...string) error {
	cmd := exec.CommandContext(context.Background(), filepath.Join(s.binDir, name), args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}
