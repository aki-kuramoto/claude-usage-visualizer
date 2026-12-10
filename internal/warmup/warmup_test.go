package warmup

import (
	"path/filepath"
	"testing"
	"time"
)

var jst = time.FixedZone("JST", 9*3600)

const four = "08:00, 13:00, 18:00, 23:00"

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
	times, _ := ParseTimes(four)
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

// sim runs Step every minute from start to end, skipping the minutes in
// asleep (the machine was off), saving and loading the state through a file
// as the application does, and returns when it sent.
func sim(t *testing.T, setting string, start, end time.Time, asleep func(time.Time) bool) []time.Time {
	t.Helper()
	path := filepath.Join(t.TempDir(), "warm-up.json")
	var sent []time.Time
	for now := start; now.Before(end); now = now.Add(time.Minute) {
		if asleep != nil && asleep(now) {
			continue
		}
		st, d := Step(Load(path), setting, now, jst)
		if err := Save(path, st); err != nil {
			t.Fatal(err)
		}
		if d == Send {
			sent = append(sent, now)
		}
	}
	return sent
}

func TestSendsAtEachTime(t *testing.T) {
	sent := sim(t, four, at(10, 7, 0), at(11, 7, 0), nil)
	want := []time.Time{at(10, 8, 0), at(10, 13, 0), at(10, 18, 0), at(10, 23, 0)}
	if len(sent) != len(want) {
		t.Fatalf("sent %v", sent)
	}
	for i := range want {
		if !sent[i].Equal(want[i]) {
			t.Errorf("send %d at %v, want %v", i, sent[i], want[i])
		}
	}
}

// Turned on just after a time, it waits for the next one rather than
// sending at once.
func TestTurningOnDoesNotSendAtOnce(t *testing.T) {
	sent := sim(t, four, at(10, 8, 1), at(10, 12, 59), nil)
	if len(sent) != 0 {
		t.Errorf("sent %v", sent)
	}
}

// Asleep from 07:00 to 23:30, past four times: one prompt on waking.
func TestMissedTimesCountOnce(t *testing.T) {
	asleep := func(now time.Time) bool { return !now.Before(at(10, 7, 30)) && now.Before(at(10, 23, 30)) }
	sent := sim(t, four, at(10, 7, 0), at(11, 7, 0), asleep)
	if len(sent) != 1 || !sent[0].Equal(at(10, 23, 30)) {
		t.Errorf("sent %v", sent)
	}
}

// Waking just before a time: the missed one is sent on waking, and the next
// one, ten minutes later, is held back by MinGap.
func TestWakingNearATime(t *testing.T) {
	asleep := func(now time.Time) bool { return !now.Before(at(10, 7, 30)) && now.Before(at(10, 12, 50)) }
	sent := sim(t, four, at(10, 7, 0), at(10, 17, 0), asleep)
	if len(sent) != 1 || !sent[0].Equal(at(10, 12, 50)) {
		t.Errorf("sent %v", sent)
	}
}

// Times closer together than MinGap never send closer than MinGap.
func TestCloseTimesKeepTheGap(t *testing.T) {
	sent := sim(t, "10:00 10:10 10:20 10:40", at(10, 9, 0), at(10, 12, 0), nil)
	for i := 1; i < len(sent); i++ {
		if sent[i].Sub(sent[i-1]) < MinGap {
			t.Errorf("sent %v and %v", sent[i-1], sent[i])
		}
	}
	if len(sent) != 2 {
		t.Errorf("sent %v", sent)
	}
}

// A crash right after the state is saved, before the prompt goes out, loses
// that prompt; starting again sends nothing until the next time.
func TestCrashAfterSaving(t *testing.T) {
	path := filepath.Join(t.TempDir(), "warm-up.json")
	Save(path, State{Times: four, NextAt: at(10, 8, 0)})
	st, d := Step(Load(path), four, at(10, 8, 0), jst)
	if d != Send {
		t.Fatalf("decision %v", d)
	}
	Save(path, st)
	// The crash. Starting again a few minutes later:
	for now := at(10, 8, 1); now.Before(at(10, 13, 0)); now = now.Add(time.Minute) {
		st, d := Step(Load(path), four, now, jst)
		Save(path, st)
		if d == Send {
			t.Fatalf("sent again at %v", now)
		}
	}
}

// The clock going back a day plans afresh instead of sending.
func TestClockGoingBack(t *testing.T) {
	st := State{Times: four, NextAt: at(12, 8, 0), LastSentAt: at(11, 23, 0)}
	st, d := Step(st, four, at(10, 9, 0), jst)
	if d != Planned || !st.NextAt.Equal(at(10, 13, 0)) {
		t.Errorf("%v %+v", d, st)
	}
}

// A changed setting plans afresh; an empty one turns it off; a bad one
// sends nothing.
func TestSettingChanges(t *testing.T) {
	st := State{Times: four, NextAt: at(10, 13, 0)}
	st, d := Step(st, "14:00", at(10, 13, 30), jst)
	if d != Planned || !st.NextAt.Equal(at(10, 14, 0)) {
		t.Errorf("changed: %v %+v", d, st)
	}
	if st, d := Step(st, "", at(10, 14, 30), jst); d != Off || !st.NextAt.IsZero() {
		t.Errorf("off: %v %+v", d, st)
	}
	if _, d := Step(st, "25:00", at(10, 14, 30), jst); d != Malformed {
		t.Errorf("bad: %v", d)
	}
}

// Over a month of random-looking sleeps, there is never more than one send
// per planned time, and never two within MinGap.
func TestNoBurstOverAMonth(t *testing.T) {
	asleep := func(now time.Time) bool {
		h := now.Hour()
		return (now.Day()%3 == 0 && h >= 2 && h < 15) || (now.Day()%5 == 0 && h >= 19)
	}
	sent := sim(t, four, at(1, 0, 0), at(31, 0, 0), asleep)
	for i := 1; i < len(sent); i++ {
		if sent[i].Sub(sent[i-1]) < MinGap {
			t.Fatalf("sent %v and %v", sent[i-1], sent[i])
		}
	}
	if len(sent) > 30*4 {
		t.Errorf("%d sends in 30 days", len(sent))
	}
}
