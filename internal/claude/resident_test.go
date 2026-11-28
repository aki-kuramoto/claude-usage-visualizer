package claude

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/oplog"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
)

// The test binary itself plays claude: TestMain turns into fakeClaude when
// FAKE_CLAUDE is set. It answers each input line the way claude answers
// /usage, or, by FAKE_MODE, hangs or exits.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_CLAUDE") == "1" {
		fakeClaude(os.Getenv("FAKE_MODE"))
		return
	}
	os.Exit(m.Run())
}

// fakeDebugLines are what claude's debug log says about where an answer
// came from, by the names FAKE_SOURCES lists.
var fakeDebugLines = map[string]string{
	"endpoint": "2026-11-27T02:22:10.276Z [DEBUG] fetchUtilization: GET /api/oauth/usage (attempt 1)\n" +
		"2026-11-27T02:22:10.476Z [DEBUG] fetchUtilization: 200 after 1 attempt(s)\n",
	"snapshot": "2026-11-27T02:22:10.276Z [DEBUG] Usage read answered from a snapshot 5s old; endpoint not asked\n",
	"replayed": "2026-11-27T02:22:10.276Z [DEBUG] fetchUtilization: /api/oauth/usage replayed \u2014 rate limited\n",
	"failed":   "2026-11-27T02:22:10.276Z [DEBUG] fetchUtilization: GET /api/oauth/usage (attempt 1)\n",
	"none":     "2026-11-27T02:22:10.276Z [DEBUG] something else\n",
}

