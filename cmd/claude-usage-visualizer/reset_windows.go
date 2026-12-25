//go:build windows

package main

// The window that shows claude.ai's usage page, and the pressing of its
// reset button for the button in the usage window. It follows
// reset_darwin.m, step by step; keep the two alike.
//
// The page is the site itself, in a web view of the app's own: the user logs
// in there once, and the web view keeps the login. The app presses something
// only right after the user pressed its button, and the button that uses the
// reset only after the user has agreed to what the site's own confirmation
// says. Looking whether there is a reset presses nothing. What is pressed is
// decided in reset_page.js. Everything here runs on the window thread.

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// resetPageScript finds and presses the buttons on claude.ai's usage page.
//
//go:embed reset_page.js
var resetPageScript string

const (
	usagePage  = "https://claude.ai/settings/usage"
	resetClass = "ClaudeUsageVisualizerReset"

	resetWidth      = 1000 // points
	resetHeight     = 760
	resetNoteMargin = 12
)

// resetTimes are how long things may take. They are variables for the tests.
var resetTimes = struct {
	look, load, press, noneSettle, loginSettle, answer time.Duration
}{
	look:  500 * time.Millisecond,
	load:  40 * time.Second, // for the page to show its usage
	press: 20 * time.Second, // for the site to react to a press
	// A page that shows no reset may still be loading it, so it has to say
	// so for this long.
	noneSettle: 4 * time.Second,
	// After the login the site may pass through other pages, so it has to be
	// away from the login for this long.
	loginSettle: 2 * time.Second,
	// A page that is stuck does not answer at all.
	answer: 10 * time.Second,
}

// How often to look for a reset, and how soon again when that failed.
const (
	resetCheckInterval = 6 * time.Hour
	resetCheckRetry    = time.Hour
)

// resetHas is what is known about a reset of the limits.
type resetHas int

const (
	resetUnknown   resetHas = iota // not looked yet
	resetLoggedOut                 // only a login can tell
	resetNone
	resetReady
	resetUnsure // looked, but could not tell
)

type resetPhase int

const (
	resetIdle       resetPhase = iota
	resetLoading               // waiting for the page
	resetLogin                 // the user is logging in, however long that takes
	resetOpening               // pressed the reset button; waiting for the confirmation
	resetAsking                // the user is reading the confirmation
	resetConfirming            // pressed the button that uses the reset
)

// resetAnswer is what reset_page.js answers.
type resetAnswer struct {
	State   string `json:"state"`
	Pressed bool   `json:"pressed"`
	Result  string `json:"result"`
	Title   string `json:"title"`
	Message string `json:"message"`
	Use     string `json:"use"`
	Cancel  string `json:"cancel"`
}

type resetPage struct {
	text     func(key string) string      // in the language of the window
	onChange func()                       // what is known or shown may have changed
	sees     func() bool                  // whether the user can see it in the usage window
	note     func(what string, err error) // records a step
	fetch    func()                       // reads the usage again
	hidden   bool                         // CUV_HIDDEN: show no window
	dataDir  string                       // where the web view keeps the login
	page     string                       // the page's address
	font     func(s scale) windows.Handle
	icons    func() (small, big windows.Handle)

	unavailable bool // there can be no web view here

	hwnd   windows.HWND
	dpi    uint32
	label  windows.HWND
	web    *webView
	timers map[uintptr]func()
	timer  uintptr // the last timer's ID

	phase     resetPhase
	has       resetHas
	checkedAt time.Time
	nextCheck time.Time // zero: now
	never     bool      // no next check until the user has been at the page

	use    bool // the run is to use the reset, not only to look
	quiet  bool // the run does not show the window
	closes bool // the window goes away once the run has its answer

	deadline      time.Time
	noneSince     time.Time
	loggedInSince time.Time
	// run counts the presses, so that a late answer from an earlier one is
	// recognized and dropped.
	run int
}

