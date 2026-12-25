//go:build windows

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fakeUsagePage stands in for claude.ai's usage page, with the attributes
// reset_page.js goes by. MODE says how it behaves. It also spoils what the
// script uses, which must not matter: the script runs apart from the page's
// own.
const fakeUsagePage = `<!doctype html><meta charset="utf-8"><title>fake</title>
<div data-perf-screen="usage"><div role="meter">10%% used</div><div id="reset"></div></div>
<script>
JSON.stringify = () => 'spoiled'; document.querySelectorAll = () => [];
const mode = %q, box = document.getElementById('reset');
const button = '<button data-testid="ce2-use" aria-haspopup="dialog">Use</button>';
const empty = '<p data-testid="ce2-empty">No resets</p>';
const say = (path) => fetch(path, {method: 'POST'});
function open() {
  say('/opened');
  const d = document.createElement('div');
  d.innerHTML = '<div role="alertdialog" data-open><h2>Use your reset?</h2><p data-testid="ce-confirm-text">It is gone then.</p>' +
    '<div data-cds-part="dialog-footer"><button data-cds-variant="secondary">Keep it</button>' +
    '<button data-cds-variant="primary">Use it</button></div></div>';
  document.body.append(d);
  if (mode === 'changing') { let n = 0; setInterval(() => { d.querySelector('h2').innerText = 'Use ' + n++; }, 1); }
  d.querySelector('[data-cds-variant=secondary]').onclick = () => d.remove();
  d.querySelector('[data-cds-variant=primary]').onclick = async () => {
    await say('/used');
    if (mode === 'silent') return;
    d.remove();
    box.innerHTML = empty;
    document.body.insertAdjacentHTML('beforeend', '<div data-cds="Toast"><div role="dialog" data-front><h2>Limits reset.</h2></div></div>');
  };
}
// The site takes a moment to show what there is.
setTimeout(() => {
  if (mode === 'none') return;
  box.innerHTML = mode === 'empty' ? empty : mode === 'two' ? button + button : button;
  for (const b of box.getElementsByTagName('button')) b.onclick = open;
}, 200);
</script>`

// webViewForTest finds the loader where the installer puts it, or in
// CUV_TEST_WEBVIEW2, or skips the test.
func webViewForTest(t *testing.T) {
	dir := os.Getenv("CUV_TEST_WEBVIEW2")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, "programs", appName)
	}
	was := webViewLoaderDir
	webViewLoaderDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { webViewLoaderDir = was })
	if _, err := webViewVersion(); err != nil {
		t.Skip("no web view here: ", err)
	}
}

