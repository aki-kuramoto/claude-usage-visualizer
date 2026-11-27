package usage

import (
	"strings"
	"time"
)

// WindowOf tells the length of a limit's period from its label, as /usage
// prints it: "Current session" is the five-hour limit, and every
// "Current week (...)" a weekly one. Other labels give zero.
func WindowOf(label string) time.Duration {
	switch {
	case label == "Current session":
		return 5 * time.Hour
	case strings.HasPrefix(label, "Current week"):
		return 7 * 24 * time.Hour
	}
	return 0
}
