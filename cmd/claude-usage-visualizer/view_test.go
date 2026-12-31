package main

import (
	"strings"
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/app"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/claude"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/expiry"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/i18n"
)

func state(lang i18n.Lang) app.State {
	return app.State{Lang: lang, Strings: i18n.Strings(lang), DateLocale: i18n.DateLocale(lang)}
}

func TestFormatTime(t *testing.T) {
	saved := time.Local
	time.Local = time.FixedZone("JST", 9*3600)
	defer func() { time.Local = saved }()
	at := time.Date(2026, 10, 16, 16, 30, 0, 0, time.UTC) // Sat 17 Oct 1:30 JST
	if got := formatTime(at, "ja_JP"); got != "10/17(土) 1:30" {
		t.Errorf("ja: %q", got)
	}
	if got := formatTime(at, "en_US"); got != "Sat, 10/17, 1:30 AM" {
		t.Errorf("en: %q", got)
	}
	noon := time.Date(2026, 10, 17, 3, 5, 0, 0, time.UTC)
	if got := formatTime(noon, "en_US"); got != "Sat, 10/17, 12:05 PM" {
		t.Errorf("en noon: %q", got)
	}
	if got := formatTime(time.Time{}, "en_US"); got != "-" {
		t.Errorf("zero: %q", got)
	}
}

func TestBuildViewOK(t *testing.T) {
	now := time.Date(2026, 10, 17, 0, 0, 0, 0, time.UTC)
	st := state(i18n.English)
	st.Status = app.StatusOK
	st.LastSuccessAt = now.Format(time.RFC3339)
	st.Limits = []app.Limit{
		{Label: "Current session", UsedPct: 75, ResetsAt: now.Add(time.Hour).Format(time.RFC3339), WindowSeconds: 5 * 3600},
		{Label: "Current week (all models)", UsedPct: 10},
	}
	items := buildView(st, viewEnv{Now: now})
	if len(items) != 3 || items[0].Tone != toneSecondary || items[0].After != 14 {
		t.Fatalf("%+v", items)
	}
	l := items[1].Limit
	if l == nil || l.FillKey != "bar_warn" || l.Percent != "75%" || l.Marker != 0.8 || l.DaysMarker != -1 {
		t.Errorf("%+v", l)
	}
	if !strings.Contains(l.Info, remaining(st, time.Hour)) || !strings.Contains(l.Info, "80") {
		t.Errorf("info %q", l.Info)
	}
	if items[2].Limit.Marker != -1 || !strings.Contains(items[2].Limit.Info, text(st, "no_reset")) {
		t.Errorf("%+v", items[2].Limit)
	}

	// A period that has not begun has its marker at the left edge.
	st.Limits = []app.Limit{{Label: "Current session", WindowSeconds: 5 * 3600, NotStarted: true}}
	items = buildView(st, viewEnv{Now: now})
	if l := items[1].Limit; l.Marker != 0 || !strings.Contains(l.Info, text(st, "no_reset")) {
		t.Errorf("not started: %+v", l)
	}
}

func TestBuildViewLoggedOut(t *testing.T) {
	st := state(i18n.Japanese)
	st.Status = app.StatusFailed
	st.ErrorKind = "not_logged_in"
	st.Error = "spawn / not_logged_in: x"
	items := buildView(st, viewEnv{Now: time.Now()})
	var button action
	for _, it := range items {
		if it.Button != "" {
			button = it.Button
		}
	}
	if items[0].Tone != toneRed || button != actionLogin || items[len(items)-1].Tone != toneTertiary {
		t.Errorf("%+v", items)
	}
}

func TestCompactTitle(t *testing.T) {
	st := state(i18n.English)
	if compactTitle(st) != text(st, "compact_pending") {
		t.Error(compactTitle(st))
	}
	st.Status = app.StatusOK
	st.Limits = []app.Limit{{Short: "5h", UsedPct: 23, Primary: true}, {Short: "Opus", UsedPct: 5}, {Short: "week", UsedPct: 42, Primary: true}}
	if got := compactTitle(st); got != "5h 23%  ·  week 42%" {
		t.Errorf("%q", got)
	}
}

