//go:build windows

package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/instance"
)

// showRunning has the running copy show its window, and reports whether that
// copy could be asked: neither its mutex nor a message to it reaches beyond
// the login session. It may only just be starting, so this waits a little.
func showRunning(running instance.Info) bool {
	mutex, err := windows.UTF16PtrFromString(`Local\` + running.Name)
	if err != nil {
		return false
	}
	for i := 0; !isRunning(mutex); i++ {
		if i == 60 {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	// This copy may come to the front, having just been started; hand that on.
	call(procAllowSetForegroundWindow, uintptr(running.PID))
	postMessage(windows.HWND(HWND_BROADCAST), showMessageOf(running.Name), 0, 0)
	return true
}

// showMessageOf is the window message that asks the copy with that name to
// show its window.
func showMessageOf(name string) uint32 {
	return uint32(call(procRegisterWindowMessageW, uintptr(unsafe.Pointer(utf16Ptr(name+"-show")))))
}

// tell shows a message and waits until it is closed.
func tell(title, message string) {
	const iconInformation, setForeground = 0x40, 0x10000 // MB_ICONINFORMATION, MB_SETFOREGROUND
	call(procMessageBoxW, 0, uintptr(unsafe.Pointer(utf16Ptr(message))), uintptr(unsafe.Pointer(utf16Ptr(title))), iconInformation|setForeground)
}

func preferredLanguages() []string {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil {
		return nil
	}
	return langs
}
