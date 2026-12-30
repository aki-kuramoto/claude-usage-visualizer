package instance

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func acquire(t *testing.T, path string, me Info) *Lock {
	t.Helper()
	l, held, err := Acquire(path, me)
	if l == nil || held != nil || err != nil {
		t.Fatalf("Acquire() = %v, %+v, %v; want the lock", l, held, err)
	}
	return l
}

func TestOneAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "instance.lock")
	if in, err := Running(path); in != nil || err != nil {
		t.Fatalf("Running() before any = %+v, %v", in, err)
	}
	l := acquire(t, path, Info{Name: "a", Headless: true})
	want := Info{PID: os.Getpid(), Name: "a", Headless: true}
	if in, err := Running(path); err != nil || in == nil || *in != want {
		t.Errorf("Running() = %+v, %v; want %+v", in, err, want)
	}
	if l2, held, err := Acquire(path, Info{Name: "b"}); l2 != nil || err != nil || held == nil || *held != want {
		t.Errorf("second Acquire() = %v, %+v, %v; want %+v", l2, held, err, want)
	}
	l.Release()
	if in, err := Running(path); in != nil || err != nil {
		t.Errorf("Running() after the release = %+v, %v", in, err)
	}
	acquire(t, path, Info{Name: "b"}).Release()
}

// TestLookingDoesNotStop expects a copy that starts for good not to be
// stopped by others that only look.
func TestLookingDoesNotStop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	acquire(t, path, Info{}).Release()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					Running(path)
					time.Sleep(time.Millisecond)
				}
			}
		}()
	}
	for i := 0; i < 50; i++ {
		acquire(t, path, Info{}).Release()
	}
	close(stop)
	wg.Wait()
}

func TestWaitsForOneThatIsEnding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	l := acquire(t, path, Info{})
	l.SetEnding()
	time.AfterFunc(200*time.Millisecond, l.Release)
	if in, err := Running(path); in != nil || err != nil {
		t.Errorf("Running() = %+v, %v; want to have waited for the end", in, err)
	}
}

func TestNoLockPossible(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l, held, err := Acquire(filepath.Join(file, "instance.lock"), Info{})
	if l != nil || held != nil || err == nil {
		t.Errorf("Acquire() = %v, %+v, %v; want an error", l, held, err)
	}
	l.SetEnding() // both do nothing without a lock
	l.Release()
}

// TestHolder is not a test: TestKilled runs it to hold the lock.
func TestHolder(t *testing.T) {
	path := os.Getenv("CUV_TEST_HOLD_LOCK")
	if path == "" {
		t.Skip("only for TestKilled")
	}
	acquire(t, path, Info{Name: "killed"})
	time.Sleep(time.Minute)
}

// TestKilled expects nothing to be left of a copy that was killed.
func TestKilled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHolder$")
	cmd.Env = append(os.Environ(), "CUV_TEST_HOLD_LOCK="+path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var in *Info
	for i := 0; i < 1000 && in == nil; i++ {
		in, _ = Running(path)
		time.Sleep(10 * time.Millisecond)
	}
	cmd.Process.Kill()
	cmd.Wait()
	if in == nil || in.PID != cmd.Process.Pid || in.Name != "killed" {
		t.Errorf("Running() = %+v; want process %d", in, cmd.Process.Pid)
	}
	acquire(t, path, Info{}).Release()
}
