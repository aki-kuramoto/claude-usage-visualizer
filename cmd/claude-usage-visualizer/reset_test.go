package main

import (
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/app"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/i18n"
)

// What the window says about a reset is in its contents, and so in the text
// copied from it.
func TestResetInView(t *testing.T) {
	st := state(i18n.English)
	st.Status = app.StatusOK
	for _, c := range []struct {
		note, button string
	}{{"", ""}, {"no reset", ""}, {"", "use it"}, {"unsure", "check"}} {
		var note, button string
		for _, it := range buildView(st, viewEnv{Now: time.Now(), ResetNote: c.note, ResetButton: c.button}) {
			if it.Button == actionReset {
				button = it.Text
			} else if c.note != "" && it.Text == c.note {
				note = it.Text
			}
		}
		if note != c.note || button != c.button {
			t.Errorf("%+v: got note %q, button %q", c, note, button)
		}
	}
}

// The window says how a press went with these; the names after "reset_" are
// also what the operation log records.
func TestResetTexts(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.Japanese, i18n.English} {
		for _, key := range []string{
			"button", "busy", "page_note", "looking", "asking", "from_site", "confirming",
			"done", "pressed", "cancelled", "none", "login", "not_shown", "by_hand", "unclear", "load_failed",
			"ready", "checking", "none_at", "unsure", "login_button", "check_button",
		} {
			if i18n.Strings(lang)["reset_"+key] == "" {
				t.Errorf("%s has no reset_%s", lang, key)
			}
		}
	}
}
