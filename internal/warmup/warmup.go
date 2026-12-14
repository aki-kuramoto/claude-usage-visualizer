// Package warmup decides when to send the minimal prompt that starts the
// five-hour limit's period, and keeps that decision from ever sending a
// burst of prompts.
//
// The five-hour period starts with the first use after the previous one has
// ended. The aim is to keep a period always running, at the cost of a tiny
// prompt now and then, with periods starting at the times the user chose
// (the warm_up_times setting), so that resets fall at predictable times.
//
// So the rule is to start a period whenever none is running, except:
//   - while a period is running, by the latest reading or because a prompt
//     of ours succeeded less than five hours ago;
//   - when a period started now would still be running at the next chosen
//     time (with Leeway), so that one could not start there: the prompt
//     waits for that time instead.
//
// Nothing is sent within MinGap of the last attempt, whatever the readings,
// the clock or the saved state say, and an attempt is saved before it is
// made, so that a crash cannot send twice.
package warmup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Period is the length of the five-hour limit's period.
const Period = 5 * time.Hour

// MinGap is the least time between two attempts.
const MinGap = 30 * time.Minute

// Leeway is how far past a chosen time a period may still end and count as
// leaving that time free: reset times vary by a minute or two.
const Leeway = 15 * time.Minute

// Clock is a time of day.
type Clock struct{ Hour, Minute int }

func (c Clock) String() string { return fmt.Sprintf("%02d:%02d", c.Hour, c.Minute) }

// clockPattern is a time of day: "8:00", "08:00", "23:59".
var clockPattern = regexp.MustCompile(`^([01]?[0-9]|2[0-3]):([0-5][0-9])$`)

// ParseTimes reads the warm_up_times setting: times of day as "HH:MM",
// separated by commas or spaces. Empty means off. The result is sorted, with
// duplicates removed.
func ParseTimes(s string) ([]Clock, error) {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	seen := map[Clock]bool{}
	var out []Clock
	for _, f := range fields {
		m := clockPattern.FindStringSubmatch(f)
		if m == nil {
			return nil, fmt.Errorf("%q is not a time of day as HH:MM", f)
		}
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		c := Clock{h, mi}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Hour*60+out[i].Minute < out[j].Hour*60+out[j].Minute
	})
	return out, nil
}

// Next is the first of the times strictly after t, in loc, or the zero time
// when there are none.
func Next(times []Clock, t time.Time, loc *time.Location) time.Time {
	if len(times) == 0 {
		return time.Time{}
	}
	lt := t.In(loc)
	for day := 0; day <= 2; day++ {
		d := lt.AddDate(0, 0, day)
		for _, c := range times {
			at := time.Date(d.Year(), d.Month(), d.Day(), c.Hour, c.Minute, 0, 0, loc)
			if at.After(t) {
				return at
			}
		}
	}
	return time.Time{} // not reached: some time of the next day is after t
}

// State is what is kept between runs.
type State struct {
	// LastAttemptAt is when a prompt was last sent, or about to be: it is
	// saved before the prompt goes out.
	LastAttemptAt time.Time `json:"last_attempt_at"`
	// StartedAt is when a prompt last succeeded (the model answered). A
	// period is taken as running until Period after it, whatever the
	// readings say.
	StartedAt time.Time `json:"started_at"`
	// LastSentAt is what the first version of this package called
	// LastAttemptAt; Load takes it over.
	LastSentAt time.Time `json:"last_sent_at,omitempty"`
}

// Decision is what Decide decided.
type Decision string

const (
	Off         Decision = "off"            // no times are set
	Malformed   Decision = "bad_times"      // the setting cannot be read
	Running     Decision = "period_running" // the latest reading shows a period running
	OwnRunning  Decision = "own_period"     // a prompt of ours succeeded less than Period ago
	WaitForTime Decision = "wait_for_time"  // a period started now would cover the next chosen time
	TooSoon     Decision = "too_soon"       // the last attempt was less than MinGap ago
	Send        Decision = "send"           // send now
)

// Decide decides at now whether to send. periodEnds is when the running
// five-hour period ends by the latest reading, or the zero time when the
// readings show none. On Send, the returned state has LastAttemptAt set to
// now, and must be saved before the prompt is sent; the caller sets
// StartedAt, and saves again, only once the prompt has succeeded. next is
// the next chosen time, for the log.
func Decide(st State, setting string, now, periodEnds time.Time, loc *time.Location) (State, Decision, time.Time) {
	times, err := ParseTimes(setting)
	if err != nil {
		return st, Malformed, time.Time{}
	}
	if len(times) == 0 {
		return st, Off, time.Time{}
	}
	next := Next(times, now, loc)
	switch {
	case periodEnds.After(now):
		return st, Running, next
	case !st.StartedAt.IsZero() && now.Before(st.StartedAt.Add(Period)) && !now.Before(st.StartedAt):
		return st, OwnRunning, next
	case now.Add(Period).After(next.Add(Leeway)):
		return st, WaitForTime, next
	}
	if gap := now.Sub(st.LastAttemptAt); !st.LastAttemptAt.IsZero() && gap < MinGap && gap > -MinGap {
		return st, TooSoon, next
	}
	st.LastAttemptAt = now
	return st, Send, next
}

// Load reads the state from path; a missing or unreadable file gives the
// zero state.
func Load(path string) State {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}
	}
	var st State
	if json.Unmarshal(data, &st) != nil {
		return State{}
	}
	if st.LastAttemptAt.IsZero() {
		st.LastAttemptAt = st.LastSentAt
	}
	st.LastSentAt = time.Time{}
	return st
}

// Save writes the state to path, through a temporary file so that a crash
// cannot leave half of it.
func Save(path string, st State) error {
	data, err := json.MarshalIndent(st, "", "  ")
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
