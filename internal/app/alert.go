package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/expiry"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/oplog"
)

// This file decides when something that goes wrong is worth telling the user
// about outside the window. Every OS then only shows what is in State.Alerts.

// Alert is something wrong that does not go away by itself, or has not for a
// while. While there is one, the icon has a badge.
type Alert struct {
	// ID differs for every new alert, and stays the same for as long as the
	// alert lasts: a notification is shown once for each ID. Later alerts
	// have higher ones.
	ID    int    `json:"id"`
	What  string `json:"what"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// What an Alert, or a Check, is about.
const (
	AboutReading    = "reading"
	AboutExpiry     = "login_expiry"
	AboutResetCheck = "reset_check"
)

// Check is how looking something up besides the usage goes. It is kept in a
// file, so that a failure is noticed even if the application never runs for a
// whole day at a time. Times are as in State, or empty.
type Check struct {
	// OKAt is when it was last found out.
	OKAt string `json:"ok_at"`
	// FailingSince is when it first failed after that, or empty while it
	// does not fail.
	FailingSince string `json:"failing_since"`
}

const (
	// A failure that a new try is unlikely to mend is told about once the
	// try a minute later (RetryDelay) has failed too.
	lastingFailures = 2
	// Any other, such as a timeout, once it has gone on for this long and
	// this many readings.
	transientFor      = 10 * time.Minute
	transientFailures = 3
	// A check besides the usage may fail for this long.
	checkFailingFor = 24 * time.Hour
)

const (
	kindNotLoggedIn = "not_logged_in"
	// kindPartial is a reading of which only a part was understood.
	kindPartial = "partial"
)

// lastingKind tells whether a failed reading of this kind (see kindOf) is
// unlikely to mend itself.
func lastingKind(kind string) bool {
	switch kind {
	case "format", "not_found", "start", kindPartial:
		return true
	}
	return false
}

// readingWatch follows the failures of the readings since the last success.
type readingWatch struct {
	kind    string
	since   time.Time
	count   int
	lasting int // how many of the latest failures in a row were of a lasting kind
	alert   bool
}

// failed notes a failure at the time at, and sets alert once the user should
// be told. woke is whether the machine has just woken: how long it slept does
// not count.
func (w *readingWatch) failed(kind string, at time.Time, woke bool) {
	turned := w.count > 0 && (kind == kindNotLoggedIn) != (w.kind == kindNotLoggedIn)
	if turned || (woke && !w.alert) {
		*w = readingWatch{}
	}
	if w.count == 0 {
		w.since = at
	}
	w.kind = kind
	w.count++
	if lastingKind(kind) {
		w.lasting++
	} else {
		w.lasting = 0
	}
	if kind == kindNotLoggedIn || w.lasting >= lastingFailures ||
		(w.count >= transientFailures && at.Sub(w.since) >= transientFor) {
		w.alert = true
	}
}

// activeAlert is an alert without its text, which depends on the language.
type activeAlert struct {
	id   int
	kind string // of the failed reading
}

// setAlert starts, changes or ends the alert about what. A change between
// not being logged in and anything else makes a new alert, since the user has
// something else to do then. It must be called without the lock.
func (c *Controller) setAlert(what string, on bool, kind string) {
	c.mu.Lock()
	old, was := c.alerts[what]
	isNew := on && (!was || (kind == kindNotLoggedIn) != (old.kind == kindNotLoggedIn))
	switch {
	case isNew:
		c.lastAlert++
		c.alerts[what] = activeAlert{id: c.lastAlert, kind: kind}
	case on:
		c.alerts[what] = activeAlert{id: old.id, kind: kind}
	default:
		delete(c.alerts, what)
	}
	c.mu.Unlock()
	if isNew || (was && !on) {
		data := map[string]any{"what": what, "on": on}
		if kind != "" {
			data["error_kind"] = kind
		}
		c.log.Add(oplog.KindAlert, "", data)
	}
}

// alertList writes the alerts out in the language of text.
func alertList(active map[string]activeAlert, text map[string]string) []Alert {
	out := []Alert{}
	for _, what := range []string{AboutReading, AboutExpiry, AboutResetCheck} {
		a, ok := active[what]
		if !ok {
			continue
		}
		v := Alert{ID: a.id, What: what}
		switch {
		case what != AboutReading:
			v.Title, v.Body = text["notify_"+what+"_title"], text["notify_"+what+"_body"]
		case a.kind == kindNotLoggedIn:
			v.Title, v.Body = text["notify_logged_out_title"], text["notify_logged_out_body"]
		case a.kind == kindPartial:
			v.Title, v.Body = text["partial_title"], text["err_format_body"]
		default:
			v.Title, v.Body = text["err_"+a.kind+"_title"], text["notify_failing_body"]
			if more := text["err_"+a.kind+"_body"]; more != "" {
				v.Body += "\n" + more
			}
		}
		out = append(out, v)
	}
	return out
}

// checkOutcome is how one look at something besides the usage went.
type checkOutcome int

const (
	checkOK checkOutcome = iota
	checkFailed
	// checkNone: there was nothing to find out, for a reason that is no
	// failure or that the window tells in its own way.
	checkNone
)

// noteCheck keeps how a look at what went, and tells the user once it has
// failed for a day. The caller publishes the state.
func (c *Controller) noteCheck(what string, o checkOutcome, now time.Time) {
	c.mu.Lock()
	old := c.checks[what]
	v := old
	overdue := false
	switch o {
	case checkOK:
		v = Check{OKAt: FormatTime(now)}
	case checkNone:
		v.FailingSince = ""
	case checkFailed:
		since, err := time.Parse(time.RFC3339, v.FailingSince)
		if err != nil {
			since = now
			v.FailingSince = FormatTime(now)
		}
		overdue = now.Sub(since) >= checkFailingFor
	}
	var err error
	if v != old {
		c.checks[what] = v
		err = saveChecks(c.paths.Checks(), c.checks)
	}
	c.mu.Unlock()
	if err != nil {
		c.log.Add(oplog.KindError, "", map[string]any{"what": "saving how the checks went", "error": err.Error()})
	}
	c.setAlert(what, overdue, "")
}

// expiryOutcome is what a look at the login's expiry means for noteCheck.
// known is whether an expiry was ever found out here.
func expiryOutcome(s expiry.Status, known bool) checkOutcome {
	switch s {
	case expiry.StatusDays, expiry.StatusNone:
		return checkOK
	case expiry.StatusUnknown:
		return checkFailed
	case expiry.StatusNoDate:
		// Some logins may simply have no date. It is a failure only where
		// there used to be one.
		if known {
			return checkFailed
		}
	}
	return checkNone
}

// resetOutcome is what a step on claude.ai's usage page (see NoteReset) means
// for noteCheck. ok is false for a step that settles nothing.
func resetOutcome(step string) (o checkOutcome, ok bool) {
	switch step {
	case "none", "ready", "done", "pressed", "cancelled":
		return checkOK, true
	case "load_failed", "not_shown", "by_hand":
		return checkFailed, true
	case "login", "never_opened", "unavailable":
		return checkNone, true // no looking without a login, or a web view
	}
	return checkNone, false
}

// loadChecks reads the file saveChecks writes. Without one, or with one that
// cannot be read, the checks start afresh.
func loadChecks(path string) map[string]Check {
	out := map[string]Check{}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &out) != nil {
		out = map[string]Check{}
	}
	if out == nil { // the file says null
		out = map[string]Check{}
	}
	return out
}

// saveChecks writes through a temporary file, so that a crash cannot leave
// half of it.
func saveChecks(path string, checks map[string]Check) error {
	data, err := json.MarshalIndent(checks, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
