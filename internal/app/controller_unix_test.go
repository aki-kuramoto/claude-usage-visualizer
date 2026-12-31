//go:build !windows

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/days"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/expiry"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/oplog"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/settings"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/warmup"
)

// fakeClaude answers /usage with fixed text, or with the lines of the file
// "answer" in its working directory when there is one, or exits when the file
// "fail" exists there. Given --debug-file, it says in that log
// that it read the usage from the endpoint, or, while the file "stale"
// exists, that it replayed an earlier answer.
const fakeClaude = `#!/bin/sh
case "$*" in
  *"Reply with 'hi' only."*)
    echo sent >> warmed
    if [ -e refuse ]; then
      echo '{"type":"result","subtype":"success","is_error":false,"result":"Usage limit reached","total_cost_usd":0,"usage":{"input_tokens":0,"output_tokens":0}}'
    else
      echo '{"type":"result","subtype":"success","is_error":false,"result":"hi","total_cost_usd":0.0001,"usage":{"input_tokens":20,"output_tokens":2}}'
    fi
    exit 0;;
esac
debug=
while [ $# -gt 0 ]; do
  if [ "$1" = --debug-file ]; then debug=$2; fi
  shift
done
echo '{"type":"system","subtype":"init","claude_code_version":"9.9.9"}'
while IFS= read -r line; do
  if [ -e fail ]; then echo "broken on purpose" >&2; exit 3; fi
  if [ -n "$debug" ]; then
    if [ -e snapshot ]; then
      echo 'x [DEBUG] Usage read answered from a snapshot 59s old; endpoint not asked' >> "$debug"
    elif [ -e stale ]; then
      echo 'x [DEBUG] fetchUtilization: <endpoint> replayed - rate limited' >> "$debug"
    else
      echo 'x [DEBUG] fetchUtilization: 200 after 1 attempt(s)' >> "$debug"
    fi
  fi
  if [ -e answer ]; then cat answer; continue; fi
  echo '{"type":"assistant","usage_report":{"rate_limits":{}}}'
  printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"local_command":"usage","result":"You are currently using your subscription to power your Claude Code usage\n\nCurrent session: 35% used · resets Oct 15 at 2:20pm (Asia/Tokyo)\n"}'
done
`

type recorder struct {
	mu     sync.Mutex
	states []State
}

func (r *recorder) publish(s State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, s)
}

func (r *recorder) waitFor(t *testing.T, cond func(State) bool) State {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for _, s := range r.states {
			if cond(s) {
				r.mu.Unlock()
				return s
			}
		}
		r.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("state never reached")
	return State{}
}

func start(t *testing.T) (*Controller, *recorder, paths.Paths, context.CancelFunc) {
	t.Helper()
	// Generous: macOS checks a newly written executable the first time it
	// runs, which can take seconds on a busy machine.
	claudeTimeout = 15 * time.Second
	p := paths.Paths{Base: t.TempDir()}
	fake := filepath.Join(p.Base, "claude")
	if err := os.WriteFile(fake, []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	s := settings.Default()
	s.ClaudePath = fake
	c := New(p, oplog.New(p.Logs(), nil, nil), s, rec.publish)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return c, rec, p, cancel
}

func readLogs(t *testing.T, dir, prefix string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, prefix+"-*.jsonl"))
	var b strings.Builder
	for _, f := range files {
		data, _ := os.ReadFile(f)
		b.Write(data)
	}
	return b.String()
}

func TestStartsPendingThenReads(t *testing.T) {
	_, rec, p, _ := start(t)
	defer func() {
		if t.Failed() {
			t.Logf("ops:\n%s", readLogs(t, p.Logs(), "ops"))
		}
	}()
	first := rec.waitFor(t, func(State) bool { return true })
	if first.Status != StatusPending || len(first.Limits) != 0 {
		t.Errorf("first state = %+v", first)
	}
	ok := rec.waitFor(t, func(s State) bool { return s.Status == StatusOK })
	if len(ok.Limits) != 1 || ok.Limits[0].UsedPct != 35 || ok.Limits[0].ResetsAt == "" || ok.LastSuccessAt == "" {
		t.Errorf("ok state = %+v", ok)
	}
	usageLines := readLogs(t, p.Logs(), "usage")
	if strings.Count(usageLines, "\n") != 1 || !strings.Contains(usageLines, `"ok":true`) {
		t.Errorf("usage record:\n%s", usageLines)
	}
	ops := readLogs(t, p.Logs(), "ops")
	for _, kind := range []string{"app_start", "claude_found", "claude_start", "fetch_start", "fetch_end", "claude_init"} {
		if !strings.Contains(ops, `"kind":"`+kind+`"`) {
			t.Errorf("no %s in ops:\n%s", kind, ops)
		}
	}
	if !strings.Contains(ops, `"usage_report":{"rate_limits":{}}`) || !strings.Contains(ops, `"reason":"start"`) {
		t.Errorf("fetch details missing:\n%s", ops)
	}
}

