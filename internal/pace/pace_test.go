package pace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/days"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
)

var jst = time.FixedZone("JST", 9*3600)

// rec makes a successful record at t with the given limits: label, used and
// reset time (zero for none).
func rec(t time.Time, limits ...any) usage.Record {
	n := &usage.Norm{}
	for i := 0; i < len(limits); i += 3 {
		l := usage.NormLimit{Label: limits[i].(string), UsedPct: limits[i+1].(int)}
		if r := limits[i+2].(time.Time); !r.IsZero() {
			s := r.UTC().Format(time.RFC3339)
			l.ResetsAt = &s
		}
		n.Limits = append(n.Limits, l)
	}
	return usage.Record{V: 1, ID: t.Format(time.RFC3339), At: t.Format(time.RFC3339), OK: true, Norm: n}
}

func find(t *testing.T, rep Report, label string) Limit {
	t.Helper()
	for _, l := range rep.Limits {
		if l.Label == label {
			return l
		}
	}
	t.Fatalf("no %q in %+v", label, rep.Limits)
	return Limit{}
}

func near(a, b float64) bool { return a-b < 0.06 && b-a < 0.06 }

// 92% of the weekly limit two hours before the reset, used at about one
// point an hour lately: that lasts, and the report says so.
func TestHighButLastsUntilReset(t *testing.T) {
	now := time.Date(2026, 11, 27, 5, 0, 0, 0, jst)
	reset := now.Add(2 * time.Hour)
	week := "Current week (all models)"
	var records []usage.Record
	for i := 3; i >= 0; i-- {
		records = append(records, rec(now.Add(-time.Duration(i)*time.Hour), week, 92-i, reset))
	}
	rep := Build(records, Options{Now: now, Loc: jst, Interval: time.Minute})
	l := find(t, rep, week)
	if rep.Status != "ok" || rep.MayBeOld || l.RemainingPct != 8 || !near(*l.HoursLeft, 2) {
		t.Fatalf("%+v / %+v", rep, l)
	}
	if !near(*l.BudgetPctPerHour, 4) || !near(*l.RecentPctPerHour3h, 1) || !near(*l.ProjectedAtResetPct, 94) {
		t.Errorf("budget %v recent %v projected %v", *l.BudgetPctPerHour, *l.RecentPctPerHour3h, *l.ProjectedAtResetPct)
	}
	if *l.RunsOutBeforeReset || l.RunsOutAt != "" || l.ProjectionBasis != "last 3 hours" {
		t.Errorf("%+v", l)
	}
	// Elapsed by the clock: 166 of 168 hours.
	if !near(*l.ElapsedPct, 98.8) || len(l.Pace) != 1 || l.Pace[0].Against != "time" ||
		!near(*l.Pace[0].Ratio, 0.93) || !near(l.Pace[0].DiffPoints, -6.8) {
		t.Errorf("elapsed %v pace %+v", *l.ElapsedPct, l.Pace)
	}
	text := strings.Join(rep.Summary, "\n")
	if !strings.Contains(text, "it lasts until the reset") || !strings.Contains(text, "no reason to hold back") {
		t.Errorf("summary:\n%s", text)
	}
}

// Used fast: it runs out before the reset, and the report says when.
func TestRunsOutBeforeReset(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	reset := now.Add(3 * time.Hour)
	s := "Current session"
	records := []usage.Record{
		rec(now.Add(-time.Hour), s, 40, reset),
		rec(now, s, 60, reset),
	}
	rep := Build(records, Options{Now: now, Loc: jst})
	l := find(t, rep, s)
	if l.ProjectionBasis != "last hour" || !near(*l.RecentPctPerHour1h, 20) || !*l.RunsOutBeforeReset {
		t.Fatalf("%+v", l)
	}
	// 40 points left at 20 an hour: two hours from now.
	if want := now.Add(2 * time.Hour).Format(time.RFC3339); l.RunsOutAt != want {
		t.Errorf("runs out at %s, want %s", l.RunsOutAt, want)
	}
	if rep.Tightest != s || !strings.Contains(strings.Join(rep.Summary, "\n"), "it runs out first, around") {
		t.Errorf("%+v", rep)
	}
}

