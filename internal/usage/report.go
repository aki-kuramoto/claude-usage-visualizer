package usage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// Besides the text, claude attaches the limits to its /usage answer as data
// ("usage_report"): for each limit its kind, the percentage as a number and
// the reset time as a time. Nothing in it depends on wording or on how a date
// is written, so the values are taken from it when it is there. It is empty
// whenever claude answers with what it remembers instead of asking the usage
// endpoint, which is often; the text is read then. Neither is a published
// interface. When both are there they are compared (see Read), so that a
// change in either is noticed through the other.

// The kinds and groups the report uses, as far as this application knows
// them (Claude Code 2.1.300 to 2.1.358). Others are kept as they come.
const (
	KindSession      = "session"       // the five-hour limit
	KindWeeklyAll    = "weekly_all"    // the weekly limit for all models
	KindWeeklyScoped = "weekly_scoped" // a weekly limit for one model

	GroupSession = "session" // a period of five hours
	GroupWeekly  = "weekly"  // a period of a week
)

// The labels /usage prints for the known kinds. A limit read from the report
// gets the same label as one read from the text, so that the two stay one
// limit in the records whichever way a reading went.
const (
	labelSession   = "Current session"
	labelWeeklyAll = "Current week (all models)"
	labelWeekly    = "Current week"
)

// reportLimit is one entry of usage_report.rate_limits.limits.
type reportLimit struct {
	Kind     string   `json:"kind"`
	Group    string   `json:"group"`
	Percent  *float64 `json:"percent"`
	ResetsAt *string  `json:"resets_at"`
	Scope    *struct {
		Model *struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

// parseReport takes the limits out of claude's usage_report. It gives nil
// without an error when the report has none (claude answered from memory, or
// attached no report), and an error when it has something this application
// cannot use: the text is then read alone. raw is the list as it came.
func parseReport(report json.RawMessage) (limits []NormLimit, raw json.RawMessage, err *Error) {
	bad := func(format string, a ...any) ([]NormLimit, json.RawMessage, *Error) {
		return nil, nil, &Error{Stage: StageReport, Reason: ReasonUnexpectedFormat, Detail: fmt.Sprintf(format, a...)}
	}
	if len(bytes.TrimSpace(report)) == 0 || string(bytes.TrimSpace(report)) == "null" {
		return nil, nil, nil
	}
	var top struct {
		RateLimits *struct {
			Limits json.RawMessage `json:"limits"`
		} `json:"rate_limits"`
	}
	if e := json.Unmarshal(report, &top); e != nil {
		return bad("the usage report is not an object: %v", e)
	}
	if top.RateLimits == nil {
		return nil, nil, nil
	}
	raw = bytes.TrimSpace(top.RateLimits.Limits)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil
	}
	var entries []reportLimit
	if e := json.Unmarshal(raw, &entries); e != nil {
		return bad("the limits of the usage report are not a list of limits: %v", e)
	}
	if len(entries) == 0 {
		return nil, nil, nil
	}
	for i, e := range entries {
		if e.Percent == nil || math.IsNaN(*e.Percent) || *e.Percent < 0 {
			return bad("limit %d of the usage report (%q) has no percentage", i+1, e.Kind)
		}
		n := NormLimit{Kind: e.Kind, Group: e.groupOf(), UsedPct: int(math.Round(*e.Percent)), Label: e.label()}
		if e.ResetsAt != nil {
			t, perr := time.Parse(time.RFC3339, *e.ResetsAt)
			if perr != nil {
				return bad("limit %d of the usage report (%q) has a reset time that is no time: %q", i+1, e.Kind, *e.ResetsAt)
			}
			// To the minute, as the text gives it: the report's time is at
			// times a fraction of a second before or after the minute.
			s := t.Round(time.Minute).UTC().Format(time.RFC3339)
			n.ResetsAt = &s
		}
		limits = append(limits, n)
	}
	return limits, raw, nil
}

// groupOf is the limit's group, told from the kind when the report gives
// none.
func (e reportLimit) groupOf() string {
	switch {
	case e.Group != "":
		return e.Group
	case e.Kind == KindSession:
		return GroupSession
	case strings.HasPrefix(e.Kind, "weekly"):
		return GroupWeekly
	}
	return ""
}

// label is the label /usage prints for the limit, or empty for a kind this
// application does not know.
func (e reportLimit) label() string {
	switch e.Kind {
	case KindSession:
		return labelSession
	case KindWeeklyAll:
		return labelWeeklyAll
	case KindWeeklyScoped:
		if e.Scope != nil && e.Scope.Model != nil && e.Scope.Model.DisplayName != "" {
			return labelWeekly + " (" + e.Scope.Model.DisplayName + ")"
		}
	}
	return ""
}

// kindOfLabel tells a limit's kind and group from its label in the text.
// Labels this application does not know give empty ones.
func kindOfLabel(label string) (kind, group string) {
	switch {
	case label == labelSession:
		return KindSession, GroupSession
	case label == labelWeeklyAll:
		return KindWeeklyAll, GroupWeekly
	case strings.HasPrefix(label, labelWeekly+" (") && strings.HasSuffix(label, ")"):
		return KindWeeklyScoped, GroupWeekly
	case strings.HasPrefix(label, labelWeekly):
		return "", GroupWeekly
	}
	return "", ""
}

// How far the two readings of one limit may be apart and still agree: the
// text rounds the percentage, and its reset time moves by a minute or two
// between readings.
const (
	agreePct   = 1
	agreeReset = 2 * time.Minute
)

// compare checks the limits of the report against those read from the text.
// It gives what they disagree about, or empty when they agree. A reset time
// the text has but could not be converted is not a disagreement.
func compare(report, text []NormLimit) string {
	if len(report) != len(text) {
		return fmt.Sprintf("the usage report has %d limits, the text %d", len(report), len(text))
	}
	for i, r := range report {
		t := text[i]
		if d := r.UsedPct - t.UsedPct; d > agreePct || d < -agreePct {
			return fmt.Sprintf("%q is %d%% in the usage report, %d%% in the text", r.Label, r.UsedPct, t.UsedPct)
		}
		if t.ResetText != "" {
			continue
		}
		if (r.ResetsAt == nil) != (t.ResetsAt == nil) {
			return fmt.Sprintf("%q has a reset time only in %s", r.Label, map[bool]string{true: "the text", false: "the usage report"}[r.ResetsAt == nil])
		}
		if r.ResetsAt != nil {
			a, _ := time.Parse(time.RFC3339, *r.ResetsAt)
			b, _ := time.Parse(time.RFC3339, *t.ResetsAt)
			if absDuration(a.Sub(b)) > agreeReset {
				return fmt.Sprintf("%q resets at %s in the usage report, at %s in the text", r.Label, *r.ResetsAt, *t.ResetsAt)
			}
		}
	}
	return ""
}
