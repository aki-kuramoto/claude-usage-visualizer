//go:build darwin

package main

import "testing"

func TestBundleOf(t *testing.T) {
	for _, c := range []struct {
		exe, bundle string
		ok          bool
	}{
		{"/Applications/X.app/Contents/MacOS/x", "/Applications/X.app", true},
		{"/Users/me/Applications/Claude Usage.app/Contents/MacOS/x", "/Users/me/Applications/Claude Usage.app", true},
		{"/tmp/x", "", false},
		{"/tmp/go-build1/b001/exe/x", "", false},
		{"/tmp/X/Contents/MacOS/x", "", false},
		{"/tmp/X.app/Contents/Resources/x", "", false},
	} {
		if b, ok := bundleOf(c.exe); b != c.bundle || ok != c.ok {
			t.Errorf("bundleOf(%q) = %q, %v; want %q, %v", c.exe, b, ok, c.bundle, c.ok)
		}
	}
}

func TestNeedsRelaunch(t *testing.T) {
	none := func(string) string { return "" }
	hidden := func(k string) string {
		if k == "CUV_HIDDEN" {
			return "1"
		}
		return ""
	}
	snapshot := func(k string) string {
		if k == "CUV_SNAPSHOT_DIR" {
			return "/tmp/s"
		}
		return ""
	}
	for _, c := range []struct {
		name     string
		inBundle bool
		ppid     int
		getenv   func(string) string
		want     bool
	}{
		{"opened through LaunchServices", true, 1, none, false},
		{"run directly by another program", true, 4321, none, true},
		{"outside a bundle", false, 4321, none, false},
		{"hidden for a script", true, 4321, hidden, false},
		{"snapshots for a script", true, 4321, snapshot, false},
	} {
		if got := needsRelaunch(c.inBundle, c.ppid, c.getenv); got != c.want {
			t.Errorf("%s: needsRelaunch = %v, want %v", c.name, got, c.want)
		}
	}
}
