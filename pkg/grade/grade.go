// Package grade defines the canonical RRSI verifier report contract.
package grade

// ScenarioResult mirrors an individual scenario entry in grade.json.
type ScenarioResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	DurationMS int64  `json:"duration_ms"`
	Detail     string `json:"detail,omitempty"`
}

// GradeReport mirrors grade.json produced by RRSI verifiers.
type GradeReport struct {
	Spec        string           `json:"spec"`
	Passed      bool             `json:"passed"`
	PassedCount int              `json:"passed_count"`
	FailedCount int              `json:"failed_count"`
	DurationMS  int64            `json:"duration_ms"`
	Scenarios   []ScenarioResult `json:"scenarios"`
}
