package app

import (
	"strings"
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
)

func textReading(at time.Time, labels ...string) usage.Record {
	n := &usage.Norm{From: usage.ValuesFromText}
	for _, l := range labels {
		n.Limits = append(n.Limits, usage.NormLimit{Label: l})
	}
	return usage.Record{At: usage.FormatAt(at), OK: true, Norm: n}
}

func TestLimitWatch(t *testing.T) {
	at := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	const session, week, fable = "Current session", "Current week (all models)", "Current week (Fable)"
	var w limitWatch

	// The first reading has nothing to be compared with.
	rec := textReading(at, session, week, fable)
	if w.check(&rec, at); !rec.OK || rec.Error != nil {
		t.Fatalf("first: %+v", rec.Error)
	}

	// Two of the three are not read any more: the reading is a partial one.
	at = at.Add(5 * time.Minute)
	rec = textReading(at, fable)
	w.check(&rec, at)
	if rec.OK || rec.Error == nil || rec.Error.Stage != usage.StageCompare || rec.Error.Reason != usage.ReasonLimitMissing ||
		!strings.Contains(rec.Error.Detail, `"Current session", "Current week (all models)" was read before`) {
		t.Fatalf("two gone: %+v", rec.Error)
	}
	// And stays one for as long as they are missed.
	at = at.Add(23 * time.Hour)
	rec = textReading(at, fable)
	if w.check(&rec, at); rec.OK {
		t.Errorf("a day less an hour later: no error")
	}
	// An error the reading already has is left alone.
	rec = textReading(at, fable)
	rec.OK, rec.Error = false, &usage.Error{Stage: usage.StageParse, Reason: usage.ReasonUnexpectedFormat, Detail: "a line"}
	if w.check(&rec, at); rec.Error.Detail != "a line" {
		t.Errorf("replaced: %+v", rec.Error)
	}
	// A failed reading says nothing.
	rec = usage.Record{Error: &usage.Error{Reason: usage.ReasonTimeout}}
	if w.check(&rec, at); rec.Error.Reason != usage.ReasonTimeout {
		t.Errorf("failed reading: %+v", rec.Error)
	}
	// After a day they are taken as gone.
	at = at.Add(2 * time.Hour)
	rec = textReading(at, fable)
	if w.check(&rec, at); !rec.OK {
		t.Errorf("a day later: %+v", rec.Error)
	}

	// Back again, and gone again; but the limits claude attaches as data are
	// all there are, so that nothing is missed after them.
	rec = textReading(at, session, week, fable)
	w.check(&rec, at)
	at = at.Add(5 * time.Minute)
	rec = textReading(at, fable, week)
	rec.Norm.From = usage.ValuesFromReport
	if w.check(&rec, at); !rec.OK {
		t.Errorf("from the report: %+v", rec.Error)
	}
	rec = textReading(at, fable, week)
	if w.check(&rec, at); !rec.OK {
		t.Errorf("after the report: %+v", rec.Error)
	}
	// A label in other letters is the same limit.
	rec = textReading(at, "current week (fable)", week)
	if w.check(&rec, at); !rec.OK {
		t.Errorf("other letters: %+v", rec.Error)
	}
}

// Earlier records, such as those of the log at the start, count as read
// before; those that failed, or were partial, do not.
func TestLimitWatchSeed(t *testing.T) {
	at := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	old := textReading(at.Add(-30*time.Hour), "Old limit")
	old.Norm.From = "" // a record from before this was kept
	partial := textReading(at.Add(-time.Hour), "Only in a partial one")
	partial.OK = false
	var w limitWatch
	w.seed([]usage.Record{old, {At: usage.FormatAt(at.Add(-2 * time.Hour))}, partial,
		textReading(at.Add(-10*time.Minute), "Current session", "Current week (Fable)")})

	rec := textReading(at, "Current week (Fable)")
	w.check(&rec, at)
	if rec.OK || rec.Error.Detail != `"Current session" was read before and is not in the /usage text now` {
		t.Errorf("%+v", rec.Error)
	}
}