func newResetPage(base string) *resetPage {
	r := &resetPage{page: usagePage, timers: map[uintptr]func(){}}
	dir := "webview2"
	// For development: another page, such as a fake one, with what it keeps
	// apart from the site's.
	if other := os.Getenv("CUV_RESET_URL"); other != "" {
		r.page, dir = other, "webview2-test"
	}
	r.dataDir = filepath.Join(base, dir)
	if abs, err := filepath.Abs(r.dataDir); err == nil {
		r.dataDir = abs
	}
	return r
}

// findOut tells whether there can be a web view at all, and records it when
// not.
func (r *resetPage) findOut() {
	if _, err := webViewVersion(); err != nil {
		r.unavailable = true
		r.note("unavailable", err)
	}
}

func (r *resetPage) active() bool   { return r.phase != resetIdle }
func (r *resetPage) busy() bool     { return r.active() && r.use && r.phase != resetLogin }
func (r *resetPage) checking() bool { return r.active() && !r.use && r.phase != resetLogin }

// --- what the usage window says ---------------------------------------------------

// button is what the button in the usage window says, by what is known about
// a reset.
func (r *resetPage) button() string {
	switch r.has {
	case resetReady:
		if r.busy() {
			return r.text("reset_busy")
		}
		return r.text("reset_button")
	case resetLoggedOut:
		return r.text("reset_login_button")
	}
	return r.text("reset_check_button")
}

// showsButton is whether pressing leads anywhere: not without a reset, and
// not while looking for one. The menu can look again at any time.
func (r *resetPage) showsButton() bool {
	return !r.unavailable && (r.has == resetReady ||
		(!r.checking() && (r.has == resetLoggedOut || r.has == resetUnsure)))
}

// line says what is known about a reset, or is empty when the button says it
// all.
func (r *resetPage) line(locale string) string {
	switch {
	case r.unavailable || r.has == resetReady:
		return ""
	case r.checking() || r.has == resetUnknown:
		return r.text("reset_checking")
	case r.has == resetNone:
		return fill(r.text("reset_none_at"), "time", formatTime(r.checkedAt, locale))
	case r.has == resetUnsure:
		return r.text("reset_unsure")
	}
	return ""
}

// press is the button in the usage window.
func (r *resetPage) press() {
	if r.has == resetReady {
		r.start()
	} else {
		r.check()
	}
}

// --- the window -------------------------------------------------------------------

var (
	resetClassRegistered bool
	resetPages           = map[windows.HWND]*resetPage{}
)

func (r *resetPage) scale() scale { return scale(float64(r.dpi) / 96) }

func (r *resetPage) visible() bool {
	return r.hwnd != 0 && call(procIsWindowVisible, uintptr(r.hwnd)) != 0
}

// build makes the window and the web view, unless they are there. The web
// view goes away whenever nothing needs it (see rest).
func (r *resetPage) build() {
	if r.hwnd == 0 && !r.makeWindow() {
		return
	}
	if r.web != nil {
		return
	}
	// S_FALSE: initialized before, which is fine. It stays so.
	windows.CoInitializeEx(0, coinitApartment)
	w := &webView{hwnd: r.hwnd}
	w.onSource = r.showHost
	w.onLoadFailed = func(status int32) {
		r.loadFailed(fmt.Errorf("WebView2 error %d", status))
	}
	w.onBroken = func(what string, err error) {
		if err == nil {
			err = errors.New("no result")
		}
		// Not right here, inside a call from the web view.
		r.after(0, func() {
			if r.web != w {
				return
			}
			w.close()
			r.web = nil
			r.loadFailed(fmt.Errorf("%s: %w", what, err))
		})
	}
	r.web = w
	r.layOut()
	if err := os.MkdirAll(r.dataDir, 0o700); err != nil {
		w.onBroken("making the web view's directory", err)
		return
	}
	w.start(r.dataDir)
}