// A reading in the middle of a reset belongs to the old period and is not
// used for the rate.
func TestRateStaysWithinThePeriod(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	s := "Current session"
	records := []usage.Record{
		rec(now.Add(-2*time.Hour), s, 95, now.Add(-time.Hour)), // the period before
		rec(now.Add(-50*time.Minute), s, 2, now.Add(4*time.Hour+10*time.Minute)),
		rec(now, s, 12, now.Add(4*time.Hour+10*time.Minute)),
	}
	l := find(t, Build(records, Options{Now: now, Loc: jst}), s)
	if l.RecentPctPerHour3h != nil || l.RecentPctPerHour1h == nil || !near(*l.RecentPctPerHour1h, 12) {
		t.Errorf("3h %v 1h %v", l.RecentPctPerHour3h, l.RecentPctPerHour1h)
	}
}

// A failed latest reading, an old reading and a remembered answer all make
// the values possibly out of date, each with its reason.
func TestMayBeOld(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	week := "Current week (all models)"
	ok := rec(now.Add(-20*time.Minute), week, 50, now.Add(48*time.Hour))
	failed := usage.Record{V: 1, ID: "f", At: now.Format(time.RFC3339),
		Error: &usage.Error{Stage: usage.StageWait, Reason: usage.ReasonTimeout, Detail: "no result"}}
	rep := Build([]usage.Record{ok, failed}, Options{Now: now, Loc: jst, Interval: time.Minute,
		SourceOf: func(id string) string { return "replayed" }})
	if rep.Status != "failed" || !rep.MayBeOld || !strings.Contains(rep.LastError, "timeout") {
		t.Fatalf("%+v", rep)
	}
	for _, want := range []string{"latest reading failed", "may not be running", "remembered"} {
		if !strings.Contains(rep.OldBecause, want) {
			t.Errorf("old_because %q lacks %q", rep.OldBecause, want)
		}
	}
	if empty := Build(nil, Options{Now: now}); empty.Status != "no_data" || len(empty.Limits) != 0 {
		t.Errorf("%+v", empty)
	}
}

// A five-hour period that has not begun has no reset time: no projection,
// and the summary says it begins with the next use.
func TestPeriodNotBegun(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	rep := Build([]usage.Record{rec(now, "Current session", 0, time.Time{})}, Options{Now: now, Loc: jst})
	l := find(t, rep, "Current session")
	if l.HoursLeft != nil || l.ProjectedAtResetPct != nil || l.ResetsAt != "" {
		t.Errorf("%+v", l)
	}
	if !strings.Contains(strings.Join(rep.Summary, "\n"), "begins with the next use") {
		t.Errorf("%v", rep.Summary)
	}
}

// With days.setay, the weekly limit also compares with the elapsed time by
// the days, and gives the budget per hour of the busiest kind of day.
func TestDaysMeasures(t *testing.T) {
	cal, err := days.Parse([]byte(`{
		kinds = { work = 1; off = 0; };
		weekdays = { mon = 'work'; tue = 'work'; wed = 'work'; thu = 'work'; fri = 'work'; sat = 'off'; sun = 'off'; };
	}`))
	if err != nil {
		t.Fatal(err)
	}
	// Friday noon; the week resets on Saturday at the start of the day.
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	reset := time.Date(2026, 11, 28, 0, 0, 0, 0, jst)
	week := "Current week (all models)"
	l := find(t, Build([]usage.Record{rec(now, week, 80, reset)}, Options{Now: now, Loc: jst, Calendar: cal}), week)
	// Saturday to Friday: five work days, of which four and a half have
	// passed.
	if l.ElapsedByUsageDaysPct == nil || !near(*l.ElapsedByUsageDaysPct, 90) {
		t.Fatalf("by usage days %v", l.ElapsedByUsageDaysPct)
	}
	if len(l.Pace) != 3 || l.Pace[1].Against != "usage_days" || l.Pace[2].Against != "days_ahead" {
		t.Errorf("pace %+v", l.Pace)
	}
	// Twelve working hours are left, all of the busiest kind: 20 points
	// over 12 hours.
	if l.BudgetPctPerHeaviestDayHour == nil || !near(*l.BudgetPctPerHeaviestDayHour, 1.67) {
		t.Errorf("budget per busiest hour %v", l.BudgetPctPerHeaviestDayHour)
	}
}

