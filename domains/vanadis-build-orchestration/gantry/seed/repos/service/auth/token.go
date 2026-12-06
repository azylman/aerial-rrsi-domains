package auth

import "time"

func ParseToken(expiresAt time.Time, now time.Time) bool {
	return now.Before(expiresAt)
}
