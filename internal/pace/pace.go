// Package pace works out, from the usage records the application keeps, how
// the use of each limit compares with the time that has passed and with
// what is left, in figures an agent can decide by.
//
// A plain percentage misleads near a reset: 92% used of a weekly limit that
// resets in two hours leaves plenty for those two hours, yet reads as
// "almost exhausted". So besides the percentage, the report gives the time
// left, the rate the rest allows until the reset, the recent rate of use,
// and where that rate would end up by the reset.
package pace

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/days"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
)

// Report is what get_usage returns.
type Report struct {
	// Now is the time the report was made, with the local offset.
	Now string `json:"now"`
	// Status is "ok" when the latest reading succeeded, "failed" when it
	// did not (the limits are then from the last reading that did),
	// "partial" when it was understood only in part (the limits are current,
	// but something is missing from them; LastError says what), or
	// "no_data" when nothing has been read yet.
	Status string `json:"status"`
	// LastError says why the latest reading failed, wholly or in part.
	LastError string `json:"last_error,omitempty"`
	// ReadAt is when the values below were read, and AgeSeconds how long
	// ago that was.
	ReadAt     string `json:"read_at,omitempty"`
	AgeSeconds int64  `json:"age_seconds,omitempty"`
	// MayBeOld is true when the values may not be current; OldBecause says
	// why.
	MayBeOld   bool   `json:"may_be_old"`
	OldBecause string `json:"old_because,omitempty"`
	// Tightest names the limit with the least room: the one projected to
	// end up highest by its reset.
	Tightest string  `json:"tightest,omitempty"`
	Limits   []Limit `json:"limits"`
	// Summary says the same in a few sentences.
	Summary []string `json:"summary"`
}

// Limit is one limit, as of the reading.
type Limit struct {
	Label string `json:"label"`
	// Kind is what the limit is: "session" (the five-hour limit),
	// "weekly_all" (the weekly limit for all models) or "weekly_scoped" (a
	// weekly limit for one model). It is absent when not known.
	Kind         string `json:"kind,omitempty"`
	UsedPct      int    `json:"used_pct"`
	RemainingPct int    `json:"remaining_pct"`
	// ResetsAt is when the limit resets (local offset); HoursLeft is the
	// time until then. Both are absent while a five-hour period has not
	// begun (it begins with the next use), and when the reset time could not
	// be read: ResetText then has it as Claude Code printed it.
	ResetsAt    string   `json:"resets_at,omitempty"`
	ResetText   string   `json:"reset_text,omitempty"`
	HoursLeft   *float64 `json:"hours_left,omitempty"`
	WindowHours float64  `json:"window_hours"`

	// The share of the period that has passed, in percent: by the clock;
	// counting only the days Claude is used, weighted as days.setay says
	// (the triangle above the weekly bars); and judged by the days still
	// ahead (the triangle below). The last two need days.setay and a
	// weekly limit.
	ElapsedPct            *float64 `json:"elapsed_pct,omitempty"`
	ElapsedByUsageDaysPct *float64 `json:"elapsed_by_usage_days_pct,omitempty"`
	ElapsedByDaysAheadPct *float64 `json:"elapsed_by_days_ahead_pct,omitempty"`

	// How the use compares with each of those: the ratio (used ÷ elapsed;
	// 1 is exactly on pace, above 1 ahead of it) and the difference in
	// percentage points (used − elapsed).
	Pace []Comparison `json:"pace,omitempty"`

	// BudgetPctPerHour is the rate that uses exactly what is left by the
	// reset. BudgetPctPerHeaviestDayHour is the same counted only over the
	// hours of the days ahead, weighted by days.setay: the rate an hour of
	// the busiest kind of day may use.
	BudgetPctPerHour            *float64 `json:"budget_pct_per_hour,omitempty"`
	BudgetPctPerHeaviestDayHour *float64 `json:"budget_pct_per_heaviest_day_hour,omitempty"`

	// The rate of use recently, from the readings of the last hour and the
	// last three hours, in percentage points per hour.
	RecentPctPerHour1h *float64 `json:"recent_pct_per_hour_1h,omitempty"`
	RecentPctPerHour3h *float64 `json:"recent_pct_per_hour_3h,omitempty"`

	// The projection: where the limit ends up by the reset if use goes on
	// at the rate ProjectionBasis names. RunsOutBeforeReset tells whether
	// it reaches 100% first, and RunsOutAt when.
	ProjectionBasis string `json:"projection_basis,omitempty"`
	// Note explains a missing projection.
	Note                string   `json:"note,omitempty"`
	ProjectedAtResetPct *float64 `json:"projected_at_reset_pct,omitempty"`
	RunsOutBeforeReset  *bool    `json:"runs_out_before_reset,omitempty"`
	RunsOutAt           string   `json:"runs_out_at,omitempty"`
}