// LoadRecords reads the last hours across the UTC date, and goes back
// further when they have no successful reading.
func TestLoadRecords(t *testing.T) {
	dir := t.TempDir()
	write := func(day string, recs ...usage.Record) {
		var b strings.Builder
		for _, r := range recs {
			data, _ := json.Marshal(r)
			b.Write(data)
			b.WriteByte('\n')
		}
		b.WriteString("not json\n")
		os.WriteFile(filepath.Join(dir, "usage-"+day+".jsonl"), []byte(b.String()), 0o644)
	}
	now := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	s := "Current session"
	write("2026-11-25", rec(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC), s, 5, time.Time{}))
	write("2026-11-26", rec(time.Date(2026, 11, 26, 23, 0, 0, 0, time.UTC), s, 10, time.Time{}),
		rec(time.Date(2026, 11, 26, 20, 0, 0, 0, time.UTC), s, 8, time.Time{}))
	write("2026-11-27", rec(time.Date(2026, 11, 27, 0, 30, 0, 0, time.UTC), s, 12, time.Time{}))
	got, err := LoadRecords(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	// 23:00 and 00:30 are within three hours; 20:00 is the latest success
	// before them.
	var ats []string
	for _, r := range got {
		ats = append(ats, r.At[11:16])
	}
	if strings.Join(ats, ",") != "20:00,23:00,00:30" {
		t.Errorf("got %v", ats)
	}

	// Nothing recent: back to the latest success, two days before.
	got, _ = LoadRecords(dir, time.Date(2026, 11, 25, 20, 0, 0, 0, time.UTC))
	if len(got) != 1 || got[0].At[11:16] != "10:00" {
		t.Errorf("got %+v", got)
	}
}

// A limit reset by hand keeps its reset time, but its use drops: the rates
// count only the readings after the drop.
func TestRateStartsAfterADrop(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	reset := now.Add(5 * 24 * time.Hour)
	week := "Current week (Fable)"
	records := []usage.Record{
		rec(now.Add(-150*time.Minute), week, 60, reset),
		rec(now.Add(-120*time.Minute), week, 66, reset),
		rec(now.Add(-110*time.Minute), week, 10, reset), // reset by hand
		rec(now.Add(-60*time.Minute), week, 12, reset),
		rec(now, week, 14, reset),
	}
	l := find(t, Build(records, Options{Now: now, Loc: jst}), week)
	if l.RecentPctPerHour3h != nil {
		t.Errorf("3h rate %v from across the drop", *l.RecentPctPerHour3h)
	}
	if l.RecentPctPerHour1h == nil || !near(*l.RecentPctPerHour1h, 2) || l.ProjectionBasis != "last hour" {
		t.Errorf("1h rate %v basis %q", l.RecentPctPerHour1h, l.ProjectionBasis)
	}
}

// Right after a reset by hand there is no recent rate yet, and the average
// since the period began would count from before the reset: no projection,
// and a note says why.
func TestNoProjectionRightAfterADrop(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	reset := now.Add(5 * 24 * time.Hour)
	week := "Current week (all models)"
	records := []usage.Record{
		rec(now.Add(-60*time.Minute), week, 66, reset),
		rec(now.Add(-30*time.Minute), week, 17, reset), // reset by hand
		rec(now, week, 18, reset),
	}
	rep := Build(records, Options{Now: now, Loc: jst})
	l := find(t, rep, week)
	if l.ProjectedAtResetPct != nil || l.Note == "" {
		t.Errorf("projection %v note %q", l.ProjectedAtResetPct, l.Note)
	}
	if !strings.Contains(strings.Join(rep.Summary, "\n"), "No projection") {
		t.Errorf("%v", rep.Summary)
	}
}