func (r *resetPage) makeWindow() bool {
	inst := moduleHandle()
	small, big := r.icons()
	if !resetClassRegistered {
		wc := WNDCLASSEXW{
			WndProc:    newCallback(resetProc),
			Instance:   inst,
			Cursor:     windows.Handle(call(procLoadCursorW, 0, IDC_ARROW)),
			Background: windows.Handle(call(procGetSysColorBrush, COLOR_BTNFACE)),
			ClassName:  utf16Ptr(resetClass),
		}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if call(procRegisterClassExW, uintptr(unsafe.Pointer(&wc))) == 0 {
			return false
		}
		resetClassRegistered = true
	}
	hwnd := call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(utf16Ptr(resetClass))), uintptr(unsafe.Pointer(utf16Ptr(appName))),
		WS_CAPTION|WS_SYSMENU|WS_MINIMIZEBOX|WS_MAXIMIZEBOX|WS_THICKFRAME|WS_CLIPCHILDREN, 0, 0, 800, 600, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		return false
	}
	r.hwnd = windows.HWND(hwnd)
	resetPages[r.hwnd] = r
	r.dpi = uint32(call(procGetDpiForWindow, hwnd))
	if r.dpi == 0 {
		r.dpi = 96
	}
	sendMessage(r.hwnd, WM_SETICON, ICON_SMALL, uintptr(small))
	sendMessage(r.hwnd, WM_SETICON, ICON_BIG, uintptr(big))
	r.label = windows.HWND(call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(utf16Ptr("STATIC"))), 0,
		WS_CHILD|WS_VISIBLE|SS_LEFT|SS_NOPREFIX, 0, 0, 0, 0, hwnd, 0, uintptr(inst), 0))

	// In the middle of the main screen, and no larger than it.
	var mi MONITORINFO
	mi.Size = uint32(unsafe.Sizeof(mi))
	call(procGetMonitorInfoW, call(procMonitorFromWindow, hwnd, MONITOR_DEFAULTTONEAREST), uintptr(unsafe.Pointer(&mi)))
	s := r.scale()
	work := mi.Work
	w := min(s.px(resetWidth), work.Right-work.Left)
	h := min(s.px(resetHeight), work.Bottom-work.Top)
	call(procSetWindowPos, hwnd, 0, uintptr(work.Left+(work.Right-work.Left-w)/2), uintptr(work.Top+(work.Bottom-work.Top-h)/2),
		uintptr(w), uintptr(h), SWP_NOZORDER|SWP_NOACTIVATE)
	return true
}

func resetProc(hwnd windows.HWND, msg uint32, w, l uintptr) uintptr {
	r := resetPages[hwnd]
	if r == nil {
		return call(procDefWindowProcW, uintptr(hwnd), uintptr(msg), w, l)
	}
	switch msg {
	case WM_TIMER:
		call(procKillTimer, uintptr(hwnd), w)
		if f := r.timers[w]; f != nil {
			delete(r.timers, w)
			f()
		}
		return 0
	case WM_SIZE:
		r.layOut()
		return 0
	case WM_MOVE:
		if r.web != nil {
			r.web.moved()
		}
	case WM_SETFOCUS:
		if r.web != nil {
			r.web.focus()
		}
		return 0
	case WM_DPICHANGED:
		r.dpi = uint32(hiword(w))
		to := rectAt(l)
		call(procSetWindowPos, uintptr(hwnd), 0, uintptr(to.Left), uintptr(to.Top),
			uintptr(to.Right-to.Left), uintptr(to.Bottom-to.Top), SWP_NOZORDER|SWP_NOACTIVATE)
		r.layOut()
		return 0
	case WM_CLOSE:
		r.closeWindow()
		return 0
	case WM_NCDESTROY:
		delete(resetPages, hwnd)
	}
	return call(procDefWindowProcW, uintptr(hwnd), uintptr(msg), w, l)
}

