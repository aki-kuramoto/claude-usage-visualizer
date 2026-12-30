package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/i18n"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/instance"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/oplog"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/settings"
)

// heldLock keeps the directory for this copy until the process ends. It is a
// variable of the package so that it is never garbage collected, which would
// let go of the lock. It is nil when there could be no lock.
var heldLock *instance.Lock

// startup is how starting went: one of running, handedOver or neither, in
// which case this copy goes on.
type startup struct {
	// running is the copy that has the directory already.
	running *instance.Info
	// handedOver is whether a new copy was started in place of this one.
	handedOver  bool
	relaunchErr error
	// lock is nil with a lockErr when there can be no lock.
	lock    *instance.Lock
	lockErr error
}

// begin settles which copy runs on the directory with the lock file at path.
// again starts a new copy in place of this one if it has to (see relaunch),
// or is nil.
//
// Before again, it only looks whether a copy runs, and holds nothing: the
// new copy takes the lock while this one still waits for it to come up. If
// this one held the lock, the new one would end, and this one would go on
// where it should not be, bound to what started it.
func begin(path string, me instance.Info, again func() (bool, error)) startup {
	var s startup
	// An error here comes again from Acquire.
	if s.running, _ = instance.Running(path); s.running != nil {
		return s
	}
	if again != nil {
		if s.handedOver, s.relaunchErr = again(); s.handedOver {
			return s
		}
	}
	s.lock, s.running, s.lockErr = instance.Acquire(path, me)
	return s
}

// yield is what a copy does when another has the directory: the window of
// that one is shown if it can be, and otherwise the user is told. It returns
// the exit code of this copy, which is to end.
func yield(p paths.Paths, log *oplog.Log, running instance.Info, headless bool) int {
	what, key := "", ""
	switch {
	case headless:
		what = "already running"
	case running.Headless:
		what, key = "already running without a window", "running_headless"
	case showRunning(running):
		log.Add(oplog.KindWindow, "", map[string]any{"what": "already running; showed the running copy", "running_pid": running.PID})
		return 0
	default:
		what, key = "already running, but its window could not be shown", "running_unseen"
	}
	log.Add(oplog.KindWindow, "", map[string]any{"what": what, "running_pid": running.PID})
	fmt.Fprintf(os.Stderr, "claude-usage-visualizer: %s (process %d, %s)\n", what, running.PID, p.Base)
	if !headless && os.Getenv("CUV_HIDDEN") == "" {
		s, err := settings.Load(p.Settings())
		if err != nil {
			s = settings.Default()
		}
		str := i18n.Strings(i18n.Resolve(s.Language, preferredLanguages()))
		tell(str["window_title"], strings.NewReplacer("{pid}", strconv.Itoa(running.PID), "{path}", p.Base).Replace(str[key]))
	}
	return 1
}

// instanceName names the window copy for a directory, so that copies for
// other directories (as in testing) can run side by side.
func instanceName(base string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(base))))
	return "claude-usage-visualizer-" + hex.EncodeToString(sum[:8])
}
