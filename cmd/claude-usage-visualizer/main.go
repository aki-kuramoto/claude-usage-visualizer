// Command claude-usage-visualizer shows how much of the Claude Code plan
// limits has been used, and keeps a record of it.
//
// On macOS and Windows it opens a window. Elsewhere, until the GUI exists
// there, run it with -headless: it reads and records usage without a window,
// printing the operation log to standard error.
//
// "claude-usage-visualizer mcp" instead serves the recorded usage to agents
// as an MCP server over standard input and output (see mcp.go).
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/app"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/instance"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/oplog"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/settings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		// Standard output is the protocol's; errors go to standard error,
		// which MCP clients keep as the server's log.
		if err := runMCP(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "claude-usage-visualizer mcp:", err)
			os.Exit(1)
		}
		return
	}
	headless := flag.Bool("headless", false, "read and record usage without a window")
	base := flag.String("base", "", "directory for settings and records (default <home>/.app-data/claude-usage-visualizer)")
	relaunched := flag.Bool("relaunched", false, "(set by the program itself) this copy was started again outside what first started it")
	flag.Parse()
	if *headless {
		attachConsole()
	}

	p, err := paths.Default()
	if *base != "" {
		// Absolute, so that a copy started again elsewhere finds it.
		var abs string
		abs, err = filepath.Abs(*base)
		p = paths.Paths{Base: abs}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "claude-usage-visualizer:", err)
		os.Exit(1)
	}

	// In headless mode the operation log is also printed, since there is
	// no window to look at. The window has no standard error to look at,
	// so it is kept in a file instead.
	var echo io.Writer
	var again func() (bool, error)
	if *headless {
		echo = os.Stderr
	} else if !*relaunched {
		// The new copy gets the same directory, and the mark that keeps
		// it from starting yet another.
		again = func() (bool, error) {
			return relaunch(p, []string{"-relaunched", "-base", p.Base})
		}
	}
	st := begin(p.Lock(), instance.Info{Headless: *headless, Name: instanceName(p.Base)}, again)
	heldLock = st.lock
	if !*headless && !st.handedOver && st.running == nil {
		keepStderr(p.Logs())
	}
	log := oplog.New(p.Logs(), echo, os.Stderr)
	if st.handedOver {
		log.Add(oplog.KindRelaunch, "", map[string]any{"from_pid": os.Getpid(), "started_again": true})
		return
	}
	if st.relaunchErr != nil {
		// Run on here: the only harm is being bound to what started it.
		log.Add(oplog.KindRelaunch, "", map[string]any{"from_pid": os.Getpid(), "error": st.relaunchErr.Error()})
	}
	if st.running != nil {
		os.Exit(yield(p, log, *st.running, *headless))
	}
	if st.lockErr != nil {
		// Run on: two copies at once are a lesser harm than none.
		log.Add(oplog.KindError, "", map[string]any{"what": "locking the directory, so that no second copy runs on it", "error": st.lockErr.Error()})
	}

	s, err := settings.Load(p.Settings())
	if err != nil {
		// Keep running with the defaults; the settings window shows them,
		// and saving from it replaces the broken file.
		log.Add(oplog.KindError, "", map[string]any{"what": "loading settings, using the defaults", "error": err.Error()})
		s = settings.Default()
	} else {
		log.Add(oplog.KindSettingsLoaded, "", map[string]any{"path": p.Settings(), "settings": s})
	}

	if *headless {
		runHeadless(p, log, s)
		return
	}
	if err := runGUI(p, log, s); err != nil {
		fmt.Fprintln(os.Stderr, "claude-usage-visualizer:", err)
		os.Exit(1)
	}
}

// newController is shared by both ways of running.
func newController(p paths.Paths, log *oplog.Log, s settings.Settings, publish func(app.State)) *app.Controller {
	return app.New(p, log, s, publish)
}
