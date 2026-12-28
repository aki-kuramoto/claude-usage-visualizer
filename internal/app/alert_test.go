package app

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/expiry"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/i18n"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/oplog"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/settings"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
)

func TestReadingWatch(t *testing.T) {
	type failure struct {
		minute int
		kind   string
		woke   bool
	}
	tests := []struct {
		name     string
		failures []failure
		alertAt  int // the index of the failure that alerts, or -1
	}{
		{"an unreadable form, after the retry", []failure{{0, "format", false}, {1, "format", false}}, 1},
		{"a part unreadable, after the retry", []failure{{0, "partial", false}, {1, "partial", false}}, 1},
		{"claude gone, after the retry", []failure{{0, "not_found", false}, {1, "not_found", false}}, 1},
		{"not logged in, at once", []failure{{0, "not_logged_in", false}}, 0},
		{"two timeouts", []failure{{0, "timeout", false}, {1, "timeout", false}}, -1},
		{"timeouts for less than ten minutes", []failure{{0, "timeout", false}, {1, "timeout", false}, {6, "timeout", false}, {9, "exited", false}}, -1},
		{"timeouts for ten minutes", []failure{{0, "timeout", false}, {1, "timeout", false}, {6, "timeout", false}, {11, "timeout", false}}, 3},
		{"a long interval", []failure{{0, "timeout", false}, {1, "timeout", false}, {61, "timeout", false}}, 2},
		{"a timeout, then one unreadable form", []failure{{0, "timeout", false}, {1, "format", false}, {6, "format", false}}, 2},
		{"asleep in between", []failure{{0, "timeout", false}, {1, "timeout", false}, {500, "timeout", true}, {501, "timeout", false}, {506, "timeout", false}}, -1},
	}
	start := time.Date(2026, 12, 28, 17, 3, 0, 0, time.UTC)
	for _, tt := range tests {
		var w readingWatch
		got := -1
		for i, f := range tt.failures {
			w.failed(f.kind, start.Add(time.Duration(f.minute)*time.Minute), f.woke)
			if w.alert && got < 0 {
				got = i
			}
		}
		if got != tt.alertAt {
			t.Errorf("%s: alert at failure %d, want %d", tt.name, got, tt.alertAt)
		}
	}

	// Once logged in again, a new failure starts counting afresh.
	var w readingWatch
	w.failed("not_logged_in", start, false)
	w.failed("timeout", start.Add(time.Hour), false)
	if w.alert || w.count != 1 {
		t.Errorf("after the login: %+v", w)
	}
	// Waking does not take an alert back.
	w = readingWatch{}
	w.failed("format", start, false)
	w.failed("format", start.Add(time.Minute), false)
	w.failed("timeout", start.Add(time.Hour), true)
	if !w.alert {
		t.Error("waking ended the alert")
	}
}

func testController(t *testing.T, base string) *Controller {
	t.Helper()
	p := paths.Paths{Base: base}
	s := settings.Default()
	s.Language = settings.LanguageEnglish
	return New(p, oplog.New(p.Logs(), nil, nil), s, nil)
}

func TestSetAlert(t *testing.T) {
	c := testController(t, t.TempDir())
	if a := c.State().Alerts; a == nil || len(a) != 0 {
		t.Fatalf("at the start: %#v", a)
	}
	c.setAlert(AboutReading, true, "format")
	first := c.State().Alerts
	c.setAlert(AboutReading, true, "timeout")
	same := c.State().Alerts
	if len(first) != 1 || len(same) != 1 || first[0].ID != same[0].ID || first[0].Title == same[0].Title {
		t.Errorf("another kind: %+v, then %+v", first, same)
	}
	// Having to log in is something else.
	c.setAlert(AboutReading, true, kindNotLoggedIn)
	out := c.State().Alerts
	if len(out) != 1 || out[0].ID <= first[0].ID || out[0].Title != i18n.Strings(i18n.English)["notify_logged_out_title"] {
		t.Errorf("not logged in: %+v", out)
	}
	c.setAlert(AboutReading, false, "")
	if a := c.State().Alerts; len(a) != 0 {
		t.Errorf("over: %+v", a)
	}
	c.setAlert(AboutReading, true, "format")
	if a := c.State().Alerts; len(a) != 1 || a[0].ID <= out[0].ID {
		t.Errorf("again: %+v", a)
	}
}

// Every alert there can be has a title and a body in every language.
func TestAlertsHaveText(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.English, i18n.Japanese} {
		text := i18n.Strings(lang)
		for _, kind := range append([]string{kindPartial}, ErrorKinds...) {
			a := alertList(map[string]activeAlert{AboutReading: {id: 1, kind: kind}}, text)
			if len(a) != 1 || a[0].Title == "" || a[0].Body == "" {
				t.Errorf("%s %s: %+v", lang, kind, a)
			}
		}
		for _, what := range []string{AboutExpiry, AboutResetCheck} {
			a := alertList(map[string]activeAlert{what: {id: 1}}, text)
			if len(a) != 1 || a[0].Title == "" || a[0].Body == "" {
				t.Errorf("%s %s: %+v", lang, what, a)
			}
		}
	}
}

