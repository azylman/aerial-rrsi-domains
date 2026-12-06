package grader

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/azylman/aerial-rrsi-domains/pkg/gograder"
)

func combineChecks(checks ...func() (bool, string)) (bool, string) {
	var (
		allOK   = true
		details []string
	)
	for _, fn := range checks {
		ok, detail := fn()
		if !ok {
			allOK = false
		}
		if detail != "" {
			details = append(details, detail)
		}
	}
	return allOK, strings.Join(details, "; ")
}

func runGoVet(ctx context.Context, goBin, workspaceDir string) (bool, string) {
	if goBin == "" {
		goBin = "go"
	}
	cmd := exec.CommandContext(ctx, goBin, "vet", "./...")
	cmd.Dir = workspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Sprintf("go vet failed: %v: %s", err, tailOutput(string(out), 600))
	}
	return true, "go vet passed"
}

// CheckG4 verifies real pgtest usage and zero imperative TABLE/INDEX DDL.
func CheckG4(files []gograder.ParsedFile) (bool, string) {
	return combineChecks(
		func() (bool, string) { return gograder.CheckPgtestUsage(files) },
		func() (bool, string) { return gograder.CheckNoImperativeDDL(files) },
	)
}

// CheckG5 verifies canonical Go service layout and L0->L3 import direction.
func CheckG5(files []gograder.ParsedFile, modPath string) (bool, string) {
	return combineChecks(
		func() (bool, string) { return gograder.CheckCanonicalLayout(files) },
		func() (bool, string) { return gograder.CheckLayerImports(files, modPath) },
	)
}
