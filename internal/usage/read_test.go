package usage

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// newText is the start of the /usage text of Claude Code 2.1.358, taken on
// 2026-12-31: two of the limit lines have a part between the usage and the
// reset time, and the analysis heading has other words.
const newText = "You are currently using your subscription to power your Claude Code usage\n" +
	"\n" +
	"Current session: 2% used · 51m of 5h · resets Dec 31 at 1pm (Asia/Tokyo)\n" +
	"Current week (all models): 0% used · day 1 of 7 · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n" +
	"Current week (Fable): 0% used · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n" +
	"\n" +
	"What's contributing to your usage?\n" +
	"Approximate · sessions on this machine only · shares overlap\n" +
	"\n" +
	"Last 24h · 2395 requests · 11 sessions\n" +
	"  91%  Start fresh when you switch tasks · run /clear\n" +
	"  Top subagents: general-purpose 14%\n"

// newReport is the usage report that came with newText.
const newReport = `{"session":{"total_cost_usd":0},"rate_limits":{"limits":[` +
	`{"kind":"session","group":"session","percent":2,"resets_at":"2026-12-31T04:00:00+00:00","scope":null,"severity":"normal","is_active":true},` +
	`{"kind":"weekly_all","group":"weekly","percent":0,"resets_at":"2027-01-06T22:00:00+00:00","scope":null,"severity":"normal","is_active":false},` +
	`{"kind":"weekly_scoped","group":"weekly","percent":0,"resets_at":"2027-01-06T22:00:00+00:00","scope":{"model":{"display_name":"Fable"},"surface":null},"severity":"normal","is_active":false}],` +
	`"extra_usage":{"is_enabled":true}}}`

// emptyReport is what claude attaches when it answers from what it remembers.
const emptyReport = `{"session":{"total_cost_usd":0},"rate_limits":{"limits":null,"extra_usage":{"is_enabled":true}}}`

var readAt = time.Date(2026, 12, 31, 8, 51, 52, 0, tokyo)

func read(text, report string) Record {
	var r json.RawMessage
	if report != "" {
		r = json.RawMessage(report)
	}
	return Read("id", MethodStreamJSONResident, readAt, text, r)
}

// limits writes the limits out in one line each, to compare.
func limits(rec Record) string {
	if rec.Norm == nil {
		return "(no norm)"
	}
	var b strings.Builder
	for _, l := range rec.Norm.Limits {
		reset := "-"
		if l.ResetsAt != nil {
			reset = *l.ResetsAt
		}
		if l.ResetText != "" {
			reset = "?" + l.ResetText
		}
		fmt.Fprintf(&b, "%s|%s|%s|%d|%s\n", l.Label, l.Kind, l.Group, l.UsedPct, reset)
	}
	return b.String()
}

const newLimits = "Current session|session|session|2|2026-12-31T04:00:00Z\n" +
	"Current week (all models)|weekly_all|weekly|0|2027-01-06T22:00:00Z\n" +
	"Current week (Fable)|weekly_scoped|weekly|0|2027-01-06T22:00:00Z\n"

// The text of 2.1.358 is read in whole, with the new parts kept, and the
// report gives the same limits under the same labels.
func TestReadNewText(t *testing.T) {
	for _, tt := range []struct{ name, report, from string }{
		{"text alone", "", ValuesFromText},
		{"report empty", emptyReport, ValuesFromText},
		{"with the report", newReport, ValuesFromReport},
	} {
		rec := read(newText, tt.report)
		if !rec.OK || rec.Error != nil || rec.Warning != nil || rec.Norm.From != tt.from || limits(rec) != newLimits {
			t.Errorf("%s: %+v, error %+v, warning %+v, from %q\n%s", tt.name, rec, rec.Error, rec.Warning, rec.Norm.From, limits(rec))
		}
		if *rec.Norm.Source != SourceSubscription {
			t.Errorf("%s: source %v", tt.name, rec.Norm.Source)
		}
		raw := rec.Raw.Limits
		if len(raw) != 3 || len(raw[0].Extra) != 1 || raw[0].Extra[0] != "51m of 5h" || raw[1].Extra[0] != "day 1 of 7" ||
			raw[2].Extra != nil || *raw[0].ResetsAt != "Dec 31 at 1pm (Asia/Tokyo)" || len(rec.Raw.Unread) != 0 {
			t.Errorf("%s: raw %+v", tt.name, rec.Raw)
		}
		if (tt.from == ValuesFromReport) != (rec.Raw.Report != nil) {
			t.Errorf("%s: raw report %s", tt.name, rec.Raw.Report)
		}
	}
}

// Parts this application has never seen, in any order, do not hide a limit.
func TestReadUnknownParts(t *testing.T) {
	rec := read("Current session: 2.4% used (51m of 5h) · resets Dec 31 at 1pm (Asia/Tokyo) · something new\n"+
		"Current week (all models): 7% used\n"+
		"Current week (Fable): 0% used · paused\n", "")
	want := "Current session|session|session|2|2026-12-31T04:00:00Z\n" +
		"Current week (all models)|weekly_all|weekly|7|-\n" +
		"Current week (Fable)|weekly_scoped|weekly|0|-\n"
	if !rec.OK || limits(rec) != want {
		t.Fatalf("%+v, error %+v\n%s", rec, rec.Error, limits(rec))
	}
	if e := rec.Raw.Limits[0].Extra; len(e) != 2 || e[0] != "(51m of 5h)" || e[1] != "something new" {
		t.Errorf("extra: %q", e)
	}
}

