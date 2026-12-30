//go:build !darwin && !windows

package main

import (
	"errors"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/instance"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/oplog"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/settings"
)

func runGUI(paths.Paths, *oplog.Log, settings.Settings) error {
	return errors.New("there is no window on this OS yet; run with -headless")
}

// With no window there is nothing to show; what goes to standard error has to
// do.
func showRunning(instance.Info) bool { return false }
func tell(title, message string)     {}
func preferredLanguages() []string   { return nil }