// Comparison compares the use with one measure of the time elapsed.
type Comparison struct {
	Against    string   `json:"against"` // "time", "usage_days" or "days_ahead"
	Ratio      *float64 `json:"ratio,omitempty"`
	DiffPoints float64  `json:"diff_points"`
}

// Options are what the report needs besides the records.
type Options struct {
	Now time.Time
	Loc *time.Location
	// Calendar is days.setay, or nil.
	Calendar *days.Calendar
	// Interval is how often the application reads the usage; a reading
	// much older than that means the application has stopped.
	Interval time.Duration
	// SourceOf tells where claude's answer for a reading came from (see
	// claude.Source), or "" when unknown.
	SourceOf func(id string) string
}

// Build makes the report from the records, oldest first.
func Build(records []usage.Record, o Options) Report {
	if o.Loc == nil {
		o.Loc = time.Local
	}
	rep := Report{Now: o.Now.In(o.Loc).Format(time.RFC3339), Limits: []Limit{}, Summary: []string{}}
	var latest, latestOK *usage.Record
	for i := range records {
		r := &records[i]
		latest = r
		if r.Norm != nil {
			latestOK = r
		}
	}
	switch {
	case latestOK == nil:
		rep.Status = "no_data"
		if latest != nil && latest.Error != nil {
			rep.LastError = latest.Error.Detail
		}
		rep.Summary = append(rep.Summary, "No usage has been read yet.")
		return rep
	case latest != latestOK:
		rep.Status = "failed"
		if latest.Error != nil {
			rep.LastError = fmt.Sprintf("%s / %s: %s", latest.Error.Stage, latest.Error.Reason, latest.Error.Detail)
		}
	case !latest.OK:
		rep.Status = "partial"
		if latest.Error != nil {
			rep.LastError = fmt.Sprintf("%s / %s: %s", latest.Error.Stage, latest.Error.Reason, latest.Error.Detail)
		}
	default:
		rep.Status = "ok"
	}

	at, _ := time.Parse(time.RFC3339, latestOK.At)
	rep.ReadAt = at.In(o.Loc).Format(time.RFC3339)
	rep.AgeSeconds = int64(o.Now.Sub(at) / time.Second)
	var why []string
	if rep.Status == "failed" {
		why = append(why, "the latest reading failed, so these are the last values read")
	}
	if o.Interval > 0 && o.Now.Sub(at) > 3*o.Interval+time.Minute {
		why = append(why, fmt.Sprintf("nothing has been read for %s; the application may not be running", span(o.Now.Sub(at))))
	}
	if o.SourceOf != nil {
		switch src := o.SourceOf(latestOK.ID); src {
		case "replayed", "failed":
			why = append(why, "claude answered with values it remembered, without reaching the usage endpoint (it had turned claude down)")
		}
	}
	rep.MayBeOld = len(why) > 0
	rep.OldBecause = strings.Join(why, "; ")

	history := readingsOf(records)
	now := readingOf(latestOK)
	var tightest *Limit
	for _, nl := range latestOK.Norm.Limits {
		l := build(nl, now, history, o)
		rep.Limits = append(rep.Limits, l)
	}
	for i := range rep.Limits {
		l := &rep.Limits[i]
		if l.ProjectedAtResetPct == nil {
			continue
		}
		if tightest == nil || *l.ProjectedAtResetPct > *tightest.ProjectedAtResetPct {
			tightest = l
		}
	}
	if tightest != nil {
		rep.Tightest = tightest.Label
	}
	rep.Summary = summarize(rep, o)
	return rep
}

// reading is one successful record, as the report uses it.
type reading struct {
	at     time.Time
	limits map[string]value
}