func TestCopyText(t *testing.T) {
	items := []viewItem{
		{Text: "Not logged in", Bold: true},
		{Text: "Log in again."},
		{Text: "Log in", Button: actionLogin},
		{Limit: &limitView{Label: "Current session", Percent: "0%", Info: "No reset time · 0% of the time elapsed"}},
	}
	want := "---------------------------\r\n" +
		"Claude Code usage\r\n" +
		"---------------------------\r\n" +
		"Not logged in\r\n" +
		"Log in again.\r\n" +
		"\r\n" +
		"Current session\t0%\r\n" +
		"No reset time · 0% of the time elapsed\r\n" +
		"\r\n" +
		"---------------------------\r\n" +
		"Log in   \r\n" +
		"---------------------------\r\n"
	if got := copyText("Claude Code usage", items); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if got := copyText("T", []viewItem{{Text: "a"}}); got != "---------------------------\r\nT\r\n---------------------------\r\na\r\n\r\n---------------------------\r\n" {
		t.Errorf("no buttons: %q", got)
	}
}

// The warning that the login expires soon comes with a button for logging
// in and one for looking again, which says so while a look is going on.
func TestBuildViewExpiryButtons(t *testing.T) {
	st := state(i18n.English)
	st.Status = app.StatusOK
	st.LoginExpiry = &app.LoginExpiry{Status: "days", DaysLeft: 3}
	buttons := func() map[action]string {
		got := map[action]string{}
		for _, it := range buildView(st, viewEnv{Now: time.Now()}) {
			if it.Button != "" {
				got[it.Button] = it.Text
			}
		}
		return got
	}
	if b := buttons(); b[actionLogin] != "Log In…" || b[actionRecheck] != "Check Again" {
		t.Errorf("buttons: %v", b)
	}
	st.ExpiryChecking = true
	if b := buttons(); b[actionRecheck] != "Checking…" {
		t.Errorf("while checking: %v", b)
	}
}

// A reading understood in part shows its values as current, with the reset
// time that could not be read as it was printed.
func TestBuildViewPartial(t *testing.T) {
	now := time.Date(2026, 12, 28, 8, 3, 0, 0, time.UTC)
	st := state(i18n.Japanese)
	st.Status = app.StatusPartial
	st.LastSuccessAt = now.Format(time.RFC3339)
	st.Error = "normalize / unexpected_format: x"
	st.Limits = []app.Limit{{Label: "Current week (all models)", UsedPct: 1, WindowSeconds: 7 * 24 * 3600, ResetText: "Jan 4, 2027, 5pm", Primary: true, Short: "週"}}
	items := buildView(st, viewEnv{Now: now})
	var texts []string
	var l *limitView
	for _, it := range items {
		texts = append(texts, it.Text)
		if it.Limit != nil {
			l = it.Limit
		}
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, text(st, "partial_title")) || !strings.Contains(all, st.Error) {
		t.Errorf("texts:\n%s", all)
	}
	if l == nil || l.Dim || l.FillKey != "bar_fill" || l.Marker != -1 || l.Info != "リセット Jan 4, 2027, 5pm (読み取れない形式)" {
		t.Errorf("%+v", l)
	}
	if got := compactTitle(st); got != "週 1%" {
		t.Errorf("compact: %q", got)
	}
}

