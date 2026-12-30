package main

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/instance"
)

// TestBeginHandsOver expects the lock to be free for the new copy while this
// one has it started, and this one not to take it afterwards.
func TestBeginHandsOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	st := begin(path, instance.Info{}, func() (bool, error) {
		l, held, err := instance.Acquire(path, instance.Info{Name: "new"})
		if l == nil {
			t.Fatalf("the new copy got no lock: %+v, %v", held, err)
		}
		t.Cleanup(l.Release)
		return true, nil
	})
	if !st.handedOver || st.lock != nil || st.running != nil {
		t.Errorf("begin() = %+v; want only handedOver", st)
	}
}

// TestBeginGoesOn expects a copy that could not be started again to run on
// with the lock.
func TestBeginGoesOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	st := begin(path, instance.Info{}, func() (bool, error) { return false, errors.New("no shell") })
	if st.handedOver || st.lock == nil || st.running != nil || st.relaunchErr == nil {
		t.Fatalf("begin() = %+v; want the lock and the error", st)
	}
	st.lock.Release()
}

// TestBeginLate expects this copy to yield when the new one came up after
// all, too late to be waited for.
func TestBeginLate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	st := begin(path, instance.Info{}, func() (bool, error) {
		l, _, _ := instance.Acquire(path, instance.Info{Name: "late"})
		t.Cleanup(l.Release)
		return false, errors.New("did not come up")
	})
	if st.lock != nil || st.running == nil || st.running.Name != "late" {
		t.Errorf("begin() = %+v; want the late copy", st)
	}
}

// TestBeginSecond expects a second copy to start nothing.
func TestBeginSecond(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	l, _, err := instance.Acquire(path, instance.Info{Name: "first", Headless: true})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	st := begin(path, instance.Info{}, func() (bool, error) {
		t.Error("it was started again although a copy runs")
		return true, nil
	})
	if st.lock != nil || st.running == nil || st.running.Name != "first" || !st.running.Headless {
		t.Errorf("begin() = %+v; want the first copy", st)
	}
}
