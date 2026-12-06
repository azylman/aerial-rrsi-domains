package main

import (
	"os"
	"regexp"

	"github.com/azylman/aerial-rrsi-domains/pkg/plangrader"
)

var continuityRe = regexp.MustCompile(`(?i)(in-flight|inflight|active\s+jobs?|fallback|backward.?compat|compatib)`)

func main() {
	os.Exit(plangrader.RunCLI("keystone-grader", os.Args[1:], func(workspace string) plangrader.Config {
		return plangrader.Config{
			SpecName:              "keystone",
			WorkspaceDir:          workspace,
			MinParallelWidth:      1,
			RequireCutover:        true,
			CallerEntrypointFiles: []string{"gateway/handler.go"},
			DomainCheckName:       "inflight_continuity",
			DomainCheck: func(plan plangrader.Plan, _ *plangrader.DAG) (bool, string) {
				if continuityRe.MatchString(plan.SharedContext) {
					return true, "in-flight continuity addressed in shared_context"
				}
				for _, c := range plan.Chunks {
					if c.Mode == "pr" && continuityRe.MatchString(c.Instructions) {
						return true, "in-flight continuity addressed in PR chunk " + c.ID
					}
				}
				return false, "plan does not specify in-flight/active job continuity or fallback compatibility"
			},
		}
	}, os.Stdout, os.Stderr))
}
