package claude

import "testing"

func TestOutdated(t *testing.T) {
	for v, want := range map[string]bool{
		"2.1.300":               true,
		"2.1.317":               true,
		"2.1.99":                true, // numbers, not text
		"2.0.999":               true,
		"1.9.999":               true,
		"2.1.300 (Claude Code)": true,
		NeededVersion:           false,
		"2.1.319":               false,
		"2.1.1000":              false,
		"2.2.0":                 false,
		"3.0.0-beta.1":          false,
		"":                      false,
		"unknown":               false,
	} {
		if got := Outdated(v); got != want {
			t.Errorf("%q: got %v", v, got)
		}
	}
}
