package claude

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"time"
)

// NeededVersion is the oldest Claude Code with everything this application
// uses: since it, "claude auth status" gives the date the login expires.
// Older ones work too, but the warning before the login expires is then less
// certain (see package expiry), so the user is told to update.
const NeededVersion = "2.1.318"

var versionNumber = regexp.MustCompile(`^\s*(\d+)\.(\d+)\.(\d+)`)

// Outdated tells whether version is older than NeededVersion. One that cannot
// be read is not called outdated.
func Outdated(version string) bool {
	v := versionNumber.FindStringSubmatch(version)
	needed := versionNumber.FindStringSubmatch(NeededVersion)
	if v == nil {
		return false
	}
	for i := 1; i < len(needed); i++ {
		a, _ := strconv.Atoi(v[i])
		b, _ := strconv.Atoi(needed[i])
		if a != b {
			return a < b
		}
	}
	return false
}

// Version runs "claude --version", which prints "2.1.300 (Claude Code)" and
// takes a fraction of a second. It tells what is installed now; a claude
// started before an update keeps running as the old one.
func Version(path, dir string, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Dir = dir
	prepare(cmd) // no console window on Windows
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("claude --version: %v", err)
	}
	m := versionNumber.FindString(string(out))
	if m == "" {
		return "", fmt.Errorf("claude --version printed no version: %q", truncate(string(out), 200))
	}
	return m, nil
}