func TestOutdatedNote(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.English, i18n.Japanese} {
		st := state(lang)
		for _, v := range []string{"", claude.NeededVersion} {
			st.ClaudeVersion = v
			if title, body := outdatedNote(st); title != "" || body != "" {
				t.Errorf("%q: %q, %q", v, title, body)
			}
		}
		st.ClaudeVersion = "2.1.300"
		title, body := outdatedNote(st)
		if !strings.Contains(title, "2.1.300") || !strings.Contains(body, claude.NeededVersion) || !strings.Contains(body, "claude update") {
			t.Errorf("%q, %q", title, body)
		}
		// It is in the contents, also while a reading fails.
		for _, status := range []app.Status{app.StatusOK, app.StatusFailed} {
			st.Status = status
			found := false
			for _, it := range buildView(st, viewEnv{Now: time.Now()}) {
				found = found || it.Text == title
			}
			if !found {
				t.Errorf("%s: not in the window", status)
			}
		}
	}
}

// A warning of the reading is in the window while the limits were read, with
// what it is about; a partial or failed reading says its own.
func TestReadingWarning(t *testing.T) {
	const detail = "parse / unexpected_format: the values are from the usage report; in the text: ..."
	for _, lang := range []i18n.Lang{i18n.English, i18n.Japanese} {
		st := state(lang)
		st.Warning = detail
		title := i18n.Strings(lang)["warning_title"]
		for status, want := range map[app.Status]bool{app.StatusOK: true, app.StatusPartial: false, app.StatusFailed: false} {
			st.Status = status
			var gotTitle, gotDetail bool
			for _, it := range buildView(st, viewEnv{Now: time.Now()}) {
				gotTitle = gotTitle || it.Text == title
				gotDetail = gotDetail || it.Text == detail
			}
			if gotTitle != want || gotDetail != want {
				t.Errorf("%s, %s: title %v, detail %v", lang, status, gotTitle, gotDetail)
			}
		}
		st.Status, st.Warning = app.StatusOK, ""
		for _, it := range buildView(st, viewEnv{Now: time.Now()}) {
			if it.Text == title {
				t.Errorf("%s: shown without a warning", lang)
			}
		}
	}
}

func TestCheckNotes(t *testing.T) {
	st := state(i18n.English)
	at := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	when := formatTime(at, st.DateLocale)
	if got := expiryNote(st); got != "" {
		t.Errorf("before a look: %q", got)
	}
	st.LoginExpiry = &app.LoginExpiry{Status: "none"}
	if got := expiryNote(st); got != "" {
		t.Errorf("known: %q", got)
	}
	for _, status := range []string{"unknown", "no_date"} {
		st.LoginExpiry = &app.LoginExpiry{}
		st.LoginExpiry.Status = expiry.Status(status)
		st.Checks = nil
		if got := expiryNote(st); got != text(st, "expiry_unknown") {
			t.Errorf("%s, never known: %q", status, got)
		}
		st.Checks = map[string]app.Check{app.AboutExpiry: {OKAt: at.Format(time.RFC3339)}}
		if got := expiryNote(st); !strings.Contains(got, when) {
			t.Errorf("%s, known before: %q", status, got)
		}
	}

	none := "No reset to use"
	if got := resetNote(st, none); got != none {
		t.Errorf("no failure: %q", got)
	}
	st.Checks = map[string]app.Check{app.AboutResetCheck: {OKAt: at.Format(time.RFC3339), FailingSince: at.Format(time.RFC3339)}}
	if got := resetNote(st, none); got != none+" "+text(st, "reset_since_failing") {
		t.Errorf("failing since: %q", got)
	}
	if got := resetNote(st, text(st, "reset_unsure")); !strings.Contains(got, when) {
		t.Errorf("unsure: %q", got)
	}
	if got := resetNote(st, text(st, "reset_checking")); got != text(st, "reset_checking") {
		t.Errorf("looking: %q", got)
	}
	st.Checks[app.AboutResetCheck] = app.Check{FailingSince: at.Format(time.RFC3339)}
	if got := resetNote(st, text(st, "reset_unsure")); got != text(st, "reset_unsure") {
		t.Errorf("never known: %q", got)
	}
}