// Without the report, a line that looks like a limit but cannot be read is
// not passed over: the rest is read, and the record is not OK.
func TestReadUnreadLine(t *testing.T) {
	text := "You are currently using your subscription to power your Claude Code usage\n\n" +
		"Current session: 98% left · resets Dec 31 at 1pm (Asia/Tokyo)\n" +
		"Current week (Fable): 0% used · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n"
	rec := read(text, emptyReport)
	if rec.OK || rec.Error == nil || rec.Error.Stage != StageParse || rec.Error.Reason != ReasonUnexpectedFormat ||
		!strings.Contains(rec.Error.Detail, "98% left") || rec.Warning != nil {
		t.Fatalf("%+v, error %+v", rec, rec.Error)
	}
	if limits(rec) != "Current week (Fable)|weekly_scoped|weekly|0|2027-01-06T22:00:00Z\n" || len(rec.Raw.Unread) != 1 {
		t.Errorf("%s, raw %+v", limits(rec), rec.Raw)
	}

	// With no limit left, it is the form that is wrong, not the login.
	rec = read("Current session: 98% left\n", "")
	if rec.OK || rec.Norm != nil || rec.Raw == nil || rec.Error.Reason != ReasonUnexpectedFormat {
		t.Errorf("nothing readable: %+v, error %+v", rec, rec.Error)
	}

	// With the report, nothing is missing: a warning says that the text
	// could not be read.
	rec = read(text, newReport)
	if !rec.OK || rec.Error != nil || rec.Warning == nil || rec.Warning.Reason != ReasonUnexpectedFormat ||
		!strings.Contains(rec.Warning.Detail, "98% left") || limits(rec) != newLimits {
		t.Errorf("with the report: %+v, error %+v, warning %+v\n%s", rec, rec.Error, rec.Warning, limits(rec))
	}
}

// A text the reader can make nothing of leaves the report's values.
func TestReadReportAlone(t *testing.T) {
	for _, text := range []string{"", "Usage\n  session  2 percent\n", "Total cost: $0.0000\n"} {
		rec := read(text, newReport)
		if !rec.OK || rec.Warning == nil || rec.Warning.Stage != StageParse || limits(rec) != newLimits || rec.Norm.Source != nil {
			t.Errorf("%q: %+v, error %+v, warning %+v", text, rec, rec.Error, rec.Warning)
		}
	}
}

// The reset time of the text in an unknown form costs nothing with the
// report.
func TestReadResetOnlyInReport(t *testing.T) {
	text := strings.Replace(newText, "resets Dec 31 at 1pm (Asia/Tokyo)", "resets this afternoon", 1)
	rec := read(text, newReport)
	if !rec.OK || rec.Warning == nil || rec.Warning.Stage != StageNormalize || limits(rec) != newLimits {
		t.Errorf("%+v, error %+v, warning %+v\n%s", rec, rec.Error, rec.Warning, limits(rec))
	}
}

// Both read, and they say different things: the record is not OK.
func TestReadDisagree(t *testing.T) {
	for _, tt := range []struct{ name, old, new, detail string }{
		{"percentage", "Current session: 2% used", "Current session: 12% used", `"Current session" is 2% in the usage report, 12% in the text`},
		{"reset time", "resets Dec 31 at 1pm", "resets Dec 31 at 3pm", "resets at"},
		{"reset only in the report", " · 51m of 5h · resets Dec 31 at 1pm (Asia/Tokyo)", "", "reset time only in the usage report"},
		{"fewer in the text", "Current week (Fable): 0% used · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n", "", "3 limits, the text 2"},
	} {
		text := strings.Replace(newText, tt.old, tt.new, 1)
		if text == newText {
			t.Fatalf("%s: nothing replaced", tt.name)
		}
		rec := read(text, newReport)
		if rec.OK || rec.Error == nil || rec.Error.Stage != StageCompare || rec.Error.Reason != ReasonReadersDisagree ||
			!strings.Contains(rec.Error.Detail, tt.detail) || limits(rec) != newLimits {
			t.Errorf("%s: %+v, error %+v\n%s", tt.name, rec, rec.Error, limits(rec))
		}
	}

	// A difference within what rounding and the wandering reset time explain
	// is none.
	text := strings.Replace(newText, "Current session: 2% used", "Current session: 3% used", 1)
	text = strings.Replace(text, "resets Dec 31 at 1pm", "resets Dec 31 at 12:59pm", 1)
	if rec := read(text, newReport); !rec.OK || rec.Warning != nil || limits(rec) != newLimits {
		t.Errorf("close enough: %+v, error %+v", rec, rec.Error)
	}

	// A limit only the text has is kept too.
	rec := read(strings.Replace(newText, "\n\nWhat's", "\nCurrent week (Sonnet): 5% used · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n\nWhat's", 1), newReport)
	if rec.OK || rec.Error.Reason != ReasonReadersDisagree ||
		limits(rec) != newLimits+"Current week (Sonnet)|weekly_scoped|weekly|5|2027-01-06T22:00:00Z\n" {
		t.Errorf("more in the text: error %+v\n%s", rec.Error, limits(rec))
	}
	// But not when the two share no label: the labels may have changed.
	renamed := "Session: 2% used\nWeek: 0% used\n"
	rec = read(renamed, newReport)
	if rec.OK || rec.Error.Reason != ReasonReadersDisagree || limits(rec) != newLimits {
		t.Errorf("other labels: error %+v\n%s", rec.Error, limits(rec))
	}
}