// after calls f in a while, on this thread.
func (r *resetPage) after(d time.Duration, f func()) {
	r.timer++
	r.timers[r.timer] = f
	call(procSetTimer, uintptr(r.hwnd), r.timer, uintptr(d.Milliseconds()), 0)
}

// layOut puts the note at the top and the page below it.
func (r *resetPage) layOut() {
	var c RECT
	call(procGetClientRect, uintptr(r.hwnd), uintptr(unsafe.Pointer(&c)))
	s := r.scale()
	margin := s.px(resetNoteMargin)
	font := r.font(s)
	dc := windows.Handle(call(procGetDC, uintptr(r.hwnd)))
	_, h := measure(dc, getWindowText(r.label), font, max(c.Right-2*margin, 1))
	call(procReleaseDC, uintptr(r.hwnd), uintptr(dc))
	sendMessage(r.label, WM_SETFONT, uintptr(font), 1)
	call(procSetWindowPos, uintptr(r.label), 0, uintptr(margin), uintptr(margin), uintptr(max(c.Right-2*margin, 0)), uintptr(h), SWP_NOZORDER|SWP_NOACTIVATE)
	if r.web != nil {
		r.web.setBounds(RECT{0, h + 2*margin, c.Right, max(c.Bottom, h+2*margin)})
	}
}

func (r *resetPage) say(s string) {
	setWindowText(r.label, s)
	r.layOut()
}

// showHost puts the host of the page in the title, so that whoever types a
// password can see where it goes. (A window the page opens, as for signing
// in with another account, is WebView2's own, which shows the address.)
func (r *resetPage) showHost() {
	title := appName
	if r.web != nil {
		if u, err := url.Parse(r.web.source()); err == nil && u.Host != "" {
			title = u.Host
			if u.Scheme != "https" {
				title = u.Scheme + "://" + u.Host
			}
		}
	}
	setWindowText(r.hwnd, title)
}

func (r *resetPage) load() {
	if r.web != nil {
		r.web.navigate(r.page)
	}
}

func (r *resetPage) show() {
	if r.quiet || r.hidden || r.hwnd == 0 {
		return
	}
	if call(procIsIconic, uintptr(r.hwnd)) != 0 {
		call(procShowWindow, uintptr(r.hwnd), SW_RESTORE)
	} else {
		call(procShowWindow, uintptr(r.hwnd), SW_SHOW)
	}
	call(procSetForegroundWindow, uintptr(r.hwnd))
}

func (r *resetPage) hide() {
	call(procShowWindow, uintptr(r.hwnd), SW_HIDE)
	r.rest()
}

// rest ends the web view once nothing needs it: its processes take far more
// memory than the rest of the app, which runs all day.
func (r *resetPage) rest() {
	r.after(0, func() {
		if r.active() || r.visible() || r.web == nil {
			return
		}
		r.web.close()
		r.web = nil
	})
}

// closeWindow is the window's close box.
func (r *resetPage) closeWindow() {
	switch {
	case r.phase == resetLogin:
		// Closing the page instead of logging in gives up.
		r.run++
		r.note("login_closed", nil)
		r.enter(resetIdle, 0, "reset_page_note")
	case r.checking():
		r.quiet = true // goes on out of sight
	case !r.active():
		// The user may have logged in or used a reset on the page.
		r.nextCheck, r.never = time.Time{}, false
		r.after(0, r.checkIfDue)
	}
	r.hide()
}

// destroy ends everything, when the application quits.
func (r *resetPage) destroy() {
	r.run++
	r.phase = resetIdle
	if r.web != nil {
		r.web.close()
		r.web = nil
	}
	if r.hwnd != 0 {
		call(procDestroyWindow, uintptr(r.hwnd))
		r.hwnd = 0
	}
}

// --- what the user and the clock start -----------------------------------------------

