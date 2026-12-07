package parser

import "strings"

// Parse splits a comma-separated list of tokens.
func Parse(in string) []string {
	if strings.TrimSpace(in) == "" {
		return nil
	}
	return strings.Split(in, ",")
}