type value struct {
	used   int
	resets time.Time // zero when there is no reset time
}

// kindOf is the limit's kind, told from the label for a record from before
// the kind was kept.
func kindOf(nl usage.NormLimit) string {
	if nl.Kind != "" {
		return nl.Kind
	}
	return usage.KindOf(nl.Label)
}

func readingOf(r *usage.Record) reading {
	at, _ := time.Parse(time.RFC3339, r.At)
	rd := reading{at: at, limits: map[string]value{}}
	for _, l := range r.Norm.Limits {
		v := value{used: l.UsedPct}
		if l.ResetsAt != nil {
			v.resets, _ = time.Parse(time.RFC3339, *l.ResetsAt)
		}
		rd.limits[l.Label] = v
	}
	return rd
}

func readingsOf(records []usage.Record) []reading {
	var out []reading
	for i := range records {
		if records[i].Norm != nil {
			out = append(out, readingOf(&records[i]))
		}
	}
	return out
}

// samePeriod tells whether two reset times belong to the same period: claude
// gives the reset time with a little jitter between readings.
func samePeriod(a, b time.Time) bool {
	if a.IsZero() || b.IsZero() {
		return a.IsZero() == b.IsZero()
	}
	d := a.Sub(b)
	return d < 10*time.Minute && d > -10*time.Minute
}

// recentRate is the rate of use of label, in percentage points per hour,
// over about the span before now, within the current period. It needs
// readings that cover at least two thirds of the span, so that "the last
// three hours" means about that.
func recentRate(history []reading, label string, now reading, span time.Duration) (float64, bool) {
	cur := now.limits[label]
	from, dropped := lastDrop(history, label, now)
	if dropped && from == len(history) {
		return 0, false // the reset came with the latest reading
	}
	for _, r := range history[from:] {
		if r.at.Before(now.at.Add(-span)) || !r.at.Before(now.at) {
			continue
		}
		v, ok := r.limits[label]
		if !ok || !samePeriod(v.resets, cur.resets) {
			continue
		}
		hours := now.at.Sub(r.at).Hours()
		if hours < span.Hours()*2/3 {
			return 0, false
		}
		return math.Max(0, float64(cur.used-v.used)/hours), true
	}
	return 0, false
}

// lastDrop finds where the use of label last dropped before now: a limit
// can be reset without its reset time changing (as when the user resets
// one by hand), so a drop marks the start of a period too. from is the
// index in history of the first reading after the drop (len(history) when
// the drop came with now itself), and dropped whether there was one.
// A drop that comes with a new reset time is an ordinary reset, which the
// reset times already tell apart.
func lastDrop(history []reading, label string, now reading) (from int, dropped bool) {
	var prev value
	seen := false
	for i, r := range history {
		v, ok := r.limits[label]
		if !ok || !r.at.Before(now.at) {
			continue
		}
		if seen && v.used < prev.used && samePeriod(v.resets, prev.resets) {
			from, dropped = i, true
		}
		prev, seen = v, true
	}
	if cur, ok := now.limits[label]; ok && seen && cur.used < prev.used && samePeriod(cur.resets, prev.resets) {
		return len(history), true
	}
	return from, dropped
}

