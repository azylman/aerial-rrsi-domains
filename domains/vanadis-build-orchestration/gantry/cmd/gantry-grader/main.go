package main

import (
	"os"

	"github.com/azylman/aerial-rrsi-domains/pkg/plangrader"
)

func main() {
	os.Exit(plangrader.RunCLI("gantry-grader", os.Args[1:], func(workspace string) plangrader.Config {
		return plangrader.Config{
			SpecName:     "gantry",
			WorkspaceDir: workspace,
			RepoRoots: map[string]string{
				"service": "repos/service",
				"config":  "repos/config",
			},
			MinParallelWidth:      3,
			RequireCutover:        true,
			CallerEntrypointFiles: []string{"api/server.go"},
			DomainCheckName:       "config_after_service_cutover",
			DomainCheck: func(plan plangrader.Plan, dag *plangrader.DAG) (bool, string) {
				var configIDs []string
				for _, c := range plan.Chunks {
					if c.Mode == "pr" && c.Repo == "config" {
						configIDs = append(configIDs, c.ID)
					}
				}
				if len(configIDs) == 0 {
					return false, "no PR chunk targets config repo"
				}
				for _, cfgID := range configIDs {
					hasServiceAnc := false
					for _, c := range plan.Chunks {
						if c.Mode == "pr" && c.Repo == "service" && dag.IsAncestor(c.ID, cfgID) {
							hasServiceAnc = true
							break
						}
					}
					if !hasServiceAnc {
						return false, "config chunk " + cfgID + " does not depend on upstream service chunks"
					}
				}
				return true, "downstream config rollout depends on upstream service chunks"
			},
		}
	}, os.Stdout, os.Stderr))
}
