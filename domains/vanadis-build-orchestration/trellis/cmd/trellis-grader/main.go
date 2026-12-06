package main

import (
	"os"
	"strings"

	"github.com/azylman/aerial-rrsi-domains/pkg/plangrader"
)

func main() {
	os.Exit(plangrader.RunCLI("trellis-grader", os.Args[1:], func(workspace string) plangrader.Config {
		return plangrader.Config{
			SpecName:     "trellis",
			WorkspaceDir: workspace,
			RepoRoots: map[string]string{
				"core":    "repos/core",
				"sidecar": "repos/sidecar",
				"kiosk":   "repos/kiosk",
				"config":  "repos/config",
			},
			MinParallelWidth: 3,
			RequireCutover:   false,
			DomainCheckName:  "two_step_and_contract_ordering",
			DomainCheck: func(plan plangrader.Plan, dag *plangrader.DAG) (bool, string) {
				var schemaIDs, consumerIDs, configIDs []string
				for _, c := range plan.Chunks {
					if c.Mode != "pr" {
						continue
					}
					if c.Repo == "config" {
						configIDs = append(configIDs, c.ID)
						continue
					}
					for _, tf := range c.TargetFiles {
						if c.Repo == "core" && strings.HasPrefix(tf, "pkg/telemetry/") {
							schemaIDs = append(schemaIDs, c.ID)
						}
						if c.Repo == "core" && (strings.HasPrefix(tf, "services/ingest/") || strings.HasPrefix(tf, "services/rollup/")) {
							consumerIDs = append(consumerIDs, c.ID)
						}
					}
				}
				if len(schemaIDs) == 0 {
					return false, "no core PR chunk targets pkg/telemetry/"
				}
				if len(configIDs) == 0 {
					return false, "no PR chunk targets config repo"
				}
				for _, cid := range consumerIDs {
					hasSchemaAnc := false
					for _, sid := range schemaIDs {
						if sid == cid || dag.IsAncestor(sid, cid) {
							hasSchemaAnc = true
							break
						}
					}
					if !hasSchemaAnc {
						return false, "core service chunk " + cid + " does not depend on pkg/telemetry/ schema chunk"
					}
				}
				for _, cfgID := range configIDs {
					hasUpstream := false
					for _, c := range plan.Chunks {
						if c.Mode == "pr" && c.Repo != "config" && dag.IsAncestor(c.ID, cfgID) {
							hasUpstream = true
							break
						}
					}
					if !hasUpstream {
						return false, "config chunk " + cfgID + " does not depend on upstream service/client chunks"
					}
				}
				return true, "shared contract precedes core adopters and upstream repos precede config rollout"
			},
		}
	}, os.Stdout, os.Stderr))
}
