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

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/app"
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
	flag.Parse()
	if *headless {
		attachConsole()
	}

	p, err := paths.Default()
	if *base != "" {
		p, err = paths.Paths{Base: *base}, nil
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "claude-usage-visualizer:", err)
		os.Exit(1)
	}

	// In headless mode the operation log is also printed, since there is
	// no window to look at. The window has no standard error to look at,
	// so it is kept in a file instead.
	var echo io.Writer
	var relaunched uint32
	var relaunchErr error
	if *headless {
		echo = os.Stderr
	} else if relaunched, relaunchErr = leaveJob(); relaunched == 0 {
		keepStderr(p.Logs())
	}
	log := oplog.New(p.Logs(), echo, os.Stderr)
	if relaunched != 0 {
		log.Add(oplog.KindRelaunch, "", map[string]any{"from_pid": os.Getpid(), "pid": relaunched})
		return
	}
	if relaunchErr != nil {
		// Run on here: the only harm is ending with what started it.
		log.Add(oplog.KindRelaunch, "", map[string]any{"from_pid": os.Getpid(), "error": relaunchErr.Error()})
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
