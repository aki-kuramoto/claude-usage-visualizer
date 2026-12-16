//go:build !windows

package main

// leaveJob is for Windows, which has jobs (see relaunch_windows.go).
func leaveJob() (uint32, error) { return 0, nil }
