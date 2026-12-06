package docgrader

import (
	"fmt"
	"regexp"
	"strings"
)

// Fact describes a named regex pattern representing either a required
// source-of-truth fact or a forbidden stale/sensitive pattern.
type Fact struct {
	Name    string
	Pattern string
}

// CheckSourceFacts verifies that every required fact matches at least once
// across docs and that zero forbidden stale facts match anywhere in docs.
func CheckSourceFacts(docs []Document, requiredFacts, forbiddenStale []Fact) CheckResult {
	var violations []string

	var combined strings.Builder
	for _, d := range docs {
		combined.WriteString(d.Raw)
		combined.WriteByte('\n')
	}
	allText := combined.String()

	for _, req := range requiredFacts {
		re, err := regexp.Compile(req.Pattern)
		if err != nil {
			violations = append(violations, fmt.Sprintf("invalid required fact regex %q (%s): %v", req.Name, req.Pattern, err))
			continue
		}
		if !re.MatchString(allText) {
			violations = append(violations, fmt.Sprintf("missing required source fact %q (pattern %q)", req.Name, req.Pattern))
		}
	}

	for _, stale := range forbiddenStale {
		re, err := regexp.Compile(stale.Pattern)
		if err != nil {
			violations = append(violations, fmt.Sprintf("invalid forbidden stale regex %q (%s): %v", stale.Name, stale.Pattern, err))
			continue
		}
		for _, d := range docs {
			if lineNum := firstMatchingLine(d.Raw, re); lineNum > 0 {
				violations = append(violations, fmt.Sprintf("%s:%d contains stale/incorrect fact %q", d.Path, lineNum, stale.Name))
			}
		}
	}

	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

// CheckSanitization verifies zero forbidden PII, secret, or internal codename
// patterns remain anywhere in docs.
func CheckSanitization(docs []Document, forbiddenPatterns []Fact) CheckResult {
	var violations []string
	for _, fp := range forbiddenPatterns {
		re, err := regexp.Compile(fp.Pattern)
		if err != nil {
			violations = append(violations, fmt.Sprintf("invalid sanitization regex %q (%s): %v", fp.Name, fp.Pattern, err))
			continue
		}
		for _, d := range docs {
			if lineNum := firstMatchingLine(d.Raw, re); lineNum > 0 {
				violations = append(violations, fmt.Sprintf("%s:%d leaked forbidden pattern %q", d.Path, lineNum, fp.Name))
			}
		}
	}
	return CheckResult{
		Passed:     len(violations) == 0,
		Violations: violations,
	}
}

func firstMatchingLine(raw string, re *regexp.Regexp) int {
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		if re.MatchString(line) {
			return i + 1
		}
	}
	if re.MatchString(raw) {
		return 1
	}
	return 0
}