// open shows the page, to look at it.
func (r *resetPage) open() {
	if r.unavailable {
		return
	}
	r.build()
	if r.hwnd == 0 {
		return
	}
	if !r.active() {
		r.say(r.text("reset_page_note"))
		r.load()
	}
	r.quiet, r.closes = false, false
	r.show()
}

// start loads the page and presses its reset button, asking the user before
// the reset is used.
func (r *resetPage) start() {
	if r.unavailable {
		return
	}
	if r.active() && !r.quiet {
		r.show()
		return
	}
	r.begin(true, false)
}

// check looks for a reset because the user asked, showing the page when a
// login may be needed.
func (r *resetPage) check() {
	if r.unavailable {
		return
	}
	if r.active() {
		if r.quiet {
			r.quiet, r.closes = false, true
		}
		r.show()
		return
	}
	// Without a reset the login works, so there is nothing to show.
	r.begin(false, r.has == resetNone)
}

// checkIfDue looks for a reset, out of sight, when it is time to.
func (r *resetPage) checkIfDue() {
	// A page the user has open is not loaded again under their hands.
	if r.unavailable || r.active() || r.visible() || r.never || time.Now().Before(r.nextCheck) {
		return
	}
	// Someone who has never opened the site here is not logged in, and may
	// not want the app to go there at all, so then the site is left alone.
	// The web view's directory is made when it is first opened.
	if _, err := os.Stat(r.dataDir); err != nil {
		r.note("never_opened", nil)
		r.found(resetLoggedOut)
		r.onChange()
		return
	}
	r.begin(false, true)
}

func (r *resetPage) begin(use, quiet bool) {
	r.build()
	if r.hwnd == 0 {
		return
	}
	r.run++
	r.use, r.quiet, r.closes = use, quiet, true
	r.noneSince = time.Time{}
	switch {
	case use:
		r.note("start", nil)
	case quiet:
		r.note("check", nil)
	default:
		r.note("check_shown", nil)
	}
	r.enter(resetLoading, resetTimes.load, "reset_looking")
	r.load()
	r.show()
	r.lookLater()
}

// found keeps what a look at the page has told, and sets the next one.
func (r *resetPage) found(has resetHas) {
	r.has, r.checkedAt = has, time.Now()
	r.never = has == resetLoggedOut // until the user has been at the page
	r.nextCheck = r.checkedAt.Add(resetCheckInterval)
	if has == resetUnsure {
		r.nextCheck = r.checkedAt.Add(resetCheckRetry)
	}
}

func (r *resetPage) enter(phase resetPhase, timeout time.Duration, key string) {
	r.phase = phase
	r.deadline = time.Now().Add(timeout)
	r.say(r.text(key))
	r.onChange()
}

// finish ends a run, saying in the page's window how it went. result is what
// the site itself says about it, if anything.
func (r *resetPage) finish(outcome, result string) {
	r.finishWith(outcome, result, nil)
}

func (r *resetPage) finishWith(outcome, result string, err error) {
	r.note(outcome, err)
	has, told := map[string]resetHas{
		"none":      resetNone,
		"done":      resetNone,
		"ready":     resetReady,
		"pressed":   resetReady, // another one is left
		"cancelled": resetReady,
		"login":     resetLoggedOut,
	}[outcome]
	switch {
	case told:
		r.found(has)
	case outcome == "unclear" || r.has == resetUnknown || (!r.use && !r.quiet):
		r.found(resetUnsure)
	default:
		// A look that failed does not take back what an earlier one told.
		r.nextCheck, r.never = time.Now().Add(resetCheckRetry), false
	}
	r.enter(resetIdle, 0, "reset_"+outcome)
	if result != "" {
		r.say(r.text("reset_"+outcome) + " (" + result + ")")
	}
	// Then there is nothing to do on the page, and the usage window tells.
	if (outcome == "none" || outcome == "ready") && r.closes && !r.quiet && r.sees() {
		r.hide()
		return
	}
	r.show()
	r.rest()
}

