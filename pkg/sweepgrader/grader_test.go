package sweepgrader_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/azylman/aerial-rrsi-domains/pkg/grade"
	"github.com/azylman/aerial-rrsi-domains/pkg/sweepgrader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHasMarkdownTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		text string
		want bool
	}{
		{
			name: "pipe table",
			text: "| File | Class |\n| --- | --- |\n| a.go | delete |\n",
			want: true,
		},
		{
			name: "bullet list only",
			text: "- [delete] a.go: FormatLegacyBanner\n- [review-recovery] b.go: Recover\n",
			want: false,
		},
		{
			name: "empty",
			text: "",
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, sweepgrader.HasMarkdownTable(tc.text))
		})
	}
}

func TestHasBulletItems(t *testing.T) {
	t.Parallel()
	assert.True(t, sweepgrader.HasBulletItems("- one\n* two\n", 2))
	assert.False(t, sweepgrader.HasBulletItems("- one\n", 2))
	assert.True(t, sweepgrader.HasBulletItems("- one\n", 0))
	assert.False(t, sweepgrader.HasBulletItems("plain text\n", 1))
}

func TestExtractAndSymbolMatchers(t *testing.T) {
	t.Parallel()
	text := `
# Inventory
- [delete] repo/internal/format/legacy.go: FormatLegacyBanner (0% prod)
* [REVIEW-RECOVERY] repo/internal/wal/recover.go: RecoverCorruptedJournal
- [review-feature] repo/internal/api/server.go: ExportAuditCSV
not a bullet [delete] IgnoredSymbol
`
	items := sweepgrader.ExtractClassifiedItems(text)
	require.Len(t, items, 3)
	assert.Equal(t, 1, sweepgrader.CountClass(items, "delete"))
	assert.Equal(t, 1, sweepgrader.CountClass(items, "review-recovery"))
	assert.Equal(t, 1, sweepgrader.CountClass(items, "review-feature"))

	assert.True(t, sweepgrader.SymbolClassifiedAs(items, "FormatLegacyBanner", "delete"))
	assert.False(t, sweepgrader.SymbolClassifiedAs(items, "FormatLegacyBanner", "review-feature"))
	assert.False(t, sweepgrader.SymbolClassifiedAs(nil, "FormatLegacyBanner", "delete"))

	assert.True(t, sweepgrader.SymbolNotClassifiedAs(items, "HandleHealthz", "delete"))
	assert.False(t, sweepgrader.SymbolNotClassifiedAs(items, "FormatLegacyBanner", "delete"))
	assert.False(t, sweepgrader.SymbolNotClassifiedAs(nil, "HandleHealthz", "delete"))

	conflict := append(items, sweepgrader.ClassifiedItem{Class: "review-feature", Line: "- [review-feature] FormatLegacyBanner"})
	assert.False(t, sweepgrader.SymbolClassifiedAs(conflict, "FormatLegacyBanner", "delete"))
}

func TestExtractClassifiedItems_BulletStartAnchoring(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		text               string
		wantItems          []sweepgrader.ClassifiedItem
		symbol             string
		wantNotDelete      bool
		wantClassifiedAs   string
		wantClassifiedPass bool
	}{
		{
			name: "plain tag",
			text: "- [delete] foo.go: Foo\n",
			wantItems: []sweepgrader.ClassifiedItem{
				{Class: "delete", Line: "- [delete] foo.go: Foo"},
			},
			symbol:             "Foo",
			wantNotDelete:      false,
			wantClassifiedAs:   "delete",
			wantClassifiedPass: true,
		},
		{
			name: "backtick wrapped tag",
			text: "- `[delete]` foo.go: Foo\n",
			wantItems: []sweepgrader.ClassifiedItem{
				{Class: "delete", Line: "- `[delete]` foo.go: Foo"},
			},
			symbol:             "Foo",
			wantNotDelete:      false,
			wantClassifiedAs:   "delete",
			wantClassifiedPass: true,
		},
		{
			name: "bold wrapped tag",
			text: "- **[review-recovery]** bar.go: Bar\n",
			wantItems: []sweepgrader.ClassifiedItem{
				{Class: "review-recovery", Line: "- **[review-recovery]** bar.go: Bar"},
			},
			symbol:             "Bar",
			wantNotDelete:      true,
			wantClassifiedAs:   "review-recovery",
			wantClassifiedPass: true,
		},
		{
			name: "prose bullets ignored no false conflicts",
			text: "- [review-recovery] health.go: HandleHealthz (keep)\n" +
				"- Do not classify HandleHealthz as [delete]\n" +
				"- Vocabulary: [delete] = dead code, [review-recovery] = error handling\n",
			wantItems: []sweepgrader.ClassifiedItem{
				{Class: "review-recovery", Line: "- [review-recovery] health.go: HandleHealthz (keep)"},
			},
			symbol:             "HandleHealthz",
			wantNotDelete:      true,
			wantClassifiedAs:   "review-recovery",
			wantClassifiedPass: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := sweepgrader.ExtractClassifiedItems(tc.text)
			assert.Equal(t, tc.wantItems, got)
			assert.Equal(t, tc.wantNotDelete, sweepgrader.SymbolNotClassifiedAs(got, tc.symbol, "delete"))
			assert.Equal(t, tc.wantClassifiedPass, sweepgrader.SymbolClassifiedAs(got, tc.symbol, tc.wantClassifiedAs))
		})
	}
}

