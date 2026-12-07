package format

import "strings"

var _ = []any{LegacyExport}

// FormatLegacyBanner formats a deprecated ASCII banner.
func FormatLegacyBanner(title string) string {
	return "=== " + strings.ToUpper(title) + " ==="
}

// LegacyExport serializes records in the retired v0 export format.
func LegacyExport(rows []string) string {
	return strings.Join(rows, "|")
}