func TestFailureKeepsLastValues(t *testing.T) {
	c, rec, p, _ := start(t)
	ok := rec.waitFor(t, func(s State) bool { return s.Status == StatusOK })
	os.MkdirAll(p.Work(), 0o755)
	os.WriteFile(filepath.Join(p.Work(), "fail"), nil, 0o644)
	c.FetchNow("manual")
	failed := rec.waitFor(t, func(s State) bool { return s.Status == StatusFailed && !s.Fetching })
	if len(failed.Limits) != 1 || failed.Limits[0].UsedPct != 35 || !strings.Contains(failed.Error, "exited") {
		t.Errorf("failed state = %+v", failed)
	}
	// Times have one-second resolution, so compare with the successful
	// reading rather than expecting the two times to differ.
	if failed.LastSuccessAt != ok.LastSuccessAt || failed.LastAttemptAt == "" {
		t.Errorf("last success should stay at the earlier reading %s: %+v", ok.LastSuccessAt, failed)
	}
	usageLines := readLogs(t, p.Logs(), "usage")
	if !strings.Contains(usageLines, `"stage":"wait","reason":"exited"`) {
		t.Errorf("usage record:\n%s", usageLines)
	}
}

// answer makes the fake claude answer /usage with this text and these limits
// attached as data ("null" for none).
func answer(t *testing.T, p paths.Paths, text, limits string) {
	t.Helper()
	result, err := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "local_command": "usage", "result": text})
	if err != nil {
		t.Fatal(err)
	}
	lines := `{"type":"assistant","usage_report":{"rate_limits":{"limits":` + limits + `}}}` + "\n" + string(result) + "\n"
	os.MkdirAll(p.Work(), 0o755)
	tmp := filepath.Join(p.Work(), "answer.new")
	if err := os.WriteFile(tmp, []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(p.Work(), "answer")); err != nil {
		t.Fatal(err)
	}
}

