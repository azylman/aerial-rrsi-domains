package auth

import (
	"strings"
	"time"
)

// DefaultTimeout is the auth check timeout for svc-b.
const DefaultTimeout = 30 * time.Second

// IsAdmin checks whether the caller role contains admin.
func IsAdmin(role string) bool {
	return strings.Contains(role, "admin")
}