// An ordinary reset changes the reset time: the average since the new
// period began is then a fair basis, with no note about a reset by hand.
func TestOrdinaryResetIsNotADrop(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, jst)
	s := "Current session"
	records := []usage.Record{
		rec(now.Add(-40*time.Minute), s, 90, now.Add(-30*time.Minute)),
		rec(now.Add(-20*time.Minute), s, 2, now.Add(4*time.Hour+30*time.Minute)),
		rec(now, s, 6, now.Add(4*time.Hour+30*time.Minute)),
	}
	l := find(t, Build(records, Options{Now: now, Loc: jst}), s)
	if l.Note != "" || l.ProjectionBasis != "since the period began" || l.ProjectedAtResetPct == nil {
		t.Errorf("note %q basis %q projected %v", l.Note, l.ProjectionBasis, l.ProjectedAtResetPct)
	}
}

// A reading understood in part is the latest: its percentages are current,
// and only the limit without a reset time has no pace.
func TestPartialReading(t *testing.T) {
	now := time.Date(2026, 12, 28, 8, 5, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour).Format(time.RFC3339)
	record := func(at time.Time, week usage.NormLimit, err *usage.Error) usage.Record {
		week.Label = "Current week (all models)"
		return usage.Record{At: at.Format(time.RFC3339), OK: err == nil, Error: err, Norm: &usage.Norm{Limits: []usage.NormLimit{
			{Label: "Current session", UsedPct: 18, ResetsAt: &reset}, week}}}
	}
	rep := Build([]usage.Record{
		record(now.Add(-10*time.Minute), usage.NormLimit{UsedPct: 60, ResetsAt: &reset}, nil),
		record(now.Add(-time.Minute), usage.NormLimit{UsedPct: 1, ResetText: "Jan 4, 2027, 5pm"},
			&usage.Error{Stage: usage.StageNormalize, Reason: usage.ReasonUnexpectedFormat, Detail: "x"}),
	}, Options{Now: now, Loc: time.UTC})
	if rep.Status != "partial" || rep.LastError == "" || rep.MayBeOld || len(rep.Limits) != 2 {
		t.Fatalf("%+v", rep)
	}
	if l := rep.Limits[1]; l.UsedPct != 1 || l.ResetText == "" || l.HoursLeft != nil || l.ProjectedAtResetPct != nil {
		t.Errorf("%+v", l)
	}
	if rep.Limits[0].HoursLeft == nil || !strings.Contains(strings.Join(rep.Summary, "\n"), "could not be read") {
		t.Errorf("%+v", rep)
	}
}

// What a limit is comes from its kind and group, whatever it is called; a
// record from before these were kept tells by the label.
func TestKindAndWindow(t *testing.T) {
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour).Format(time.RFC3339)
	rep := Build([]usage.Record{{At: now.Format(time.RFC3339), OK: true, Norm: &usage.Norm{Limits: []usage.NormLimit{
		{Label: "Session", Kind: usage.KindSession, Group: usage.GroupSession, UsedPct: 10, ResetsAt: &reset},
		{Label: "Current week (all models)", UsedPct: 20, ResetsAt: &reset},
		{Label: "Current week (Fable)", UsedPct: 30, ResetsAt: &reset},
		{Label: "Something new", UsedPct: 40, ResetsAt: &reset},
	}}}}, Options{Now: now, Loc: time.UTC})
	for i, want := range []struct {
		kind  string
		hours float64
	}{{usage.KindSession, 5}, {usage.KindWeeklyAll, 168}, {usage.KindWeeklyScoped, 168}, {"", 0}} {
		if l := rep.Limits[i]; l.Kind != want.kind || l.WindowHours != want.hours {
			t.Errorf("%s: kind %q, window %v h", l.Label, l.Kind, l.WindowHours)
		}
	}
}
