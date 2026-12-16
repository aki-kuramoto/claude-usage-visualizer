//go:build !windows && !darwin

package main

import "github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"

// relaunch is for Windows and macOS (see relaunch_windows.go and
// relaunch_darwin.go); elsewhere there is only the headless mode.
func relaunch(paths.Paths, []string) (bool, error) { return false, nil }