func fakeClaude(mode string) {
	debug := ""
	for i, a := range os.Args {
		if a == "--debug-file" && i+1 < len(os.Args) {
			debug = os.Args[i+1]
		}
	}
	sources := strings.Split(os.Getenv("FAKE_SOURCES"), ",")
	fmt.Println(`{"type":"system","subtype":"init","claude_code_version":"9.9.9","model":"haiku","cwd":"/x"}`)
	in := bufio.NewScanner(os.Stdin)
	for n := 1; in.Scan(); n++ {
		switch mode {
		case "hang":
			time.Sleep(30 * time.Second)
		case "exit":
			fmt.Fprintln(os.Stderr, "something broke")
			os.Exit(3)
		default:
			// Use some processor time, as /usage does, so that it can be
			// measured.
			for end := time.Now().Add(50 * time.Millisecond); time.Now().Before(end); {
			}
			if debug != "" {
				f, _ := os.OpenFile(debug, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				f.WriteString(fakeDebugLines[sources[min(n, len(sources))-1]])
				f.Close()
			}
			fmt.Println(`{"type":"system","subtype":"hook_started"}`)
			fmt.Printf(`{"type":"assistant","usage_report":{"rate_limits":{"n":%d}}}`+"\n", n)
			fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"local_command":"usage","result":"Current session: %d%% used"}`+"\n", n)
		}
	}
}

// fakePath returns the program to start as claude: the test binary, or on
// Windows optionally a .cmd script that starts it, as npm installs claude.
func fakePath(t *testing.T, dir string, viaCmd bool) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !viaCmd {
		return exe
	}
	path := filepath.Join(dir, "claude.cmd")
	script := "@echo off\r\n\"" + exe + "\" %*\r\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func setup(t *testing.T, mode string) (*Resident, string) {
	return setupWith(t, mode, false)
}

func setupWith(t *testing.T, mode string, viaCmd bool) (*Resident, string) {
	timeout := 10 * time.Second
	if mode == "hang" {
		timeout = 500 * time.Millisecond
	}
	t.Helper()
	dir := t.TempDir()
	path := fakePath(t, dir, viaCmd)
	logs := filepath.Join(dir, "logs")
	r := New(Config{
		Path:    path,
		Dir:     dir,
		Env:     append(Env(os.Environ(), path), "FAKE_CLAUDE=1", "FAKE_MODE="+mode),
		Timeout: timeout,
		Log:     oplog.New(logs, nil, nil),
	})
	t.Cleanup(r.Stop)
	return r, logs
}

func opsText(t *testing.T, logs string) string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(logs, "ops-*.jsonl"))
	var b strings.Builder
	for _, f := range files {
		data, _ := os.ReadFile(f)
		b.Write(data)
	}
	return b.String()
}

func TestAnswersRepeatedly(t *testing.T) {
	r, logs := setup(t, "ok")
	testAnswersRepeatedly(t, r, logs)
}

func testAnswersRepeatedly(t *testing.T, r *Resident, logs string) {
	for i, want := range []string{"Current session: 1% used", "Current session: 2% used"} {
		ans, err := r.Ask("id")
		if err != nil {
			t.Fatalf("request %d: %+v", i, err)
		}
		if ans.Text != want || ans.LocalCommand != "usage" || !strings.Contains(string(ans.UsageReport), `"n":`) {
			t.Errorf("request %d: %+v", i, ans)
		}
		// ps on Linux reports whole seconds, so only Windows (100 ns) is
		// sure to see the 50 ms the fake spends.
		if ans.CPU < 0 || (runtime.GOOS == "windows" && ans.CPU == 0) {
			t.Errorf("request %d: CPU time not measured: %v", i, ans.CPU)
		}
	}
	ops := opsText(t, logs)
	if strings.Count(ops, `"kind":"claude_start"`) != 1 || !strings.Contains(ops, `"version":"9.9.9"`) {
		t.Errorf("ops:\n%s", ops)
	}
}

func TestTimeoutKillsAndRestarts(t *testing.T) {
	r, logs := setup(t, "hang")
	testTimeoutKillsAndRestarts(t, r, logs)
}

func testTimeoutKillsAndRestarts(t *testing.T, r *Resident, logs string) {
	_, err := r.Ask("first")
	if err == nil || err.Stage != usage.StageWait || err.Reason != usage.ReasonTimeout {
		t.Fatalf("got %+v", err)
	}
	if _, err := r.Ask("second"); err == nil || err.Reason != usage.ReasonTimeout {
		t.Fatalf("got %+v", err)
	}
	ops := opsText(t, logs)
	for _, kind := range []string{"claude_kill", "claude_exit"} {
		if strings.Count(ops, `"kind":"`+kind+`"`) < 2 {
			t.Errorf("expected two %s events:\n%s", kind, ops)
		}
	}
	if strings.Count(ops, `"kind":"claude_start"`) != 2 {
		t.Errorf("expected a restart:\n%s", ops)
	}
}

func TestExitWhileAnswering(t *testing.T) {
	r, logs := setup(t, "exit")
	_, err := r.Ask("id")
	if err == nil || err.Reason != usage.ReasonExited {
		t.Fatalf("got %+v", err)
	}
	// The exit event is written by another goroutine; give it a moment.
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(opsText(t, logs), "something broke") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if ops := opsText(t, logs); !strings.Contains(ops, `"code":3`) || !strings.Contains(ops, "something broke") {
		t.Errorf("exit not logged with its code and stderr:\n%s", ops)
	}
}

func TestStartFailure(t *testing.T) {
	r := New(Config{Path: filepath.Join(t.TempDir(), "missing"), Log: oplog.New(t.TempDir(), nil, nil)})
	if _, err := r.Ask("id"); err == nil || err.Stage != usage.StageSpawn || err.Reason != usage.ReasonStartFailed {
		t.Errorf("got %+v", err)
	}
}

// With a debug log, each answer says where it came from, read from the lines
// that request added to the log.
func TestSourceFromDebugLog(t *testing.T) {
	dir := t.TempDir()
	path := fakePath(t, dir, false)
	logs := filepath.Join(dir, "logs")
	want := []Source{SourceEndpoint, SourceSnapshot, SourceReplayed, SourceFailed, SourceUnknown}
	r := New(Config{
		Path:      path,
		Dir:       dir,
		Env:       append(Env(os.Environ(), path), "FAKE_CLAUDE=1", "FAKE_MODE=ok", "FAKE_SOURCES=endpoint,snapshot,replayed,failed,none"),
		Timeout:   10 * time.Second,
		Log:       oplog.New(logs, nil, nil),
		DebugFile: filepath.Join(dir, "debug.log"),
	})
	t.Cleanup(r.Stop)
	for i, w := range want {
		ans, err := r.Ask("id")
		if err != nil {
			t.Fatalf("request %d: %+v", i, err)
		}
		if ans.Source != w || ans.Source.Stale() != (w == SourceReplayed || w == SourceFailed) {
			t.Errorf("request %d: source %q, want %q", i, ans.Source, w)
		}
		if wantAge := map[bool]time.Duration{true: 5 * time.Second, false: -1}[w == SourceSnapshot]; ans.SnapshotAge != wantAge {
			t.Errorf("request %d: snapshot age %v, want %v", i, ans.SnapshotAge, wantAge)
		}
	}
	if ops := opsText(t, logs); !strings.Contains(ops, `"--debug-file"`) {
		t.Errorf("claude was not started with --debug-file:\n%s", ops)
	}
}

// A debug log past MaxDebugLog is started afresh with a new claude.
func TestLargeDebugLogRestartsClaude(t *testing.T) {
	saved := MaxDebugLog
	MaxDebugLog = 10
	defer func() { MaxDebugLog = saved }()
	dir := t.TempDir()
	path := fakePath(t, dir, false)
	logs := filepath.Join(dir, "logs")
	debug := filepath.Join(dir, "debug.log")
	r := New(Config{
		Path:      path,
		Dir:       dir,
		Env:       append(Env(os.Environ(), path), "FAKE_CLAUDE=1", "FAKE_MODE=ok", "FAKE_SOURCES=endpoint"),
		Timeout:   10 * time.Second,
		Log:       oplog.New(logs, nil, nil),
		DebugFile: debug,
	})
	t.Cleanup(r.Stop)
	for i := 0; i < 2; i++ {
		if ans, err := r.Ask("id"); err != nil || ans.Source != SourceEndpoint {
			t.Fatalf("request %d: %+v %+v", i, ans, err)
		}
	}
	ops := opsText(t, logs)
	if strings.Count(ops, `"kind":"claude_start"`) != 2 || !strings.Contains(ops, "debug log grew too large") {
		t.Errorf("ops:\n%s", ops)
	}
}
