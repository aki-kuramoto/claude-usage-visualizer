//go:build darwin

package main

// Starting again through LaunchServices when another program ran the
// program in the bundle directly.
//
// Opened from the Finder, the Dock, a login item or the open command, the
// application is started by launchd through LaunchServices: its parent is
// launchd, its environment the session's, and it is responsible for itself.
// Run directly instead (an agent or a script running
// .../Contents/MacOS/claude-usage-visualizer), it is a child of that
// program: it may be ended along with it, it has that program's environment,
// and macOS may treat what it asks for (notifications, for one) as asked by
// that program. So such a copy asks LaunchServices to open the application,
// as the open command does, and ends once the new copy has finished
// launching.

/*
#include <stdlib.h>

int cuvOpenApp(const char *path, const char **args, int nargs, char **err);
*/
import "C"

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
)

// relaunch has LaunchServices open the application again, with args, when
// this copy is the program of an application bundle that something other
// than launchd started. It reports true once the new copy has finished
// launching, after which this copy should end; false when this copy should
// go on: because there is no need, or, with an error, because it could not
// be done.
func relaunch(_ paths.Paths, args []string) (bool, error) {
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return false, err
	}
	bundle, ok := bundleOf(exe)
	if !needsRelaunch(ok, os.Getppid(), os.Getenv) {
		return false, nil
	}
	cpath := C.CString(bundle)
	defer C.free(unsafe.Pointer(cpath))
	cargs := make([]*C.char, len(args)+1) // never empty, for &cargs[0]
	for i, a := range args {
		cargs[i] = C.CString(a)
		defer C.free(unsafe.Pointer(cargs[i]))
	}
	// LaunchServices hands this copy's environment on to the new one; an
	// app opened from the Finder gets only what launchd sets. This copy
	// ends either way once it is handed over.
	os.Clearenv()
	var cerr *C.char
	if C.cuvOpenApp(cpath, &cargs[0], C.int(len(args)), &cerr) != 0 {
		return true, nil
	}
	defer C.free(unsafe.Pointer(cerr))
	return false, errors.New(C.GoString(cerr))
}

// bundleOf reports the application bundle whose program exe is.
func bundleOf(exe string) (string, bool) {
	macOS := filepath.Dir(exe)
	contents := filepath.Dir(macOS)
	bundle := filepath.Dir(contents)
	if filepath.Base(macOS) != "MacOS" || filepath.Base(contents) != "Contents" || !strings.HasSuffix(bundle, ".app") {
		return "", false
	}
	return bundle, true
}

// needsRelaunch decides from where the program is (inBundle), who started
// it (ppid) and the environment whether to start it again. Outside a bundle
// (go run, a build of one's own) nothing is gained; with CUV_HIDDEN or
// CUV_SNAPSHOT_DIR a script looks at the drawing and wants to keep hold of
// the process.
func needsRelaunch(inBundle bool, ppid int, getenv func(string) string) bool {
	if !inBundle || ppid == 1 {
		return false
	}
	return getenv("CUV_HIDDEN") == "" && getenv("CUV_SNAPSHOT_DIR") == ""
}
