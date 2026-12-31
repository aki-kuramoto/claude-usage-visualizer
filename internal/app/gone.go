package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
)

// This file notices a limit that was read before and is not read now. It is
// the check that needs to know nothing about the form of claude's answer: a
// change in the text that makes the reader pass over a limit without a trace
// still shows here. (That is what Claude Code 2.1.358 did to the reader of
// the time: two of three limits went missing and the reading counted as
// good.)

// limitForget is how long a limit that is not read any more is missed. A
// limit can really go, with a change of plan; the limits claude attaches as
// data settle that at once, and without them this does.
const limitForget = 24 * time.Hour

// limitWatch remembers when each limit was last read, by its label.
type limitWatch struct {
	seen map[string]limitSeen
}

type limitSeen struct {
	label string
	at    time.Time
}

// seed takes the limits of earlier records, oldest first, as read before.
func (w *limitWatch) seed(records []usage.Record) {
	for i := range records {
		r := &records[i]
		at, err := time.Parse(time.RFC3339, r.At)
		if err != nil || !r.OK || r.Norm == nil {
			continue
		}
		w.note(r.Norm, at, r.Norm.From == usage.ValuesFromReport)
	}
}

// note takes the limits of a reading as read at at. whole says that they are
// all there are: the others are then forgotten.
func (w *limitWatch) note(n *usage.Norm, at time.Time, whole bool) {
	if w.seen == nil || whole {
		w.seen = map[string]limitSeen{}
	}
	for _, l := range n.Limits {
		w.seen[strings.ToLower(l.Label)] = limitSeen{label: l.Label, at: at}
	}
}

// check looks at a reading made at at. When its limits are from the text
// alone and one that was read within limitForget is not among them, the
// record is made a partial one that says so, unless it already says that
// something could not be read.
//
// The limits claude attached as data are taken as all there are: nothing is
// missed then.
func (w *limitWatch) check(rec *usage.Record, at time.Time) {
	if rec.Norm == nil {
		return // a failed reading says nothing about the limits
	}
	if rec.Norm.From == usage.ValuesFromReport {
		w.note(rec.Norm, at, true)
		return
	}
	have := map[string]bool{}
	for _, l := range rec.Norm.Limits {
		have[strings.ToLower(l.Label)] = true
	}
	var gone []string
	for key, s := range w.seen {
		switch {
		case have[key]:
		case at.Sub(s.at) > limitForget:
			delete(w.seen, key)
		default:
			gone = append(gone, fmt.Sprintf("%q", s.label))
		}
	}
	w.note(rec.Norm, at, false)
	if len(gone) == 0 || rec.Error != nil {
		return
	}
	sort.Strings(gone)
	rec.OK = false
	rec.Error = &usage.Error{Stage: usage.StageCompare, Reason: usage.ReasonLimitMissing,
		Detail: fmt.Sprintf("%s was read before and is not in the /usage text now", strings.Join(gone, ", "))}
}