func build(nl usage.NormLimit, now reading, history []reading, o Options) Limit {
	cur := now.limits[nl.Label]
	window := usage.Window(nl)
	l := Limit{
		Label: nl.Label, Kind: kindOf(nl), UsedPct: nl.UsedPct, RemainingPct: max(0, 100-nl.UsedPct),
		WindowHours: window.Hours(), ResetText: nl.ResetText,
	}
	if r1, ok := recentRate(history, nl.Label, now, time.Hour); ok {
		l.RecentPctPerHour1h = round(r1, 2)
	}
	if r3, ok := recentRate(history, nl.Label, now, 3*time.Hour); ok {
		l.RecentPctPerHour3h = round(r3, 2)
	}
	if cur.resets.IsZero() || window == 0 {
		return l // a period that has not begun, or an unknown limit
	}

	// The time is the time of the report, not of the reading: the reset
	// draws nearer whether or not anything is read.
	left := cur.resets.Sub(o.Now)
	if left < 0 {
		left = 0
	}
	hoursLeft := left.Hours()
	l.ResetsAt = cur.resets.In(o.Loc).Format(time.RFC3339)
	l.HoursLeft = round(hoursLeft, 2)
	elapsed := clamp(1 - left.Hours()/window.Hours())
	l.ElapsedPct = round(elapsed*100, 1)
	compare := func(against string, frac float64) {
		c := Comparison{Against: against, DiffPoints: *round(float64(nl.UsedPct)-frac*100, 1)}
		if frac > 0 {
			c.Ratio = round(float64(nl.UsedPct)/(frac*100), 2)
		}
		l.Pace = append(l.Pace, c)
	}
	compare("time", elapsed)

	var ahead float64
	haveAhead := false
	if o.Calendar != nil && window >= 24*time.Hour {
		start := cur.resets.Add(-window)
		if f, ok := o.Calendar.Elapsed(start, cur.resets, o.Now, o.Loc); ok {
			l.ElapsedByUsageDaysPct = round(f*100, 1)
			compare("usage_days", f)
		}
		if f, ok := o.Calendar.ElapsedAhead(start, cur.resets, o.Now, o.Loc); ok {
			l.ElapsedByDaysAheadPct = round(f*100, 1)
			compare("days_ahead", f)
			ahead, haveAhead = f, true
		}
	}

	remaining := float64(l.RemainingPct)
	if hoursLeft > 0 {
		l.BudgetPctPerHour = round(remaining/hoursLeft, 2)
	}
	if haveAhead {
		// ElapsedAhead is 1 − (hours left, each weighed against the
		// heaviest kind of day) ÷ the period, so the weighted hours left
		// are (1 − ahead) × the period.
		if weighted := (1 - ahead) * window.Hours(); weighted > 0 {
			l.BudgetPctPerHeaviestDayHour = round(remaining/weighted, 2)
		}
	}

	// The projection uses the steadiest recent rate there is.
	var rate float64
	switch {
	case l.RecentPctPerHour3h != nil:
		rate, l.ProjectionBasis = *l.RecentPctPerHour3h, "last 3 hours"
	case l.RecentPctPerHour1h != nil:
		rate, l.ProjectionBasis = *l.RecentPctPerHour1h, "last hour"
	case elapsed > 0:
		if _, dropped := lastDrop(history, nl.Label, now); dropped {
			// Reset by hand within the period: an average since the
			// period began would count from before the reset.
			l.Note = "the use dropped recently (reset by hand?); the rate is known once about an hour has been read since"
			return l
		}
		rate, l.ProjectionBasis = float64(nl.UsedPct)/(elapsed*window.Hours()), "since the period began"
	default:
		return l
	}
	projected := float64(nl.UsedPct) + rate*hoursLeft
	l.ProjectedAtResetPct = round(projected, 1)
	runsOut := projected >= 100 && nl.UsedPct < 100
	if nl.UsedPct >= 100 {
		runsOut = hoursLeft > 0
	}
	l.RunsOutBeforeReset = &runsOut
	if runsOut && rate > 0 && nl.UsedPct < 100 {
		hours := (100 - float64(nl.UsedPct)) / rate
		l.RunsOutAt = o.Now.Add(time.Duration(hours * float64(time.Hour))).In(o.Loc).Format(time.RFC3339)
	}
	return l
}