func TestNoteCheck(t *testing.T) {
	base := t.TempDir()
	c := testController(t, base)
	now := time.Now().Truncate(time.Second)
	c.noteCheck(AboutExpiry, checkOK, now)
	c.noteCheck(AboutExpiry, checkFailed, now.Add(time.Hour))
	c.noteCheck(AboutExpiry, checkFailed, now.Add(24*time.Hour))
	st := c.State()
	if v := st.Checks[AboutExpiry]; v.OKAt != FormatTime(now) || v.FailingSince != FormatTime(now.Add(time.Hour)) || len(st.Alerts) != 0 {
		t.Fatalf("failing for 23 hours: %+v, %+v", v, st.Alerts)
	}

	// The day counts across a restart.
	c = testController(t, base)
	if a := c.State().Alerts; len(a) != 0 {
		t.Errorf("before a look: %+v", a)
	}
	c.noteCheck(AboutExpiry, checkFailed, now.Add(25*time.Hour))
	if a := c.State().Alerts; len(a) != 1 || a[0].What != AboutExpiry {
		t.Errorf("failing for a day: %+v", a)
	}
	c.noteCheck(AboutExpiry, checkOK, now.Add(26*time.Hour))
	if st := c.State(); len(st.Alerts) != 0 || st.Checks[AboutExpiry].FailingSince != "" {
		t.Errorf("works again: %+v", st.Checks)
	}
	if !strings.Contains(string(mustRead(t, c.paths.Checks())), `"login_expiry"`) {
		t.Error("not saved")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLoadChecksBroken(t *testing.T) {
	c := testController(t, t.TempDir())
	for _, s := range []string{"", "null", "{", "[]", `{"login_expiry":3}`} {
		if err := os.WriteFile(c.paths.Checks(), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := loadChecks(c.paths.Checks()); got == nil || len(got) != 0 {
			t.Errorf("%q: %#v", s, got)
		}
	}
}

func TestCheckOutcomes(t *testing.T) {
	for _, tt := range []struct {
		status expiry.Status
		known  bool
		want   checkOutcome
	}{
		{expiry.StatusDays, false, checkOK},
		{expiry.StatusNone, true, checkOK},
		{expiry.StatusUnknown, false, checkFailed},
		{expiry.StatusNoDate, true, checkFailed},
		{expiry.StatusNoDate, false, checkNone},
		{expiry.StatusLoggedOut, true, checkNone},
		{expiry.StatusTrustNeeded, true, checkNone},
		{expiry.StatusUnsupported, true, checkNone},
	} {
		if got := expiryOutcome(tt.status, tt.known); got != tt.want {
			t.Errorf("%s, known %v: %v, want %v", tt.status, tt.known, got, tt.want)
		}
	}

	c := testController(t, t.TempDir())
	c.NoteReset("load_failed", nil)
	if c.State().Checks[AboutResetCheck].FailingSince == "" {
		t.Error("a page that did not load is no failure")
	}
	c.NoteReset("check", nil) // the next look begins, which settles nothing
	if c.State().Checks[AboutResetCheck].FailingSince == "" {
		t.Error("beginning to look ended the failure")
	}
	c.NoteReset("none", nil)
	if v := c.State().Checks[AboutResetCheck]; v.FailingSince != "" || v.OKAt == "" {
		t.Errorf("after an answer: %+v", v)
	}
}

// While a reset time cannot be read, the last one that could still tells
// that the five-hour period is running, and the bar is not drawn as if the
// period had not begun.
func TestUnreadableReset(t *testing.T) {
	c := testController(t, t.TempDir())
	now := time.Now()
	ends := now.Add(2 * time.Hour).UTC().Format(time.RFC3339)
	read := func(l usage.NormLimit) {
		l.Label = "Current session"
		n := &usage.Norm{Limits: []usage.NormLimit{l}}
		c.mu.Lock()
		c.state.Limits = limitsOf(n)
		c.notePeriod(n)
		c.mu.Unlock()
	}
	read(usage.NormLimit{ResetsAt: &ends})
	read(usage.NormLimit{ResetText: "in a while"})
	if _, ok := c.periodRunning(now); !ok {
		t.Error("the period is taken as over")
	}
	if l := c.State().Limits[0]; l.NotStarted || l.ResetText != "in a while" {
		t.Errorf("%+v", l)
	}
	read(usage.NormLimit{})
	if _, ok := c.periodRunning(now); ok || !c.State().Limits[0].NotStarted {
		t.Error("no reset time, yet a period is running")
	}
}
