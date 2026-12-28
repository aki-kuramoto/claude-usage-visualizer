package expiry

import (
	"encoding/json"
	"math"
	"time"
)

// Where a Result came from.
const (
	// SourceAuthStatus: the date "claude auth status" gives.
	SourceAuthStatus = "auth_status"
	// SourceScreen: the interactive screen, for a Claude Code too old to give
	// the date.
	SourceScreen = "screen"
)

const (
	day = 24 * time.Hour
	// margin is how much earlier than its date a login can end. Claude Code
	// itself counts so: "claude auth status --text" says "Sign-in ends:
	// between 2027-01-01 and 2027-01-04" for the date 2027-01-04 (checked with
	// 2.1.319 on 2026-12-28).
	margin = 3 * day
	// notice is how long before the earliest end the user is told. It is what
	// "claude -p" does: it warns from 10 days before the date.
	notice = 7 * day
)

// FromDate tells how soon the login expires from loginExpiresAt, as "claude
// auth status --json" prints it since Claude Code 2.1.318: a time, or null when
// it knows none. It must not be asked about an answer without loginExpiresAt.
//
// DaysLeft counts to the earliest time the login may end, and is 0 from then
// on.
func FromDate(loginExpiresAt json.RawMessage, now time.Time) Result {
	r := Result{Status: StatusUnknown, Source: SourceAuthStatus}
	var at *time.Time
	if err := json.Unmarshal(loginExpiresAt, &at); err != nil {
		r.Excerpt = "loginExpiresAt is not a time: " + excerpt(string(loginExpiresAt))
		return r
	}
	if at == nil {
		r.Status = StatusNoDate
		r.Excerpt = "claude auth status knows no date"
		return r
	}
	r.ExpiresAt = at.UTC().Format(time.RFC3339)
	left := at.Add(-margin).Sub(now)
	if left > notice {
		r.Status = StatusNone
		return r
	}
	r.Status = StatusDays
	r.DaysLeft = max(0, int(math.Ceil(float64(left)/float64(day))))
	return r
}