func summarize(rep Report, o Options) []string {
	var out []string
	if rep.MayBeOld {
		out = append(out, "These values may be out of date: "+rep.OldBecause+".")
	}
	for _, l := range rep.Limits {
		s := fmt.Sprintf("%s: %d%% used", l.Label, l.UsedPct)
		if l.HoursLeft == nil {
			if l.ResetText != "" {
				s += fmt.Sprintf("; its reset time could not be read (%q), so nothing can be said about the pace.", l.ResetText)
			} else if l.WindowHours > 0 && l.WindowHours < 24 {
				s += "; its five-hour period begins with the next use."
			} else {
				s += "."
			}
			out = append(out, s)
			continue
		}
		reset, _ := time.Parse(time.RFC3339, l.ResetsAt)
		s += fmt.Sprintf(", resets in %s (%s). %d%% is left, %.2f points per hour until the reset",
			span(time.Duration(*l.HoursLeft*float64(time.Hour))), reset.Format("Mon 15:04"), l.RemainingPct, deref(l.BudgetPctPerHour))
		if l.BudgetPctPerHeaviestDayHour != nil {
			s += fmt.Sprintf(" (%.2f per hour of the busiest kind of day)", *l.BudgetPctPerHeaviestDayHour)
		}
		s += "."
		if l.Note != "" {
			s += " No projection: " + l.Note + "."
		}
		if l.ProjectedAtResetPct != nil {
			basis := "the rate of the " + l.ProjectionBasis
			if l.ProjectionBasis == "since the period began" {
				basis = "the average rate " + l.ProjectionBasis
			}
			s += fmt.Sprintf(" At %s (%.2f points per hour) it would reach %.1f%% by the reset",
				basis, rateOf(l), *l.ProjectedAtResetPct)
			if *l.RunsOutBeforeReset {
				if l.RunsOutAt != "" {
					t, _ := time.Parse(time.RFC3339, l.RunsOutAt)
					s += fmt.Sprintf(": it runs out first, around %s.", t.Format("Mon 15:04"))
				} else {
					s += ": it has run out until the reset."
				}
			} else {
				s += ": it lasts until the reset."
			}
		}
		out = append(out, s)
	}
	if rep.Tightest != "" {
		out = append(out, fmt.Sprintf("The tightest limit is %s.", rep.Tightest))
	}
	out = append(out, "A high percentage shortly before the reset is no reason to hold back by itself: what matters is whether what is left lasts until the reset at the expected rate.")
	return out
}

func rateOf(l Limit) float64 {
	switch l.ProjectionBasis {
	case "last 3 hours":
		return deref(l.RecentPctPerHour3h)
	case "last hour":
		return deref(l.RecentPctPerHour1h)
	}
	if l.ElapsedPct == nil || *l.ElapsedPct == 0 {
		return 0
	}
	return float64(l.UsedPct) / (*l.ElapsedPct / 100 * l.WindowHours)
}

// span writes a duration roughly: "2d 3h", "4h 10m" or "25m".
func span(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m >= 24*60:
		return fmt.Sprintf("%dd %dh", m/(24*60), m%(24*60)/60)
	case m >= 60:
		return fmt.Sprintf("%dh %dm", m/60, m%60)
	}
	return fmt.Sprintf("%dm", m)
}

func round(v float64, digits int) *float64 {
	p := math.Pow(10, float64(digits))
	r := math.Round(v*p) / p
	return &r
}

func deref(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func clamp(f float64) float64 { return math.Min(1, math.Max(0, f)) }

// --- reading the records ------------------------------------------------------

// Lookback is how far back the records are read for the recent rates.
const Lookback = 3 * time.Hour

// LoadRecords reads the usage records from dir (the files are split by UTC
// date): those of the last Lookback, and, when none of them succeeded, older
// ones back to the latest that did, up to eight days. They are returned
// oldest first.
func LoadRecords(dir string, now time.Time) ([]usage.Record, error) {
	var out []usage.Record
	since := now.Add(-Lookback)
	for back := 0; back <= 8; back++ {
		day := now.UTC().AddDate(0, 0, -back)
		recs, err := readFile(filepath.Join(dir, "usage-"+day.Format("2006-01-02")+".jsonl"))
		if err != nil {
			return nil, err
		}
		out = append(recs, out...)
		dayStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)
		if dayStart.After(since) {
			continue // the lookback reaches into the day before
		}
		if hasOK(out) {
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	// Keep the lookback, and the latest successful record before it.
	var kept []usage.Record
	lastOKBefore := -1
	for i, r := range out {
		t, err := time.Parse(time.RFC3339, r.At)
		if err != nil {
			continue
		}
		if t.Before(since) {
			if r.Norm != nil {
				lastOKBefore = i
			}
			continue
		}
		kept = append(kept, r)
	}
	if lastOKBefore >= 0 {
		kept = append([]usage.Record{out[lastOKBefore]}, kept...)
	}
	return kept, nil
}

func hasOK(recs []usage.Record) bool {
	for _, r := range recs {
		if r.Norm != nil {
			return true
		}
	}
	return false
}

func readFile(path string) ([]usage.Record, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []usage.Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var r usage.Record
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			out = append(out, r)
		}
	}
	return out, sc.Err()
}
