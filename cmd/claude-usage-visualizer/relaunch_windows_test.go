//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/instance"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/job"
)

const helperRun = "-test.run=^TestRelaunchHelper$"

// TestRelaunchHelper is not a test: it is what TestLeaveJob starts, with
// the directory for its reports as an argument. The shell starts the new
// copy with Explorer's environment, so arguments are all it gets: the copy
// the shell started has one more, and does what a window copy does, taking the
// lock and then the mutex, then reports and stays for a while.
func TestRelaunchHelper(t *testing.T) {
	rest := flag.Args()
	if len(rest) == 0 {
		t.Skip("only for TestLeaveJob")
	}
	dir := rest[0]
	name := "cuv-relaunch-test-" + filepath.Base(dir)
	lock := filepath.Join(dir, "instance.lock")
	if len(rest) > 1 {
		st := begin(lock, instance.Info{Name: name}, nil)
		if st.lock == nil {
			report(dir, "second", fmt.Sprintf("%d %d no lock: %+v %v", os.Getpid(), os.Getppid(), st.running, st.lockErr))
			return
		}
		defer st.lock.Release()
		m, err := windows.CreateMutex(nil, false, utf16Ptr(`Local\`+name))
		if err == nil {
			defer windows.CloseHandle(m)
		}
		report(dir, "second", fmt.Sprintf("%d %d %v", os.Getpid(), os.Getppid(), err))
		time.Sleep(30 * time.Second)
		return
	}
	for i := 0; i < 1000; i++ { // until it is in the job
		if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := begin(lock, instance.Info{Name: name}, func() (bool, error) {
		return leaveJob(name, []string{helperRun, dir, "again"})
	})
	report(dir, "first", fmt.Sprintf("%v %v %v", st.handedOver, st.relaunchErr, st.lock != nil))
}

func report(dir, name, s string) {
	tmp := filepath.Join(dir, name+".tmp")
	os.WriteFile(tmp, []byte(s), 0o644)
	os.Rename(tmp, filepath.Join(dir, name))
}

func waitReport(dir, name string) string {
	for i := 0; i < 1500; i++ {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			return string(b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ""
}

// TestLeaveJob starts a copy in a job, as an application that keeps what it
// starts in one does, and expects it to have the shell start a new copy, to
// end once that is up, and the new copy to live on after the job is ended.
func TestLeaveJob(t *testing.T) {
	w := windows.HWND(call(procGetShellWindow))
	if w == 0 {
		t.Skip("no shell here")
	}
	var shell uint32
	windows.GetWindowThreadProcessId(w, &shell)
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], helperRun, dir)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CUV_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	j, err := job.New()
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := j.AddPID(cmd.Process.Pid); err != nil {
		cmd.Process.Kill()
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "go"), nil, 0o644)

	second := waitReport(dir, "second")
	if second == "" {
		t.Fatalf("no new copy reported; the first reported %q", waitReport(dir, "first"))
	}
	fields := strings.SplitN(second, " ", 3)
	if len(fields) != 3 {
		t.Fatalf("the new copy reported %q", second)
	}
	pid, _ := strconv.Atoi(fields[0])
	ppid, _ := strconv.Atoi(fields[1])
	p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatalf("the new copy %q: %v", second, err)
	}
	defer windows.CloseHandle(p)
	defer windows.WaitForSingleObject(p, 5000) // so that its files can be deleted
	defer windows.TerminateProcess(p, 1)
	if ppid != int(shell) {
		t.Errorf("the new copy's parent is %d, not the shell %d", ppid, shell)
	}
	if fields[2] != "<nil>" {
		t.Errorf("the new copy could not hold the lock and the mutex: %s", fields[2])
	}

	if first := waitReport(dir, "first"); first != "true <nil> false" {
		t.Errorf("the first copy reported %q, not that it handed over", first)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("the first copy: %v", err)
	}

	j.Terminate()
	if r, _ := windows.WaitForSingleObject(p, 1000); r != uint32(windows.WAIT_TIMEOUT) {
		t.Error("the new copy ended with the job")
	}
	if in, err := instance.Running(filepath.Join(dir, "instance.lock")); in == nil || in.PID != pid {
		t.Errorf("the lock is held by %+v (%v), not the new copy %d", in, err, pid)
	}
}

// TestLeaveJobOutsideAJob expects a copy that is in no job to go on
// without asking the shell for anything.
func TestLeaveJobOutsideAJob(t *testing.T) {
	var in int32
	call(procIsProcessInJob, uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&in)))
	if in != 0 {
		t.Skip("this test runs in a job")
	}
	if ok, err := leaveJob("cuv-relaunch-test-none", nil); ok || err != nil {
		t.Errorf("leaveJob() = %v, %v; want false, nil", ok, err)
	}
}