// TestResetPage goes the whole way with a real web view and a fake page.
func TestResetPage(t *testing.T) {
	webViewForTest(t)
	wasTimes := resetTimes
	defer func() { resetTimes = wasTimes }()
	resetTimes.look = 50 * time.Millisecond
	resetTimes.noneSettle = 600 * time.Millisecond
	resetTimes.loginSettle = 200 * time.Millisecond
	resetTimes.press = 2 * time.Second

	// The engine's processes keep files in it open for a moment after the
	// web view is closed, so t.TempDir could not delete it.
	data, err := os.MkdirTemp("", "claude-usage-visualizer-test-webview2-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for i := 0; i < 50 && os.RemoveAll(data) != nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}()
	fonts := &fonts{}
	fonts.setFace("Segoe UI")

	quiet := (*resetPage).checkIfDue
	start := (*resetPage).start
	check := (*resetPage).check
	for _, c := range []struct {
		name, mode, answer string
		login              bool // the site wants a login first
		act                func(*resetPage)
		notes              []string
		has                resetHas
		opened, used       int32
		fetched            bool
	}{
		{"use it", "ready", "use", false, start, []string{"start", "asking", "confirmed", "done"}, resetNone, 1, 1, true},
		{"keep it", "ready", "cancel", false, start, []string{"start", "asking", "cancelled"}, resetReady, 1, 0, false},
		{"log in, then use it", "ready", "use", true, start, []string{"start", "login", "logged_in", "asking", "confirmed", "done"}, resetNone, 1, 1, true},
		{"log in, then look", "ready", "", true, check, []string{"check_shown", "login", "logged_in", "ready"}, resetReady, 0, 0, false},
		{"look: there is one", "ready", "", false, quiet, []string{"check", "ready"}, resetReady, 0, 0, false},
		{"look: two", "two", "", false, quiet, []string{"check", "ready"}, resetReady, 0, 0, false},
		{"look: the site says none", "empty", "", false, quiet, []string{"check", "none"}, resetNone, 0, 0, false},
		{"look: none shown", "none", "", false, quiet, []string{"check", "none"}, resetNone, 0, 0, false},
		{"look: not logged in", "ready", "", true, quiet, []string{"check", "login"}, resetLoggedOut, 0, 0, false},
		{"which of two?", "two", "use", false, start, []string{"start", "by_hand"}, resetUnsure, 0, 0, false},
		{"not what was read", "changing", "use", false, start, []string{"start", "asking", "by_hand"}, resetUnsure, 1, 0, false},
		{"no answer from the site", "silent", "use", false, start, []string{"start", "asking", "confirmed", "unclear"}, resetUnsure, 1, 1, true},
		{"no site", "down", "", false, quiet, []string{"check", "load_failed"}, resetUnsure, 0, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Here, not outside: t.Run uses a goroutine of its own.
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			var opened, used atomic.Int32
			var in atomic.Bool
			in.Store(!c.login)
			mux := http.NewServeMux()
			mux.HandleFunc("/opened", func(http.ResponseWriter, *http.Request) { opened.Add(1) })
			mux.HandleFunc("/used", func(http.ResponseWriter, *http.Request) { used.Add(1) })
			mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
				// The user takes a moment, and ends up on another page.
				in.Store(true)
				fmt.Fprint(w, `<script>setTimeout(() => { location = '/new' }, 400)</script>`)
			})
			mux.HandleFunc("/new", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "a new chat") })
			mux.HandleFunc("/settings/usage", func(w http.ResponseWriter, r *http.Request) {
				if !in.Load() {
					http.Redirect(w, r, "/login", http.StatusFound)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprintf(w, fakeUsagePage, c.mode)
			})
			site := httptest.NewServer(mux)
			defer site.Close()
			if c.mode == "down" {
				site.Close()
			}
			t.Setenv("CUV_RESET_URL", site.URL+"/settings/usage")
			t.Setenv("CUV_RESET_ANSWER", c.answer)

			var notes []string
			var fetched bool
			r := newResetPage(data)
			r.hidden = true
			r.text = func(key string) string { return key }
			r.onChange = func() {}
			r.sees = func() bool { return true }
			r.note = func(what string, err error) {
				notes = append(notes, what)
				if err != nil {
					t.Log(what, err)
				}
			}
			r.fetch = func() { fetched = true }
			r.font = func(s scale) windows.Handle { return fonts.get(s, 13, true) }
			r.icons = func() (windows.Handle, windows.Handle) { return 0, 0 }
			defer r.destroy()
			os.MkdirAll(r.dataDir, 0o700) // the site has been opened before

			c.act(r)
			if !r.active() {
				t.Fatal("did not begin")
			}
			// Until the run is over and the web view has gone to rest.
			if !pumpUntil(20*time.Second, func() bool { return !r.active() && r.web == nil }) {
				t.Errorf("still in phase %d, web view %v", r.phase, r.web != nil)
			}
			if !slices.Equal(notes, c.notes) || r.has != c.has || fetched != c.fetched {
				t.Errorf("notes %q, has %d, fetched %v; want %q, %d, %v", notes, r.has, fetched, c.notes, c.has, c.fetched)
			}
			if opened.Load() != c.opened || used.Load() != c.used {
				t.Errorf("opened %d, used %d; want %d, %d", opened.Load(), used.Load(), c.opened, c.used)
			}
			if r.never != (c.has == resetLoggedOut) {
				t.Errorf("never look again: %v", r.never)
			}
		})
	}
}

// TestResetNeverOpened: the site is left alone until the user has opened it
// in the app.
func TestResetNeverOpened(t *testing.T) {
	r := newResetPage(t.TempDir())
	var notes []string
	r.note = func(what string, _ error) { notes = append(notes, what) }
	r.onChange = func() {}
	r.text = func(key string) string { return key }
	r.checkIfDue()
	r.checkIfDue()
	if !slices.Equal(notes, []string{"never_opened"}) || r.web != nil || r.hwnd != 0 {
		t.Errorf("notes %q, web view %v, window %v", notes, r.web != nil, r.hwnd != 0)
	}
	if !r.showsButton() || r.button() != "reset_login_button" || r.line("en") != "" {
		t.Errorf("button %v %q, line %q", r.showsButton(), r.button(), r.line("en"))
	}
	r.unavailable = true
	if r.showsButton() || r.line("en") != "" {
		t.Error("something is shown where there can be no web view")
	}
}

// pumpUntil hands out this thread's messages until done or the time is up.
func pumpUntil(limit time.Duration, done func() bool) bool {
	peek := user32.NewProc("PeekMessageW")
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		var msg MSG
		for call(peek, uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) != 0 {
			call(procTranslateMessage, uintptr(unsafe.Pointer(&msg)))
			call(procDispatchMessageW, uintptr(unsafe.Pointer(&msg)))
		}
		if done() {
			return true
		}
	}
	return false
}
