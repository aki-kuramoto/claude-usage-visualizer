//go:build windows

package main

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	tdfAllowDialogCancellation  = 0x0008
	tdfPositionRelativeToWindow = 0x1000
	tdWarningIcon               = 0xFFFF // MAKEINTRESOURCE(-1)
	tdInformationIcon           = 0xFFFD // MAKEINTRESOURCE(-3)
)

type dialogButton struct {
	id   int32
	text string
}

// hasTaskDialog is false without version 6 of the common controls (a build
// without the manifest).
func hasTaskDialog() bool { return procTaskDialogIndirect.Find() == nil }

// taskDialog asks a question with buttons of its own and returns the ID of
// the one pressed, IDCANCEL when it was closed otherwise. usual is the button
// that Enter presses; footer, a note at the foot, may be empty.
func taskDialog(parent windows.HWND, caption, title, message, footer string, buttons []dialogButton, usual int32) int32 {
	// TASKDIALOGCONFIG and TASKDIALOG_BUTTON are packed to one byte, so
	// they are written field by field. keep keeps the strings alive.
	var keep []*uint16
	str := func(s string) uintptr {
		if s == "" {
			return 0
		}
		p := utf16Ptr(s)
		keep = append(keep, p)
		return uintptr(unsafe.Pointer(p))
	}
	var list taskDialogBytes
	for _, b := range buttons {
		list.u32(uint32(b.id))
		list.ptr(str(b.text))
	}
	var footerIcon uintptr
	if footer != "" {
		footerIcon = tdInformationIcon
	}
	var c taskDialogBytes
	c.u32(0) // cbSize, filled in below
	c.ptr(uintptr(parent))
	c.ptr(0) // hInstance
	c.u32(tdfAllowDialogCancellation | tdfPositionRelativeToWindow)
	c.u32(0) // dwCommonButtons
	c.ptr(str(caption))
	c.ptr(tdWarningIcon)
	c.ptr(str(title))
	c.ptr(str(message))
	c.u32(uint32(len(buttons)))
	c.ptr(uintptr(unsafe.Pointer(&list.b[0])))
	c.u32(uint32(usual)) // nDefaultButton
	c.u32(0)             // cRadioButtons
	c.ptr(0)             // pRadioButtons
	c.u32(0)             // nDefaultRadioButton
	c.ptr(0)             // pszVerificationText
	c.ptr(0)             // pszExpandedInformation
	c.ptr(0)             // pszExpandedControlText
	c.ptr(0)             // pszCollapsedControlText
	c.ptr(footerIcon)    // hFooterIcon
	c.ptr(str(footer))   // pszFooter
	c.ptr(0)             // pfCallback
	c.ptr(0)             // lpCallbackData
	c.u32(0)             // cxWidth
	size := uint32(len(c.b))
	c.b[0], c.b[1], c.b[2], c.b[3] = byte(size), byte(size>>8), byte(size>>16), byte(size>>24)

	var pressed int32
	hr := call(procTaskDialogIndirect, uintptr(unsafe.Pointer(&c.b[0])), uintptr(unsafe.Pointer(&pressed)), 0, 0)
	runtime.KeepAlive(list)
	runtime.KeepAlive(keep)
	if hr != 0 {
		return IDCANCEL
	}
	return pressed
}

// taskDialogBytes builds a structure packed to one byte.
type taskDialogBytes struct{ b []byte }

func (t *taskDialogBytes) u32(v uint32) {
	t.b = append(t.b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func (t *taskDialogBytes) ptr(v uintptr) {
	for i := 0; i < int(unsafe.Sizeof(v)); i++ {
		t.b = append(t.b, byte(v>>(8*i)))
	}
}
