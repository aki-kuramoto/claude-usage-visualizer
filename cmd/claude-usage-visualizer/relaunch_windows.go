//go:build windows

package main

// Starting again outside the job of whatever started this copy.
//
// Windows can end a whole job at once: an application that keeps the
// programs started in it in a job (a terminal, an editor, an agent) takes
// them all along when it closes or is updated. This application is meant to
// stay in the notification area long after that, and being ended that way
// leaves no trace: no window message, no crash report.

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procIsProcessInJob           = kernel32.NewProc("IsProcessInJob")
	procGetShellWindow           = user32.NewProc("GetShellWindow")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
)

// relaunchedEnv marks the copy started by leaveJob, so that it never starts
// another one, whatever it finds.
const relaunchedEnv = "CUV_RELAUNCHED"

// leaveJob starts this program again as a child of the shell (Explorer), as
// if it had been double-clicked there, when it runs in someone else's job.
// It returns the new process's id, after which this copy should end, or 0
// when this copy should go on: because there is no need, or, with an error,
// because it could not be done.
//
// Being in a job is not by itself a reason: what Explorer starts may be in
// one too, which does no harm. So a copy that Explorer started stays.
func leaveJob() (uint32, error) {
	if os.Getenv(relaunchedEnv) != "" {
		os.Unsetenv(relaunchedEnv) // not for what this copy starts
		return 0, nil
	}
	// These are for looking at the drawing from a script, which wants to
	// keep hold of the process.
	if os.Getenv("CUV_HIDDEN") != "" || os.Getenv("CUV_SNAPSHOT_DIR") != "" {
		return 0, nil
	}
	var in int32
	if call(procIsProcessInJob, uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&in))) == 0 || in == 0 {
		return 0, nil
	}
	var shell uint32
	if w := windows.HWND(call(procGetShellWindow)); w != 0 {
		windows.GetWindowThreadProcessId(w, &shell)
	}
	if shell == 0 {
		return 0, errors.New("no shell to start it from")
	}
	if os.Getppid() == int(shell) {
		return 0, nil
	}
	pid, err := startUnder(shell)
	if err != nil {
		return 0, err
	}
	return pid, nil
}

// startUnder starts this program again, with the same arguments, directory
// and environment, as a child of the given process. A child belongs to its
// parent's job, not to that of the process that asked for it.
func startUnder(parentID uint32) (uint32, error) {
	parent, err := windows.OpenProcess(windows.PROCESS_CREATE_PROCESS|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, parentID)
	if err != nil {
		return 0, fmt.Errorf("opening the shell's process: %w", err)
	}
	defer windows.CloseHandle(parent)
	// The child also runs as its parent's user. Started as another user
	// (runas), this copy must stay that user's.
	if same, err := sameUser(parent); err != nil {
		return 0, fmt.Errorf("the shell's user: %w", err)
	} else if !same {
		return 0, errors.New("the shell is another user's")
	}

	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return 0, err
	}
	cmdLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, os.Args[1:]...)))
	if err != nil {
		return 0, err
	}
	// Given explicitly, since a child otherwise gets its parent's.
	var dir *uint16
	if wd, err := os.Getwd(); err == nil {
		dir, _ = windows.UTF16PtrFromString(wd)
	}
	var env []uint16
	for _, kv := range append(os.Environ(), relaunchedEnv+"=1") {
		if u, err := windows.UTF16FromString(kv); err == nil {
			env = append(env, u...) // with its NUL
		}
	}
	env = append(env, 0)

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return 0, err
	}
	defer attrs.Delete()
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PARENT_PROCESS, unsafe.Pointer(&parent), unsafe.Sizeof(parent)); err != nil {
		return 0, err
	}
	si := &windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(*si))
	// CREATE_NO_WINDOW is for a build that is a console program (go run, the
	// tests): such a child of the shell, which has no console, otherwise
	// fails to start. It changes nothing for the GUI program installed.
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(app, cmdLine, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_NO_WINDOW,
		&env[0], dir, &si.StartupInfo, &pi); err != nil {
		return 0, fmt.Errorf("starting it from the shell: %w", err)
	}
	windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	// The right to come to the front goes to the new copy.
	call(procAllowSetForegroundWindow, uintptr(pi.ProcessId))
	// Should it fail right away, better to run on in the job than not at
	// all. Ending with 0 is no failure: a copy was running already.
	if r, _ := windows.WaitForSingleObject(pi.Process, 1000); r == windows.WAIT_OBJECT_0 {
		var code uint32
		if err := windows.GetExitCodeProcess(pi.Process, &code); err == nil && code != 0 {
			return 0, fmt.Errorf("started from the shell, it ended at once with %#x", code)
		}
	}
	return pi.ProcessId, nil
}

// sameUser reports whether process runs as this process's user.
func sameUser(process windows.Handle) (bool, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return false, err
	}
	defer token.Close()
	theirs, err := token.GetTokenUser()
	if err != nil {
		return false, err
	}
	ours, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	return theirs.User.Sid.Equals(ours.User.Sid), nil
}
