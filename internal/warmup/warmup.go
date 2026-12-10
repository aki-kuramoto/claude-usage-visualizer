// Package warmup decides when to send the minimal prompt that starts the
// five-hour limit's period at times the user chose (the warm_up_times
// setting), and keeps that decision from ever sending a burst of prompts.
//
// The five-hour period starts with the first use after the previous one has
// ended. Starting it at chosen times, at the cost of a tiny prompt, makes
// its resets fall at predictable times of the day.
//
// The safeguards, in order:
//   - Only one planned time is kept (State.NextAt). When it has passed, it is
//     moved to the first chosen time after now, and saved, before anything
//     is sent: times missed while the machine slept collapse into one, and a
//     crash right after saving loses that prompt rather than sending it
//     twice.
//   - Nothing is sent within MinGap of the last send (State.LastSentAt),
//     whatever the clock or the saved state say.
//   - The caller sends nothing while a five-hour period is already running.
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

// MinGap is the least time between two prompts.
const MinGap = 30 * time.Minute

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
	// Times is the setting NextAt was planned from; a different setting
	// means planning again.
	Times string `json:"times"`
	// NextAt is the one planned time; zero when off.
	NextAt time.Time `json:"next_at"`
	// LastSentAt is when a prompt was last sent (or about to be).
	LastSentAt time.Time `json:"last_sent_at"`
}

// Decision is what Step decided.
type Decision string

const (
	Off       Decision = "off"       // no times are set
	Planned   Decision = "planned"   // NextAt was (re)planned; nothing is due
	Waiting   Decision = "waiting"   // NextAt has not come
	Send      Decision = "send"      // NextAt has come: send now
	TooSoon   Decision = "too_soon"  // NextAt has come, but within MinGap of the last send
	Malformed Decision = "bad_times" // the setting cannot be read
)

// Step decides at now what to do, and returns the new state, to be saved
// before anything is sent. On Send, the new state already has LastSentAt set
// to now and NextAt moved past now.
func Step(st State, setting string, now time.Time, loc *time.Location) (State, Decision) {
	times, err := ParseTimes(setting)
	if err != nil {
		return State{LastSentAt: st.LastSentAt}, Malformed
	}
	if len(times) == 0 {
		return State{LastSentAt: st.LastSentAt}, Off
	}
	// A new setting, a first start, or a planned time further away than any
	// setting allows (the clock went back): plan from now, and send nothing
	// now. Turning the feature on never sends at once.
	if st.Times != setting || st.NextAt.IsZero() || st.NextAt.Sub(now) > 24*time.Hour+time.Minute {
		return State{Times: setting, NextAt: Next(times, now, loc), LastSentAt: st.LastSentAt}, Planned
	}
	if now.Before(st.NextAt) {
		return st, Waiting
	}
	// The planned time has come, perhaps long ago: plan the next from now,
	// so that missed times count once.
	st.NextAt = Next(times, now, loc)
	if gap := now.Sub(st.LastSentAt); !st.LastSentAt.IsZero() && gap < MinGap && gap > -MinGap {
		return st, TooSoon
	}
	st.LastSentAt = now
	return st, Send
}

// Load reads the state from path; a missing or unreadable file gives the
// zero state, which plans afresh and sends nothing at once.
func Load(path string) State {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}
	}
	var st State
	if json.Unmarshal(data, &st) != nil {
		return State{}
	}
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
