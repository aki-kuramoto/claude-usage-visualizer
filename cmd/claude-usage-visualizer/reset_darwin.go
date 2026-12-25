//go:build darwin

package main

/*
#cgo LDFLAGS: -framework WebKit
#include <stdlib.h>
*/
import "C"

import _ "embed"

// resetPageScript finds and presses the buttons on claude.ai's usage page.
//
//go:embed reset_page.js
var resetPageScript string

// goResetScript returns reset_page.js for the page. The caller frees the
// result.
//
//export goResetScript
func goResetScript() *C.char { return C.CString(resetPageScript) }

//export goNoteReset
func goNoteReset(what *C.char) { controller.NoteReset(C.GoString(what), nil) }
