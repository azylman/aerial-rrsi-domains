package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
)

func TestRunMain_MissingWorkspace(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	code := runMain(nil, func(context.Context, suiteConfig) grade.GradeReport {
		return grade.GradeReport{Passed: true}
	}, &stdout, &stderr)
	assert.Equal(t, 2, code)
	assert.Contains(t, stderr.String(), "-workspace is required")
}

func TestRunMain_WritesReportAndExitCode(t *testing.T) {
	t.Parallel()
	outPath := filepath.Join(t.TempDir(), "grade.json")
	var stdout, stderr bytes.Buffer
	code := runMain(
		[]string{"-workspace", "/tmp/ws", "-advertise-host", "127.0.0.1", "-out", outPath},
		func(context.Context, suiteConfig) grade.GradeReport {
			return grade.GradeReport{
				Spec:        specID,
				Passed:      true,
				PassedCount: 1,
				Scenarios:   []grade.ScenarioResult{{ID: "R1", Name: "cargo_fmt", Passed: true}},
			}
		},
		&stdout,
		&stderr,
	)
	require.Equal(t, 0, code)
	raw, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var decoded grade.GradeReport
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.True(t, decoded.Passed)
	assert.Equal(t, specID, decoded.Spec)
}

func TestRunMain_FailedSuiteReturnsOne(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	code := runMain(
		[]string{"-workspace", "/tmp/ws"},
		func(context.Context, suiteConfig) grade.GradeReport {
			return grade.GradeReport{Spec: specID, Passed: false, FailedCount: 1}
		},
		&stdout,
		&stderr,
	)
	assert.Equal(t, 1, code)
}

func TestParseLLVMCovTotalLines(t *testing.T) {
	t.Parallel()
	sample := `Filename                      Regions    Missed Regions     Cover   Functions  Missed Functions  Executed       Lines      Missed Lines     Cover
--------------------------------------------------------------------------------------------------------------------------------------------------
src/lib.rs                         40                 1    97.50%          10                 0   100.00%          80                 2    97.50%
--------------------------------------------------------------------------------------------------------------------------------------------------
TOTAL                              40                 1    97.50%          10                 0   100.00%          80                 2    97.50%`

	pct, err := parseLLVMCovTotalLines(sample)
	require.NoError(t, err)
	assert.InDelta(t, 97.50, pct, 0.001)

	_, err = parseLLVMCovTotalLines("no summary here")
	assert.Error(t, err)
}

func TestCheckStructuralHygiene_ValidWorkspace(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "Cargo.toml"), []byte("[package]\nname = \"kiln\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "schema.sql"), []byte("CREATE TABLE policies (id UUID PRIMARY KEY);\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "src", "main.rs"), []byte("fn main() {}\n"), 0o600))
	libSrc := `pub fn add(a: i32, b: i32) -> i32 { a + b }

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn works() {
        assert_eq!(Some(3).unwrap(), add(1, 2));
    }
}
`
	require.NoError(t, os.WriteFile(filepath.Join(ws, "src", "lib.rs"), []byte(libSrc), 0o600))

	ok, detail := checkStructuralHygiene(ws)
	assert.True(t, ok, detail)
}

func TestCheckStructuralHygiene_DetectsViolations(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(ws, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "Cargo.toml"), []byte("sqlx = { features = [\"native-tls\"] }\nopenssl-sys = \"0.9\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "src", "main.rs"), []byte("fn main() { Some(1).unwrap(); }\n"), 0o600))
	libSrc := `pub fn bad() {
    let _q = "CREATE TABLE policies (id INT)";
    Some(1).expect("boom");
}

#[cfg(test)]
mod tests {
    #[tokio::test]
    async fn slow() {
        tokio::time::sleep(std::time::Duration::from_millis(10)).await;
    }
}
`
	require.NoError(t, os.WriteFile(filepath.Join(ws, "src", "lib.rs"), []byte(libSrc), 0o600))

	ok, detail := checkStructuralHygiene(ws)
	assert.False(t, ok)
	assert.Contains(t, detail, "missing or empty schema.sql")
	assert.Contains(t, detail, "native-tls")
	assert.Contains(t, detail, "openssl-sys")
	assert.Contains(t, detail, "inline DDL statement")
	assert.Contains(t, detail, "unwrap/expect in production code")
	assert.Contains(t, detail, "tokio::time::sleep in test code")
}

func TestRunLivePersistenceSmoke_RequiresDatabaseURL(t *testing.T) {
	t.Parallel()
	ok, detail := runLivePersistenceSmoke(context.Background(), suiteConfig{
		workspaceDir: t.TempDir(),
		databaseURL:  "",
	})
	assert.False(t, ok)
	assert.Contains(t, detail, "DATABASE_URL is required")
}
