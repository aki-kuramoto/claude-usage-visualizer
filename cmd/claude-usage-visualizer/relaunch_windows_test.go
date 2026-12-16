//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/job"
)

// The helper's environment: the directory for its reports, and the file it
// waits for before it looks at its job.
const relaunchHelperEnv = "CUV_TEST_RELAUNCH"

// TestRelaunchHelper is not a test: it is what TestLeaveJob starts. Each
// copy does what main does, and the one that goes on reports its id and
// stays for a while.
func TestRelaunchHelper(t *testing.T) {
	dir := os.Getenv(relaunchHelperEnv)
	if dir == "" {
		t.Skip("only for TestLeaveJob")
	}
	for i := 0; i < 1000; i++ { // until it is in the job
		if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	pid, err := leaveJob()
	if pid != 0 {
		return
	}
	report := fmt.Sprintf("%d %q %v", os.Getpid(), os.Getenv(relaunchedEnv), err)
	tmp := filepath.Join(dir, "tmp")
	os.WriteFile(tmp, []byte(report), 0o644)
	os.Rename(tmp, filepath.Join(dir, "report"))
	time.Sleep(30 * time.Second)
}

// TestLeaveJob starts a copy in a job, as an application that keeps what it
// starts in one does, ends the job, and expects the program to live on.
func TestLeaveJob(t *testing.T) {
	if call(procGetShellWindow) == 0 {
		t.Skip("no shell here")
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestRelaunchHelper$")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CUV_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, relaunchHelperEnv+"="+dir)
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

	var report []byte
	for i := 0; i < 1000 && report == nil; i++ {
		time.Sleep(10 * time.Millisecond)
		report, _ = os.ReadFile(filepath.Join(dir, "report"))
	}
	if report == nil {
		t.Fatal("no copy reported")
	}
	first, rest, _ := strings.Cut(string(report), " ")
	pid, _ := strconv.Atoi(first)
	if pid == cmd.Process.Pid {
		t.Fatalf("the copy in the job went on: %s", report)
	}
	p, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatalf("the new copy %s: %v", report, err)
	}
	defer windows.CloseHandle(p)
	defer windows.WaitForSingleObject(p, 5000) // so that its files can be deleted
	defer windows.TerminateProcess(p, 1)
	if rest != `"" <nil>` {
		t.Errorf("the new copy kept the mark or failed: %s", rest)
	}

	j.Terminate()
	cmd.Wait()
	if r, _ := windows.WaitForSingleObject(p, 1000); r != uint32(windows.WAIT_TIMEOUT) {
		t.Error("the new copy ended with the job")
	}
}