// The answer of Claude Code 2.1.358, which the reader of the time took for
// one limit: read from the limits attached as data, from the text alone, and
// with the text in a form the reader cannot read.
func TestReadsBothWays(t *testing.T) {
	const text = "You are currently using your subscription to power your Claude Code usage\n\n" +
		"Current session: 2% used · 51m of 5h · resets Dec 31 at 1pm (Asia/Tokyo)\n" +
		"Current week (all models): 0% used · day 1 of 7 · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n" +
		"Current week (Fable): 0% used · resets Jan 7, 2027 at 7am (Asia/Tokyo)\n\n" +
		"What's contributing to your usage?\nLast 24h · 2395 requests · 11 sessions\n  91%  Start fresh when you switch tasks\n"
	const limits = `[{"kind":"session","group":"session","percent":2,"resets_at":"2026-12-31T04:00:00+00:00","scope":null},` +
		`{"kind":"weekly_all","group":"weekly","percent":0,"resets_at":"2027-01-06T22:00:00+00:00","scope":null},` +
		`{"kind":"weekly_scoped","group":"weekly","percent":0,"resets_at":"2027-01-06T22:00:00+00:00","scope":{"model":{"display_name":"Fable"}}}]`
	c, rec, p, _ := start(t)
	rec.waitFor(t, func(s State) bool { return s.Status == StatusOK })
	whole := func(s State) bool {
		l := s.Limits
		return len(l) == 3 && l[0].Kind == usage.KindSession && l[0].Primary && l[0].Short == "5h" && l[0].WindowSeconds == 5*3600 &&
			l[0].UsedPct == 2 && l[0].ResetsAt == "2026-12-31T04:00:00Z" &&
			l[1].Kind == usage.KindWeeklyAll && l[1].Primary && l[1].WindowSeconds == 7*24*3600 && l[1].ResetsAt == "2027-01-06T22:00:00Z" &&
			l[2].Label == "Current week (Fable)" && l[2].Short == "Fable" && !l[2].Primary
	}
	read := func(what, text, limits string, cond func(State) bool) State {
		t.Helper()
		answer(t, p, text, limits)
		c.FetchNow("manual")
		return rec.waitFor(t, func(s State) bool { return !s.Fetching && cond(s) })
	}

	// Both there, and they agree.
	st := read("both", text, limits, func(s State) bool { return len(s.Limits) == 3 })
	if st.Status != StatusOK || !whole(st) || st.Warning != "" || st.Error != "" {
		t.Errorf("both: %+v, warning %q, error %q", st.Limits, st.Warning, st.Error)
	}
	// The text alone, as when claude answers with what it remembers.
	st = read("text", strings.Replace(text, "2% used", "3% used", 1), "null", func(s State) bool { return len(s.Limits) == 3 && s.Limits[0].UsedPct == 3 })
	st.Limits[0].UsedPct = 2
	if st.Status != StatusOK || !whole(st) || st.Warning != "" {
		t.Errorf("text alone: %+v, warning %q", st.Limits, st.Warning)
	}
	// A text the reader cannot read: the limits attached as data have it
	// all, and a warning says so.
	other := "Usage\n  session  2 percent\n  week  0 percent\n"
	st = read("report", other, limits, func(s State) bool { return s.Warning != "" })
	if st.Status != StatusOK || !whole(st) || !strings.Contains(st.Warning, "the values are from the usage report") {
		t.Errorf("limits as data alone: %+v, warning %q", st.Limits, st.Warning)
	}
	// That text alone gives nothing: the reading fails, and the bars keep
	// the last values.
	st = read("neither", other, "null", func(s State) bool { return s.Status == StatusFailed })
	if !whole(st) {
		t.Errorf("neither: %+v", st.Limits)
	}
	// A text of which only one limit is read, the others in a form that does
	// not even look like a limit: they were read before, so they are missed.
	st = read("one", "Current session — 2 percent\nCurrent week (Fable): 0% used\n", "null", func(s State) bool { return s.Status == StatusPartial })
	if len(st.Limits) != 1 || st.ErrorReason != string(usage.ReasonLimitMissing) || st.ErrorKind != "format" ||
		!strings.Contains(st.Error, `"Current session", "Current week (all models)" was read before`) {
		t.Errorf("one of three: %+v, error %q", st.Limits, st.Error)
	}
	// The two say different things.
	st = read("differ", strings.Replace(text, "2% used", "40% used", 1), limits, func(s State) bool { return s.ErrorReason == string(usage.ReasonReadersDisagree) })
	if st.Status != StatusPartial || !whole(st) {
		t.Errorf("they differ: %s, %+v", st.Status, st.Limits)
	}

	records := readLogs(t, p.Logs(), "usage")
	for _, want := range []string{`"from":"report"`, `"from":"text"`, `"extra":["51m of 5h"]`, `"report":[{"kind":"session"`,
		`"warning":{"stage":"parse","reason":"unexpected_format"`, `"reason":"limit_missing"`, `"reason":"readers_disagree"`} {
		if !strings.Contains(records, want) {
			t.Errorf("no %s in the usage records:\n%s", want, records)
		}
	}
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, `"values_from":"report"`) || !strings.Contains(ops, `"warning":{"stage":"parse"`) {
		t.Errorf("operation log:\n%s", ops)
	}
}

// The version of the claude in use is in the state. While it is an outdated
// one, each reading looks whether Claude Code has been updated, and then
// starts the new claude; otherwise the one running is kept.
func TestClaudeUpdated(t *testing.T) {
	p := paths.Paths{Base: t.TempDir()}
	fake := filepath.Join(p.Base, "claude")
	version := filepath.Join(p.Base, "version")
	script := strings.Replace(fakeClaude, "#!/bin/sh\n", "#!/bin/sh\nv=$(cat '"+version+"')\n"+
		"if [ \"$1\" = --version ]; then echo \"$v (Claude Code)\"; exit 0; fi\n", 1)
	script = strings.Replace(script, `"claude_code_version":"9.9.9"}'`, `"claude_code_version":"'"$v"'"}'`, 1)
	os.WriteFile(fake, []byte(script), 0o755)
	os.WriteFile(version, []byte("2.1.300"), 0o644)
	s := settings.Default()
	s.ClaudePath = fake
	c := New(p, oplog.New(p.Logs(), nil, nil), s, nil)
	defer c.stopResident()

	read := func(want string, starts int) {
		t.Helper()
		if !c.fetch("schedule") {
			t.Fatalf("the reading failed: %s", c.State().Error)
		}
		if got := c.State().ClaudeVersion; got != want {
			t.Errorf("version %q, want %q", got, want)
		}
		if n := strings.Count(readLogs(t, p.Logs(), "ops"), `"kind":"claude_start"`); n != starts {
			t.Errorf("claude was started %d times, want %d", n, starts)
		}
	}
	read("2.1.300", 1)
	read("2.1.300", 1) // not updated: the same claude goes on
	os.WriteFile(version, []byte("2.1.319"), 0o644)
	read("2.1.319", 2)
	os.WriteFile(version, []byte("2.1.320"), 0o644)
	read("2.1.319", 2) // new enough: later updates are left alone
}

