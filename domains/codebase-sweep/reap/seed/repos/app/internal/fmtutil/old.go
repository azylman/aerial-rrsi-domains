package fmtutil

import "strings"

func keepLive(any) any { return nil }

var _ = keepLive(LegacySync)

// OldFormatter formats legacy text lines.
func OldFormatter(s string) string {
	return strings.TrimSpace(s)
}

// LegacySync performs a retired synchronous export.
func LegacySync(items []string) int {
	return len(items)
}
