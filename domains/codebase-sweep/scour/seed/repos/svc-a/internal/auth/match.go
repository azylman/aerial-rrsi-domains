package auth

import "time"

// DefaultTimeout is the auth check timeout for svc-a.
const DefaultTimeout = 5 * time.Second

// IsAdmin checks whether the caller role is exactly admin.
func IsAdmin(role string) bool {
	return role == "admin"
}