func (r *resetPage) loadFailed(err error) {
	if r.phase == resetConfirming {
		// The reset may have been used; the end of the wait says so.
		return
	}
	if r.active() && r.phase != resetLoading && r.web != nil {
		return // a page on the way of a login, or one the run is past
	}
	if r.active() {
		r.finishWith("load_failed", err.Error(), err)
		return
	}
	r.say(r.text("reset_load_failed") + " (" + err.Error() + ")")
}

func (r *resetPage) lookLater() {
	run := r.run
	r.after(resetTimes.look, func() {
		if run == r.run && r.active() && r.phase != resetAsking {
			r.look()
		}
	})
}

// pageOrigin is the scheme and host of the address u, in the form the
// script compares.
func pageOrigin(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Scheme + "://" + p.Host
}

// ask runs reset_page.js in the page, and only on the usage page's own site.
// The answer is empty when it could not be run.
func (r *resetPage) ask(action string, then func(resetAnswer)) {
	origin := pageOrigin(r.page)
	if r.web == nil || !r.web.committed || pageOrigin(r.web.source()) != origin {
		then(resetAnswer{})
		return
	}
	run, answered := r.run, false
	answer := func(a resetAnswer) {
		if !answered && run == r.run {
			answered = true
			then(a)
		}
	}
	r.after(resetTimes.answer, func() { answer(resetAnswer{}) })
	// The site is looked at again in the page itself, which may have gone
	// elsewhere in the meantime.
	site, _ := json.Marshal(origin)
	r.web.evaluate(fmt.Sprintf("(location.protocol + '//' + location.host) === %s ? (%s\n)('%s') : ''",
		site, strings.TrimSpace(scriptExpression(resetPageScript)), action), func(value string, err error) {
		var a resetAnswer
		if err != nil || json.Unmarshal([]byte(value), &a) != nil {
			a = resetAnswer{}
		}
		answer(a)
	})
}

// scriptExpression is script without the comment lines at its start.
func scriptExpression(script string) string {
	for strings.HasPrefix(script, "//") {
		_, script, _ = strings.Cut(script, "\n")
	}
	return script
}

func (r *resetPage) look() { r.ask("look", r.take) }

// take decides the next step from what the page shows.
func (r *resetPage) take(a resetAnswer) {
	state := a.State
	if state == "" {
		state = "loading"
	}
	// More than one is a matter for the pressing only.
	if !r.use && state == "several" {
		state = "ready"
	}
	// Once the reset may have been used, only what the page shows can end
	// the wait; the end of the time to wait says that it is unclear.
	if r.phase != resetConfirming && (state == "unknown" || state == "several") {
		r.finish("by_hand", "")
		return
	}
	switch r.phase {
	case resetLoading:
		switch {
		case state == "login" && r.quiet:
			r.finish("login", "")
			return
		case state == "login":
			r.note("login", nil)
			r.found(resetLoggedOut)
			r.loggedInSince = time.Time{}
			r.enter(resetLogin, 0, "reset_login")
			r.show()
			r.lookLater()
			return
		case state == "ready" && !r.use:
			r.finish("ready", "")
			return
		case state == "ready":
			r.enter(resetOpening, resetTimes.press, "reset_looking")
			r.ask("open", func(b resetAnswer) {
				if !b.Pressed {
					r.finish("by_hand", "")
					return
				}
				r.lookLater()
			})
			return
		case state == "empty":
			r.finish("none", "")
			return
		case state == "none":
			if r.noneSince.IsZero() {
				r.noneSince = time.Now()
			}
			if time.Since(r.noneSince) >= resetTimes.noneSettle {
				r.finish("none", "")
				return
			}
		default:
			r.noneSince = time.Time{}
		}
	case resetLogin:
		r.takeLogin(a)
		r.lookLater()
		return
	case resetOpening:
		if state == "confirm" {
			r.askUser(a)
			return
		}
	case resetConfirming:
		// The reset is gone, so it was used. Otherwise the site's notice
		// tells, as when there is another reset left. The button alone says
		// nothing: it may stay until the site has answered.
		if state == "empty" || a.Result != "" {
			outcome := "pressed"
			if state == "empty" {
				outcome = "done"
			}
			r.finish(outcome, a.Result)
			r.fetch()
			return
		}
	default:
		return
	}
	if !time.Now().Before(r.deadline) {
		// After the reset may have been used, never suggest pressing again
		// without looking.
		switch r.phase {
		case resetConfirming:
			r.finish("unclear", "")
			r.fetch()
		case resetLoading:
			r.finish("not_shown", "")
		default:
			r.finish("by_hand", "")
		}
		return
	}
	r.lookLater()
}

