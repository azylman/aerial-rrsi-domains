package ingest

import "strings"

// ParseOldPayload parses the retired v1 colon-delimited payload.
func ParseOldPayload(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ":")
}