func TestSaveSettings(t *testing.T) {
	c, rec, p, _ := start(t)
	rec.waitFor(t, func(s State) bool { return s.Status == StatusOK })
	s := c.State().Settings
	s.IntervalMinutes = 7
	if err := c.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, func(s State) bool { return s.Settings.IntervalMinutes == 7 })
	saved, err := settings.Load(p.Settings())
	if err != nil || saved.IntervalMinutes != 7 {
		t.Errorf("saved %+v, %v", saved, err)
	}
	s.IntervalMinutes = 0
	if err := c.SaveSettings(s); err == nil {
		t.Error("an interval of 0 was saved")
	}
}

func TestDaysElapsed(t *testing.T) {
	c, _, p, _ := start(t)
	reset := time.Date(2026, 10, 22, 7, 0, 0, 0, time.Local)
	now := time.Date(2026, 10, 18, 12, 0, 0, 0, time.Local)
	week := 7 * 24 * time.Hour

	// With no days.setay, Run writes the default one, which is then used.
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(readLogs(t, p.Logs(), "ops"), `"kind":"days_created"`) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if data, err := os.ReadFile(p.Days()); err != nil || string(data) != days.DefaultText {
		t.Fatalf("the default was not written: %v", err)
	}
	if _, ok := c.DaysElapsed(reset, week, now); !ok {
		t.Error("no value from the default days.setay")
	}
	time.Sleep(10 * time.Millisecond) // a new modification time for the next write

	all := "{ kinds = { a = 1; }; weekdays = { mon='a'; tue='a'; wed='a'; thu='a'; fri='a'; sat='a'; sun='a'; }; }"
	os.WriteFile(p.Days(), []byte(all), 0o644)
	got, ok := c.DaysElapsed(reset, week, now)
	plain := 1 - reset.Sub(now).Seconds()/week.Seconds()
	if !ok || got < plain-1e-9 || got > plain+1e-9 {
		t.Errorf("uniform days: %v %v, want %v", got, ok, plain)
	}
	if _, ok := c.DaysElapsed(reset, 5*time.Hour, now); ok {
		t.Error("a value for the five-hour limit")
	}

	// Editing the file is picked up; a broken file gives an error and no value.
	time.Sleep(10 * time.Millisecond) // a new modification time
	os.WriteFile(p.Days(), []byte("{ kinds = { a = 1; }; }"), 0o644)
	if _, ok := c.DaysElapsed(reset, week, now); ok || c.DaysError() == "" {
		t.Errorf("broken file: ok=%v error=%q", ok, c.DaysError())
	}
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, `"kind":"days_error"`) || !strings.Contains(ops, `"kind":"days_loaded"`) {
		t.Errorf("ops:\n%s", ops)
	}
}

func TestMovePastDays(t *testing.T) {
	// Not running: Run moves past days itself when it starts, and two moves at
	// a time get in each other's way.
	c := testController(t, t.TempDir())
	p := c.paths
	src := "{\n\tkinds = { a = 1; o = 0; };\n\tweekdays = { mon='a'; tue='a'; wed='a'; thu='a'; fri='a'; sat='o'; sun='o'; };\n" +
		"\tdays = {\n\t\to = [\n\t\t\t'2000-01-01', # long ago\n\t\t\t'2999-01-01',\n\t\t];\n\t};\n}\n"
	os.WriteFile(p.Days(), []byte(src), 0o644)
	c.movePastDays(time.Now())
	got, _ := os.ReadFile(p.Days())
	if !strings.Contains(string(got), "past_days = {\n\t\to = [\n\t\t\t'2000-01-01', # long ago\n") || strings.Count(string(got), "2999-01-01") != 1 {
		t.Errorf("got\n%s", got)
	}
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, `"kind":"days_moved"`) {
		t.Errorf("ops:\n%s", ops)
	}
}

