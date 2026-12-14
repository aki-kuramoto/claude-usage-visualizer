package warmup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

var jst = time.FixedZone("JST", 9*3600)

func at(day, hour, min int) time.Time { return time.Date(2026, 12, day, hour, min, 0, 0, jst) }

func TestParseTimes(t *testing.T) {
	got, err := ParseTimes("23:00 8:00,13:00  08:00")
	if err != nil || len(got) != 3 || got[0] != (Clock{8, 0}) || got[2] != (Clock{23, 0}) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := ParseTimes(" "); err != nil || len(got) != 0 {
		t.Errorf("empty: %v, %v", got, err)
	}
	for _, bad := range []string{"24:00", "8", "08:60", "8:5", "08:00am", "x"} {
		if _, err := ParseTimes(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNext(t *testing.T) {
	times, _ := ParseTimes("08:00, 13:00, 18:00, 23:00")
	for _, c := range []struct{ now, want time.Time }{
		{at(10, 7, 0), at(10, 8, 0)},
		{at(10, 8, 0), at(10, 13, 0)}, // strictly after
		{at(10, 23, 30), at(11, 8, 0)},
	} {
		if got := Next(times, c.now, jst); !got.Equal(c.want) {
			t.Errorf("Next(%v) = %v, want %v", c.now, got, c.want)
		}
	}
}

// world is the account as far as the five-hour period goes, for running
// Decide minute by minute as the application does.
type world struct {
	t         *testing.T
	setting   string
	path      string
	periodEnd time.Time // the running period's end; zero or past when none
	// asleep tells the minutes the machine is off; succeeds whether a
	// prompt sent at a time gets an answer from the model; stale makes the
	// readings show no period, whatever is running.
	asleep   func(time.Time) bool
	succeeds func(time.Time) bool
	stale    bool

	attempts, starts []time.Time
}

func newWorld(t *testing.T, setting string) *world {
	return &world{t: t, setting: setting, path: filepath.Join(t.TempDir(), "warm-up.json"),
		asleep: func(time.Time) bool { return false }, succeeds: func(time.Time) bool { return true }}
}

// use is the user using Claude at now, which starts a period if none runs.
func (w *world) use(now time.Time) {
	if !w.periodEnd.After(now) {
		w.periodEnd = now.Add(Period)
	}
}

func (w *world) run(from, to time.Time) {
	for now := from; now.Before(to); now = now.Add(time.Minute) {
		if w.asleep(now) {
			continue
		}
		ends := w.periodEnd
		if w.stale || !ends.After(now) {
			ends = time.Time{}
		}
		st, d, _ := Decide(Load(w.path), w.setting, now, ends, jst)
		if d != Send {
			continue
		}
		if err := Save(w.path, st); err != nil {
			w.t.Fatal(err)
		}
		w.attempts = append(w.attempts, now)
		if !w.succeeds(now) {
			continue
		}
		w.use(now)
		w.starts = append(w.starts, now)
		st = Load(w.path)
		st.StartedAt = now
		Save(w.path, st)
	}
}

func same(got, want []time.Time) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !got[i].Equal(want[i]) {
			return false
		}
	}
	return true
}

// With chosen times five hours apart, periods start at each of them, and
// the night's gap waits for the morning's time.
func TestStartsAtTheChosenTimes(t *testing.T) {
	w := newWorld(t, "07:00, 12:00, 17:00, 22:00")
	w.run(at(10, 6, 0), at(11, 12, 30))
	want := []time.Time{at(10, 7, 0), at(10, 12, 0), at(10, 17, 0), at(10, 22, 0), at(11, 7, 0), at(11, 12, 0)}
	if !same(w.starts, want) {
		t.Errorf("starts %v", w.starts)
	}
}

// With one chosen time, periods follow each other all day, and the one that
// would cover the chosen time waits for it.
func TestOneTimeKeepsPeriodsGoing(t *testing.T) {
	w := newWorld(t, "08:00")
	w.run(at(10, 7, 0), at(11, 9, 0))
	want := []time.Time{at(10, 8, 0), at(10, 13, 0), at(10, 18, 0), at(10, 23, 0), at(11, 8, 0)}
	if !same(w.starts, want) {
		t.Errorf("starts %v", w.starts)
	}
}

// A period the user started, ending at 13:00, with times at 7, 12, 17 and
// 22: a period started at 13:00 would cover 17:00, so it waits for 17:00.
func TestWaitsRatherThanCoverATime(t *testing.T) {
	w := newWorld(t, "07:00, 12:00, 17:00, 22:00")
	w.periodEnd = at(10, 13, 0)
	w.run(at(10, 9, 0), at(10, 17, 30))
	if !same(w.starts, []time.Time{at(10, 17, 0)}) {
		t.Errorf("starts %v", w.starts)
	}
}

// A period ending a minute after a chosen time still leaves the next one
// free, within Leeway.
func TestLeewayForResetTimes(t *testing.T) {
	w := newWorld(t, "12:00, 17:00, 22:00")
	w.periodEnd = at(10, 17, 1)
	w.run(at(10, 16, 0), at(10, 17, 30))
	if !same(w.starts, []time.Time{at(10, 17, 1)}) {
		t.Errorf("starts %v", w.starts)
	}
}

// A prompt the model does not answer is not a start: it is tried again,
// but never within MinGap of the last attempt.
func TestFailureIsNotAStart(t *testing.T) {
	w := newWorld(t, "08:00")
	w.succeeds = func(now time.Time) bool { return now.After(at(10, 9, 0)) }
	w.run(at(10, 7, 0), at(10, 10, 0))
	want := []time.Time{at(10, 8, 0), at(10, 8, 30), at(10, 9, 0), at(10, 9, 30)}
	if !same(w.attempts, want) || !same(w.starts, []time.Time{at(10, 9, 30)}) {
		t.Errorf("attempts %v starts %v", w.attempts, w.starts)
	}
}

// Readings that never show the period (stale, say) do not make it send
// again while a prompt of its own succeeded less than five hours ago.
func TestOwnStartWithoutReadings(t *testing.T) {
	w := newWorld(t, "08:00")
	w.stale = true
	w.run(at(10, 7, 0), at(10, 18, 30))
	want := []time.Time{at(10, 8, 0), at(10, 13, 0), at(10, 18, 0)}
	if !same(w.starts, want) {
		t.Errorf("starts %v", w.starts)
	}
}

// A crash right after the attempt is saved, before the prompt goes out:
// nothing more within MinGap, and none at all if it did go out.
func TestCrashAfterSaving(t *testing.T) {
	path := filepath.Join(t.TempDir(), "warm-up.json")
	st, d, _ := Decide(State{}, "08:00", at(10, 8, 0), time.Time{}, jst)
	if d != Send {
		t.Fatalf("decision %v", d)
	}
	Save(path, st)
	for now := at(10, 8, 1); now.Before(at(10, 8, 30)); now = now.Add(time.Minute) {
		if _, d, _ := Decide(Load(path), "08:00", now, time.Time{}, jst); d == Send {
			t.Fatalf("sent again at %v", now)
		}
	}
	// It did go out: the readings show the period.
	if _, d, _ := Decide(Load(path), "08:00", at(10, 8, 31), at(10, 13, 0), jst); d != Running {
		t.Errorf("decision %v", d)
	}
}

// Asleep from 07:30 to 23:40: one start on waking, if it leaves the
// morning's time free.
func TestWakingUp(t *testing.T) {
	w := newWorld(t, "08:00, 13:00, 18:00, 23:00")
	w.asleep = func(now time.Time) bool { return !now.Before(at(10, 7, 30)) && now.Before(at(10, 23, 40)) }
	w.run(at(10, 7, 0), at(11, 9, 0))
	// 23:40 + 5h = 04:40, before 08:00: start on waking; 04:40 + 5h would
	// cover 08:00: wait for it.
	if !same(w.starts, []time.Time{at(10, 23, 40), at(11, 8, 0)}) {
		t.Errorf("starts %v", w.starts)
	}
}

func TestOffAndBadSettings(t *testing.T) {
	if _, d, _ := Decide(State{}, "", at(10, 8, 0), time.Time{}, jst); d != Off {
		t.Errorf("empty: %v", d)
	}
	if _, d, _ := Decide(State{}, "25:00", at(10, 8, 0), time.Time{}, jst); d != Malformed {
		t.Errorf("bad: %v", d)
	}
}

// Over a month of sleeps, user activity and failing prompts: attempts never
// within MinGap, starts never within a period of each other, and never a
// start while a period runs.
func TestNoBurstOverAMonth(t *testing.T) {
	w := newWorld(t, "07:00, 12:00, 17:00, 22:00")
	w.asleep = func(now time.Time) bool {
		h := now.Hour()
		return (now.Day()%3 == 0 && h >= 2 && h < 15) || (now.Day()%5 == 0 && h >= 19)
	}
	w.succeeds = func(now time.Time) bool { return now.Minute()%7 != 0 }
	for day := 1; day <= 30; day++ {
		w.run(at(day, 0, 0), at(day, 10, 0))
		w.use(at(day, 10, 0)) // the user works at ten
		w.run(at(day, 10, 0), at(day+1, 0, 0))
	}
	for i := 1; i < len(w.attempts); i++ {
		if w.attempts[i].Sub(w.attempts[i-1]) < MinGap {
			t.Fatalf("attempts at %v and %v", w.attempts[i-1], w.attempts[i])
		}
	}
	for i := 1; i < len(w.starts); i++ {
		if w.starts[i].Sub(w.starts[i-1]) < Period {
			t.Fatalf("starts at %v and %v", w.starts[i-1], w.starts[i])
		}
	}
	if len(w.starts) == 0 || len(w.attempts) > 30*8 {
		t.Errorf("%d attempts, %d starts", len(w.attempts), len(w.starts))
	}
}

// The state written by the first version (a planned time and the last send)
// keeps its last send as the last attempt.
func TestLoadsTheFirstVersionsState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "warm-up.json")
	os.WriteFile(path, []byte(`{"times":"08:00","next_at":"2026-12-14T18:00:00+09:00","last_sent_at":"2026-12-14T13:00:07+09:00"}`), 0o644)
	st := Load(path)
	if !st.LastAttemptAt.Equal(at(14, 13, 0).Add(7*time.Second)) || !st.LastSentAt.IsZero() {
		t.Errorf("%+v", st)
	}
	if _, d, _ := Decide(st, "08:00", at(14, 13, 20), time.Time{}, jst); d == Send {
		t.Error("sent within MinGap of the first version's last send")
	}
}
