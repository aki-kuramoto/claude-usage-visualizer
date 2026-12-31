package usage

import "time"

// Window tells the length of a limit's period: five hours or a week, by its
// group, or by its label where the record has no group (see WindowOf). It is
// zero when neither tells.
func Window(l NormLimit) time.Duration {
	switch l.Group {
	case GroupSession:
		return 5 * time.Hour
	case GroupWeekly:
		return 7 * 24 * time.Hour
	}
	return WindowOf(l.Label)
}

// KindOf tells a limit's kind from its label, as /usage prints it, or gives
// empty for a label this application does not know.
func KindOf(label string) string {
	kind, _ := kindOfLabel(label)
	return kind
}

// WindowOf tells the length of a limit's period from its label, as /usage
// prints it: "Current session" is the five-hour limit, and every
// "Current week (...)" a weekly one. Other labels give zero.
func WindowOf(label string) time.Duration {
	switch _, group := kindOfLabel(label); group {
	case GroupSession:
		return 5 * time.Hour
	case GroupWeekly:
		return 7 * 24 * time.Hour
	}
	return 0
}