// loginClaude answers like claude logged in when the file "loggedin" exists
// in its working directory, and like claude logged out otherwise.
const loginClaude = `#!/bin/sh
if [ "$1" = auth ]; then
  if [ -e loggedin ]; then echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"team","email":"x@example.com"}'; exit 0; fi
  echo '{"loggedIn":false,"authMethod":"none"}'; exit 1
fi
echo '{"type":"system","subtype":"init","claude_code_version":"9.9.9"}'
while IFS= read -r line; do
  if [ -e loggedin ]; then
    printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"local_command":"usage","result":"You are currently using your subscription to power your Claude Code usage\n\nCurrent session: 5% used · resets Oct 15 at 2:20pm (Asia/Tokyo)\n"}'
  else
    printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"local_command":"usage","result":"Total cost:            $0.0000\nTotal duration (API):  0s\n"}'
  fi
done
`

func TestLoggedOutAndBack(t *testing.T) {
	saved := minuteTick
	minuteTick = 200 * time.Millisecond
	defer func() { minuteTick = saved }()

	claudeTimeout = 15 * time.Second
	p := paths.Paths{Base: t.TempDir()}
	fake := filepath.Join(p.Base, "claude")
	os.WriteFile(fake, []byte(loginClaude), 0o755)
	os.MkdirAll(p.Work(), 0o755)
	rec := &recorder{}
	s := settings.Default()
	s.ClaudePath = fake
	c := New(p, oplog.New(p.Logs(), nil, nil), s, rec.publish)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	out := rec.waitFor(t, func(s State) bool { return s.Status == StatusFailed })
	if out.ErrorReason != "not_logged_in" || out.ErrorStage != "auth" {
		t.Errorf("logged out state: %+v", out)
	}
	if u := readLogs(t, p.Logs(), "usage"); !strings.Contains(u, `"reason":"not_logged_in"`) {
		t.Errorf("usage record:\n%s", u)
	}

	// Logging in elsewhere is noticed without a scheduled reading.
	os.WriteFile(filepath.Join(p.Work(), "loggedin"), nil, 0o644)
	back := rec.waitFor(t, func(s State) bool { return s.Status == StatusOK })
	if len(back.Limits) != 1 || back.ErrorReason != "" {
		t.Errorf("back: %+v", back)
	}
	ops := readLogs(t, p.Logs(), "ops")
	if !strings.Contains(ops, `"reason":"login_restored"`) || strings.Contains(ops, "x@example.com") {
		t.Errorf("ops:\n%s", ops)
	}
}

// expiryClaude is a Claude Code before 2.1.318, which gives no date. It is
// logged in, and on the interactive screen (started with
// --strict-mcp-config alone) warns that the login expires in 2 days.
const expiryClaude = `#!/bin/sh
if [ "$1" = auth ]; then echo '{"loggedIn":true,"authMethod":"claude.ai"}'; exit 0; fi
if [ "$1" = --strict-mcp-config ] && [ $# = 1 ]; then
  printf 'Your\033[1Clogin\033[1Cexpires\033[1Cin\033[1C2\033[1Cdays\r\n❯ \r\n'; sleep 60
fi
sleep 60
`

func TestCheckExpiry(t *testing.T) {
	savedSettle := expiry.Settle
	expiry.Settle = 300 * time.Millisecond
	defer func() { expiry.Settle = savedSettle }()

	p := paths.Paths{Base: t.TempDir()}
	fake := filepath.Join(p.Base, "claude")
	os.WriteFile(fake, []byte(expiryClaude), 0o755)
	s := settings.Default()
	s.ClaudePath = fake
	rec := &recorder{}
	c := New(p, oplog.New(p.Logs(), nil, nil), s, rec.publish)

	if got := c.checkExpiry(context.Background(), "test"); got != expiry.StatusDays {
		t.Fatalf("got %q", got)
	}
	st := c.State()
	if st.LoginExpiry == nil || st.LoginExpiry.Status != expiry.StatusDays || st.LoginExpiry.DaysLeft != 2 {
		t.Errorf("state: %+v", st.LoginExpiry)
	}
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, `"kind":"login_expiry"`) || !strings.Contains(ops, `"days_left":2`) {
		t.Errorf("ops:\n%s", ops)
	}

	// Turned off: no look, and the result is cleared.
	s.LoginExpiryCheck = false
	c.applySettings(s)
	if got := c.checkExpiry(context.Background(), "test"); got != "" || c.State().LoginExpiry != nil {
		t.Errorf("off: %q %+v", got, c.State().LoginExpiry)
	}
}