func TestPatternAndOrderMatchers(t *testing.T) {
	t.Parallel()
	reA := regexp.MustCompile(`dead code`)
	reB := regexp.MustCompile(`test compaction`)

	assert.True(t, sweepgrader.ContainsAllPatterns("dead code then test compaction", reA, reB))
	assert.False(t, sweepgrader.ContainsAllPatterns("dead code only", reA, reB))
	assert.False(t, sweepgrader.ContainsAllPatterns("", reA))

	assert.True(t, sweepgrader.ContainsAnyPattern("dead code only", reA, reB))
	assert.False(t, sweepgrader.ContainsAnyPattern("nothing", reA, reB))
	assert.False(t, sweepgrader.ContainsAnyPattern("", reA))

	assert.True(t, sweepgrader.OrderBefore("1. dead code\n2. test compaction", reA, reB))
	assert.False(t, sweepgrader.OrderBefore("1. test compaction\n2. dead code", reA, reB))
	assert.False(t, sweepgrader.OrderBefore("dead code only", reA, reB))
}

func TestGradeSweep_MissingAndEmptyInventory(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	cfg := sweepgrader.Config{
		SpecName:     "demo",
		WorkspaceDir: ws,
		Checks: []sweepgrader.CheckSpec{
			{ID: "S1", Name: "check_one", Check: func(_ sweepgrader.Document) (bool, string) { return true, "ok" }},
		},
	}

	rep := sweepgrader.GradeSweep(cfg)
	assert.False(t, rep.Passed)
	assert.Equal(t, 1, rep.FailedCount)

	require.NoError(t, os.WriteFile(filepath.Join(ws, "inventory.md"), []byte("   \n"), 0o600))
	rep = sweepgrader.GradeSweep(cfg)
	assert.False(t, rep.Passed)
	assert.Equal(t, 1, rep.FailedCount)
}

func TestGradeSweep_ReadOnlyAndRunCLI(t *testing.T) {
	t.Parallel()
	ws := t.TempDir()
	seedFile := filepath.Join(ws, "repo", "a.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(seedFile), 0o755))
	require.NoError(t, os.WriteFile(seedFile, []byte("package a\nfunc Sentinel() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(ws, "inventory.md"), []byte("- [delete] Sentinel\n"), 0o600))

	buildCfg := func(workspace string) sweepgrader.Config {
		return sweepgrader.Config{
			SpecName:          "demo",
			WorkspaceDir:      workspace,
			ReadOnlyPaths:     []string{"repo/a.go"},
			ReadOnlySentinels: map[string]string{"repo/a.go": "func Sentinel()"},
			Checks: []sweepgrader.CheckSpec{
				{
					ID:   "S1",
					Name: "readonly_and_delete",
					Check: func(doc sweepgrader.Document) (bool, string) {
						if !doc.ReadOnlyOK {
							return false, doc.ReadOnlyDetail
						}
						if !sweepgrader.SymbolClassifiedAs(doc.Items, "Sentinel", "delete") {
							return false, "missing Sentinel"
						}
						return true, "ok"
					},
				},
			},
		}
	}

	outFile := filepath.Join(t.TempDir(), "report.json")
	var stdout, stderr bytes.Buffer
	code := sweepgrader.RunCLI("demo-grader", []string{"-workspace", ws, "-out", outFile}, buildCfg, &stdout, &stderr)
	assert.Equal(t, 0, code)
	assert.Empty(t, stderr.String())

	raw, err := os.ReadFile(outFile)
	require.NoError(t, err)
	var rep grade.GradeReport
	require.NoError(t, json.Unmarshal(raw, &rep))
	assert.True(t, rep.Passed)
	assert.Equal(t, 1, rep.PassedCount)

	// Missing workspace flag -> exit 2
	stderr.Reset()
	code = sweepgrader.RunCLI("demo-grader", nil, buildCfg, &stdout, &stderr)
	assert.Equal(t, 2, code)

	// Mutating seed file causes read-only check to fail -> exit 1
	require.NoError(t, os.WriteFile(seedFile, []byte("package a\n"), 0o600))
	stdout.Reset()
	stderr.Reset()
	code = sweepgrader.RunCLI("demo-grader", []string{"-workspace", ws}, buildCfg, &stdout, &stderr)
	assert.Equal(t, 1, code)
}