// takeLogin goes on with the press once the user has logged in. The answer
// is empty while the login is on another site or between two pages.
func (r *resetPage) takeLogin(a resetAnswer) {
	if a.State == "" || a.State == "login" {
		r.loggedInSince = time.Time{}
		return
	}
	if r.loggedInSince.IsZero() {
		r.loggedInSince = time.Now()
	}
	if time.Since(r.loggedInSince) < resetTimes.loginSettle {
		return
	}
	r.note("logged_in", nil)
	r.enter(resetLoading, resetTimes.load, "reset_looking")
	r.noneSince = time.Time{}
	// The site may lead to another page than the usage after the login.
	if a.State == "loading" {
		r.load()
	}
}

// askUser shows what the site's confirmation says, and presses the button
// the user chooses. The reset cannot be taken back, so Enter is on Cancel.
func (r *resetPage) askUser(site resetAnswer) {
	r.enter(resetAsking, 0, "reset_asking")
	r.note("asking", nil)
	r.show()
	// For development, with another page only: answer without a window.
	if test := os.Getenv("CUV_RESET_ANSWER"); test != "" && os.Getenv("CUV_RESET_URL") != "" {
		r.answer(test == "use", site)
		return
	}
	run := r.run
	use := r.askWindow(site)
	if run != r.run || r.phase != resetAsking {
		return // the application is quitting
	}
	r.answer(use, site)
}

func (r *resetPage) askWindow(site resetAnswer) bool {
	const idUse = 1001
	message := site.Message + "\n\n" + r.text("reset_from_site")
	if !hasTaskDialog() {
		const flags = 0x1 | 0x30 | 0x100 // MB_OKCANCEL | MB_ICONWARNING | MB_DEFBUTTON2
		return call(procMessageBoxW, uintptr(r.hwnd),
			uintptr(unsafe.Pointer(utf16Ptr(site.Title+"\n\n"+message+"\n\nOK: "+site.Use))),
			uintptr(unsafe.Pointer(utf16Ptr(r.text("window_title")))), flags) == IDOK
	}
	// In a button, & would mark the letter to press.
	label := func(s string) string { return strings.ReplaceAll(s, "&", "&&") }
	return taskDialog(r.hwnd, r.text("window_title"), site.Title, message, "", []dialogButton{
		{idUse, label(site.Use)}, {IDCANCEL, label(site.Cancel)},
	}, IDCANCEL) == idUse
}

func (r *resetPage) answer(use bool, site resetAnswer) {
	if !use {
		r.ask("cancel", func(resetAnswer) { r.finish("cancelled", "") })
		return
	}
	// What is pressed has to be what the user read.
	r.ask("look", func(a resetAnswer) {
		if a.State != "confirm" || a.Title != site.Title || a.Message != site.Message || a.Use != site.Use {
			r.finish("by_hand", "")
			return
		}
		r.enter(resetConfirming, resetTimes.press, "reset_confirming")
		r.ask("confirm", func(b resetAnswer) {
			if b.State != "" && !b.Pressed {
				r.finish("by_hand", "")
				return
			}
			r.note("confirmed", nil)
			r.lookLater()
		})
	})
}