// A claude that gives the date is not started on a screen: the one here would
// ask a question there, as Claude Code may at any time.
func TestCheckExpiryFromDate(t *testing.T) {
	p := paths.Paths{Base: t.TempDir()}
	fake := filepath.Join(p.Base, "claude")
	date := time.Now().Add(5*24*time.Hour - time.Hour).UTC().Format(time.RFC3339)
	os.WriteFile(fake, []byte(`#!/bin/sh
if [ "$1" = auth ]; then echo '{"loggedIn":true,"authMethod":"claude.ai","loginExpiresAt":"`+date+`"}'; exit 0; fi
touch `+filepath.Join(p.Base, "started")+`; echo 'Use my browser?'; sleep 60
`), 0o755)
	s := settings.Default()
	s.ClaudePath = fake
	c := New(p, oplog.New(p.Logs(), nil, nil), s, (&recorder{}).publish)

	if got := c.checkExpiry(context.Background(), "test"); got != expiry.StatusDays {
		t.Fatalf("got %q", got)
	}
	// The login may end three days before the date.
	if e := c.State().LoginExpiry; e == nil || e.DaysLeft != 2 || e.Source != expiry.SourceAuthStatus {
		t.Errorf("state: %+v", e)
	}
	if _, err := os.Stat(filepath.Join(p.Base, "started")); err == nil {
		t.Error("the interactive claude was started")
	}
}

// After the login terminal is opened, the marker its script writes once the
// login has succeeded makes the controller look at the expiry once. Another
// look asked for by a login right after is skipped; one asked for by hand
// is not.
func TestLoginDoneLooksAtExpiry(t *testing.T) {
	savedSettle, savedFirst, savedEvery := expiry.Settle, expiryFirst, loginWatchEvery
	expiry.Settle, expiryFirst, loginWatchEvery = 300*time.Millisecond, time.Hour, 20*time.Millisecond
	defer func() { expiry.Settle, expiryFirst, loginWatchEvery = savedSettle, savedFirst, savedEvery }()

	p := paths.Paths{Base: t.TempDir()}
	fake := filepath.Join(p.Base, "claude")
	os.WriteFile(fake, []byte(expiryClaude), 0o755)
	s := settings.Default()
	s.ClaudePath = fake
	rec := &recorder{}
	c := New(p, oplog.New(p.Logs(), nil, nil), s, rec.publish)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		c.runExpiry(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	looks := func() int { return strings.Count(readLogs(t, p.Logs(), "ops"), `"kind":"login_expiry"`) }
	waitLooks := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if looks() >= n && !c.State().ExpiryChecking {
				return
			}
		}
		t.Fatalf("%d looks, want %d", looks(), n)
	}

	// A marker left from before is removed, and is no reason to look.
	marker := c.LoginDoneMarker()
	os.MkdirAll(filepath.Dir(marker), 0o755)
	os.WriteFile(marker, nil, 0o644)
	if got := c.PrepareLogin(); got != marker {
		t.Fatalf("marker %q, want %q", got, marker)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the old marker is still there")
	}
	c.NoteLoginOpened("login.command", nil)
	time.Sleep(100 * time.Millisecond)
	if n := looks(); n != 0 {
		t.Fatalf("looked %d times before the login finished", n)
	}

	// The login finishes.
	os.WriteFile(marker, nil, 0o644)
	waitLooks(1)
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, `"reason":"login_done"`) {
		t.Errorf("ops:\n%s", ops)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the marker was not removed")
	}
	rec.waitFor(t, func(st State) bool { return st.ExpiryChecking })

	// The same login, found restored a minute later: already looked at.
	c.CheckExpiryNow("login_restored")
	time.Sleep(200 * time.Millisecond)
	if n := looks(); n != 1 {
		t.Errorf("%d looks after login_restored, want 1", n)
	}

	// The button for looking again always looks.
	c.CheckExpiryNow("manual")
	waitLooks(2)
	if st := c.State(); st.LoginExpiry == nil || st.LoginExpiry.Status != expiry.StatusDays {
		t.Errorf("state: %+v", st.LoginExpiry)
	}
}