// A report this application cannot use is left alone, with a warning.
func TestReadBadReport(t *testing.T) {
	for _, report := range []string{
		`[1,2]`,
		`{"rate_limits":{"limits":{"session":{"percent":2}}}}`,
		`{"rate_limits":{"limits":[{"kind":"session","used":2}]}}`,
		`{"rate_limits":{"limits":[{"kind":"session","percent":2,"resets_at":"soon"}]}}`,
	} {
		rec := read(newText, report)
		if !rec.OK || rec.Warning == nil || rec.Warning.Stage != StageReport || rec.Norm.From != ValuesFromText || limits(rec) != newLimits {
			t.Errorf("%s: %+v, error %+v, warning %+v", report, rec, rec.Error, rec.Warning)
		}
	}
	// One without limits is nothing wrong.
	for _, report := range []string{``, `null`, `{}`, `{"rate_limits":{}}`, `{"rate_limits":{"limits":[]}}`, emptyReport} {
		if rec := read(newText, report); !rec.OK || rec.Warning != nil || rec.Norm.From != ValuesFromText {
			t.Errorf("%s: %+v, warning %+v", report, rec, rec.Warning)
		}
	}
	// Neither has a limit: as before, that is what a claude without a plan
	// answers.
	if rec := read("Total cost: $0.0000\n", emptyReport); rec.OK || rec.Raw != nil || rec.Error.Reason != ReasonNoLimits {
		t.Errorf("no limits: %+v, error %+v", rec, rec.Error)
	}
}

// What the report alone decides: kinds this application does not know, no
// reset time, a time off the minute.
func TestReadReportForms(t *testing.T) {
	report := `{"rate_limits":{"limits":[` +
		`{"kind":"session","group":"session","percent":2.6,"resets_at":null},` +
		`{"kind":"weekly_all","percent":0,"resets_at":"2027-01-06T21:59:59.847448+00:00"},` +
		`{"kind":"weekly_scoped","group":"weekly","percent":1,"resets_at":"2027-01-07T07:00:00.2+09:00","scope":{"model":null,"surface":"code"}},` +
		`{"kind":"daily_all","group":"daily","percent":40,"resets_at":"2026-12-31T15:00:00Z"}]}}`
	text := "Current session: 3% used\n" +
		"Current week (all models): 0% used · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n" +
		"Current week (Claude Code): 1% used · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n" +
		"Today: 40% used · resets Jan 1, 2027 at 12am (Asia/Tokyo)\n"
	want := "Current session|session|session|3|-\n" +
		"Current week (all models)|weekly_all|weekly|0|2027-01-06T22:00:00Z\n" +
		"Current week (Claude Code)|weekly_scoped|weekly|1|2027-01-06T22:00:00Z\n" +
		"Today|daily_all|daily|40|2026-12-31T15:00:00Z\n"
	rec := read(text, report)
	if !rec.OK || rec.Warning != nil || rec.Norm.From != ValuesFromReport || limits(rec) != want {
		t.Errorf("%+v, error %+v, warning %+v\n%s", rec, rec.Error, rec.Warning, limits(rec))
	}
	// Without a text to take the labels from, the kinds do.
	rec = read("", report)
	if !rec.OK || !strings.Contains(limits(rec), "weekly_scoped|weekly_scoped|weekly|1|") || !strings.Contains(limits(rec), "daily_all|daily_all|daily|40|") {
		t.Errorf("no text:\n%s", limits(rec))
	}
}

func TestWindow(t *testing.T) {
	week := 7 * 24 * time.Hour
	for _, tt := range []struct {
		l    NormLimit
		want time.Duration
	}{
		{NormLimit{Label: "Current session", Group: GroupSession}, 5 * time.Hour},
		{NormLimit{Label: "Something else", Group: GroupSession}, 5 * time.Hour},
		{NormLimit{Label: "Something else", Group: GroupWeekly}, week},
		// Records from before the group was kept.
		{NormLimit{Label: "Current session"}, 5 * time.Hour},
		{NormLimit{Label: "Current week (all models)"}, week},
		{NormLimit{Label: "Current week (Fable)"}, week},
		{NormLimit{Label: "Today", Group: "daily"}, 0},
		{NormLimit{Label: "Something else"}, 0},
	} {
		if got := Window(tt.l); got != tt.want {
			t.Errorf("%+v: %v", tt.l, got)
		}
	}
}