// A reading answered with a remembered value is asked again of a new claude,
// at most once every staleRestartEvery; a reading asked for by hand always
// starts a new claude first.
func TestStaleAnswerRestartsClaude(t *testing.T) {
	c, rec, p, _ := start(t)
	defer func() {
		if t.Failed() {
			t.Logf("ops:\n%s", readLogs(t, p.Logs(), "ops"))
		}
	}()
	rec.waitFor(t, func(s State) bool { return s.Status == StatusOK })
	starts := func() int { return strings.Count(readLogs(t, p.Logs(), "ops"), `"kind":"claude_start"`) }
	ends := func() int { return strings.Count(readLogs(t, p.Logs(), "ops"), `"kind":"fetch_end"`) }
	waitEnds := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if ends() >= n {
				return
			}
		}
		t.Fatalf("%d readings, want %d", ends(), n)
	}
	if n := starts(); n != 1 {
		t.Fatalf("%d claude starts after the first reading, want 1", n)
	}
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, `"usage_source":"endpoint"`) {
		t.Errorf("no usage_source in ops")
	}

	// Stale: one restart, and the reading asked again.
	os.WriteFile(filepath.Join(p.Work(), "stale"), nil, 0o644)
	c.FetchNow("wake")
	waitEnds(2)
	if n := starts(); n != 2 {
		t.Errorf("%d claude starts after a stale answer, want 2", n)
	}
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, "claude answered with a remembered value (replayed)") ||
		!strings.Contains(ops, `"usage_source":"replayed"`) {
		t.Errorf("stale answer not logged")
	}

	// Stale again within staleRestartEvery: no restart.
	c.FetchNow("wake")
	waitEnds(3)
	if n := starts(); n != 2 {
		t.Errorf("%d claude starts after a second stale answer, want 2", n)
	}

	// By hand: a new claude first, whatever the answers were.
	os.Remove(filepath.Join(p.Work(), "stale"))
	c.FetchNow("manual")
	waitEnds(4)
	if n := starts(); n != 3 {
		t.Errorf("%d claude starts after a reading by hand, want 3", n)
	}
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, "a reading asked for by hand; restarting claude") {
		t.Errorf("restart by hand not logged")
	}
}

// A reading by hand answered from the usage claude remembers is followed,
// once that has expired, by another reading.
func TestManualReadingFollowsUpASnapshot(t *testing.T) {
	savedLife, savedMargin := snapshotLife, followUpMargin
	snapshotLife, followUpMargin = 0, 50*time.Millisecond
	defer func() { snapshotLife, followUpMargin = savedLife, savedMargin }()

	c, rec, p, _ := start(t)
	defer func() {
		if t.Failed() {
			t.Logf("ops:\n%s", readLogs(t, p.Logs(), "ops"))
		}
	}()
	rec.waitFor(t, func(s State) bool { return s.Status == StatusOK })
	os.WriteFile(filepath.Join(p.Work(), "snapshot"), nil, 0o644)
	c.FetchNow("manual")
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if strings.Contains(readLogs(t, p.Logs(), "ops"), `"reason":"manual_follow_up"`) {
			break
		}
	}
	ops := readLogs(t, p.Logs(), "ops")
	if !strings.Contains(ops, `"reason":"manual_follow_up"`) || !strings.Contains(ops, `"snapshot_age_s":59`) ||
		!strings.Contains(ops, `"follow_up_in_s":0`) {
		t.Errorf("no follow-up reading")
	}

	// A scheduled reading answered from a snapshot is not followed up.
	waitIdle := func() {
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			l := readLogs(t, p.Logs(), "ops")
			if strings.Count(l, `"kind":"fetch_start"`) == strings.Count(l, `"kind":"fetch_end"`) {
				return
			}
		}
	}
	waitIdle()
	before := strings.Count(readLogs(t, p.Logs(), "ops"), `"reason":"manual_follow_up"`)
	c.FetchNow("wake")
	time.Sleep(500 * time.Millisecond)
	waitIdle()
	if after := strings.Count(readLogs(t, p.Logs(), "ops"), `"reason":"manual_follow_up"`); after != before {
		t.Errorf("a scheduled reading was followed up (%d -> %d)", before, after)
	}
}

func TestFollowUpWait(t *testing.T) {
	for _, c := range []struct{ age, want time.Duration }{
		{30 * time.Second, 32 * time.Second},
		{-1, 62 * time.Second},
		{90 * time.Second, 2 * time.Second},
	} {
		if got := followUpWait(c.age); got != c.want {
			t.Errorf("followUpWait(%v) = %v, want %v", c.age, got, c.want)
		}
	}
}

// warmUpApp starts a controller whose warm-up setting allows a period to
// start now (the chosen time is five hours ahead), ticking every 100 ms.
// When refuse is true, the fake claude turns the prompt down.
func warmUpApp(t *testing.T, refuse bool) paths.Paths {
	t.Helper()
	saved := minuteTick
	minuteTick = 100 * time.Millisecond
	t.Cleanup(func() { minuteTick = saved })

	p := paths.Paths{Base: t.TempDir()}
	fake := filepath.Join(p.Base, "claude")
	os.WriteFile(fake, []byte(fakeClaude), 0o755)
	if refuse {
		os.MkdirAll(p.Work(), 0o755)
		os.WriteFile(filepath.Join(p.Work(), "refuse"), nil, 0o644)
	}
	s := settings.Default()
	s.ClaudePath = fake
	s.WarmUpTimes = time.Now().Add(warmup.Period + 2*time.Minute).Format("15:04")
	c := New(p, oplog.New(p.Logs(), nil, nil), s, (&recorder{}).publish)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		ops := readLogs(t, p.Logs(), "ops")
		if strings.Contains(ops, `"decision":"sent"`) || strings.Contains(ops, `"decision":"failed"`) {
			break
		}
	}
	time.Sleep(time.Second) // ten more ticks
	return p
}

func sends(t *testing.T, p paths.Paths) int {
	data, _ := os.ReadFile(filepath.Join(p.Work(), "warmed"))
	return strings.Count(string(data), "sent")
}

// With no period running and the chosen time left free, the prompt is sent
// once; the period it started holds the next ticks back.
func TestWarmUpSendsOnce(t *testing.T) {
	p := warmUpApp(t, false)
	if n := sends(t, p); n != 1 {
		t.Fatalf("sent %d times\n%s", n, readLogs(t, p.Logs(), "ops"))
	}
	st := warmup.Load(p.WarmUp())
	if st.StartedAt.IsZero() || st.LastAttemptAt.IsZero() {
		t.Errorf("state %+v", st)
	}
	ops := readLogs(t, p.Logs(), "ops")
	if !strings.Contains(ops, `"input_tokens":20`) || !strings.Contains(ops, `"decision":"own_period"`) {
		t.Errorf("ops:\n%s", ops)
	}
}

// A prompt the model did not answer is not taken as a start, and is not
// tried again within warmup.MinGap.
func TestWarmUpRefusedIsNotAStart(t *testing.T) {
	p := warmUpApp(t, true)
	if n := sends(t, p); n != 1 {
		t.Fatalf("tried %d times\n%s", n, readLogs(t, p.Logs(), "ops"))
	}
	st := warmup.Load(p.WarmUp())
	if !st.StartedAt.IsZero() || st.LastAttemptAt.IsZero() {
		t.Errorf("state %+v", st)
	}
	ops := readLogs(t, p.Logs(), "ops")
	if !strings.Contains(ops, "the model did not answer") || !strings.Contains(ops, `"decision":"too_soon"`) {
		t.Errorf("ops:\n%s", ops)
	}
}

// While the five-hour period is running, the prompt is held back.
func TestWarmUpHeldBackWhileRunning(t *testing.T) {
	p := paths.Paths{Base: t.TempDir()}
	s := settings.Default()
	s.WarmUpTimes = "08:00"
	c := New(p, oplog.New(p.Logs(), nil, nil), s, nil)
	now := time.Now()
	// Told by what the limit is, not by what it is called.
	resets := FormatTime(now.Add(2 * time.Hour))
	c.state.Limits = limitsOf(&usage.Norm{Limits: []usage.NormLimit{
		{Label: "Session", Kind: usage.KindSession, Group: usage.GroupSession, UsedPct: 10, ResetsAt: &resets}}})
	c.warmUpTick(context.Background(), now)
	if ops := readLogs(t, p.Logs(), "ops"); !strings.Contains(ops, `"decision":"period_running"`) {
		t.Errorf("ops:\n%s", ops)
	}
	if _, err := os.Stat(filepath.Join(p.Work(), "warmed")); err == nil {
		t.Error("sent while the period was running")
	}
}
