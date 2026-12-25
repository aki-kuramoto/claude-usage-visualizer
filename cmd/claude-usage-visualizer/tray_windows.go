//go:build windows

package main

// The icon in the notification area, its menu and its notifications, and the
// question asked when the window is closed.

import "unsafe"

const trayID = 1

func (g *gui) trayData() NOTIFYICONDATAW {
	nid := NOTIFYICONDATAW{Wnd: g.hwnd, ID: trayID}
	nid.Size = uint32(unsafe.Sizeof(nid))
	return nid
}

// trayTip is the icon's tooltip: the window's title and, below it, the
// compact view's line.
func (g *gui) trayTip() string {
	return g.T("window_title") + "\n" + compactTitle(g.state)
}

func (g *gui) addTray() {
	if g.tray || g.hidden {
		return
	}
	g.makeTrayIcon()
	nid := g.trayData()
	nid.Flags = NIF_MESSAGE | NIF_ICON | NIF_TIP | NIF_SHOWTIP
	nid.CallbackMessage = wmTray
	nid.Icon = g.trayIcon
	copyUTF16(nid.Tip[:], g.trayTip())
	if call(procShellNotifyIconW, NIM_ADD, uintptr(unsafe.Pointer(&nid))) == 0 {
		return
	}
	nid.Version = NOTIFYICON_VERSION_4
	call(procShellNotifyIconW, NIM_SETVERSION, uintptr(unsafe.Pointer(&nid)))
	g.tray = true
}

func (g *gui) removeTray() {
	if !g.tray {
		return
	}
	nid := g.trayData()
	call(procShellNotifyIconW, NIM_DELETE, uintptr(unsafe.Pointer(&nid)))
	g.tray = false
}

// makeTrayIcon makes the icon at the size the notification area wants, with
// the badge while claude is not logged in.
func (g *gui) makeTrayIcon() {
	n := int(call(procGetSystemMetricsForDpi, SM_CXSMICON, uintptr(g.dpi)))
	if n <= 0 {
		n = 16
	}
	icon := appIcon(n, g.trayBadge)
	if g.trayIcon != 0 {
		call(procDestroyIcon, uintptr(g.trayIcon))
	}
	g.trayIcon = icon
}

// updateTray brings the tooltip up to date.
func (g *gui) updateTray() {
	if !g.tray {
		return
	}
	nid := g.trayData()
	nid.Flags = NIF_TIP | NIF_SHOWTIP
	copyUTF16(nid.Tip[:], g.trayTip())
	call(procShellNotifyIconW, NIM_MODIFY, uintptr(unsafe.Pointer(&nid)))
}

func (g *gui) updateTrayIcon() {
	if !g.tray {
		return
	}
	g.makeTrayIcon()
	nid := g.trayData()
	nid.Flags = NIF_ICON
	nid.Icon = g.trayIcon
	call(procShellNotifyIconW, NIM_MODIFY, uintptr(unsafe.Pointer(&nid)))
}

// notify shows a notification from the tray icon. Windows 10 and later show
// it as a toast.
func (g *gui) notify(title, body string) {
	if !g.tray {
		return
	}
	nid := g.trayData()
	nid.Flags = NIF_INFO
	copyUTF16(nid.InfoTitle[:], title)
	copyUTF16(nid.Info[:], body)
	nid.InfoFlags = NIIF_WARNING
	call(procShellNotifyIconW, NIM_MODIFY, uintptr(unsafe.Pointer(&nid)))
}

// trayEvent handles the tray icon's events: a click (or Enter) shows the
// window, the context menu offers the rest, and clicking the notification
// shows the window.
func (g *gui) trayEvent(event uint16) {
	switch uint32(event) {
	case NIN_SELECT, NIN_KEYSELECT, NIN_BALLOONUSERCLICK:
		g.show()
	case WM_CONTEXTMENU:
		g.trayMenu()
	}
}

func (g *gui) trayMenu() {
	m := call(procCreatePopupMenu)
	defer call(procDestroyMenu, m)
	add := func(flags uintptr, id int, s string) {
		call(procAppendMenuW, m, flags, uintptr(id), uintptr(unsafe.Pointer(utf16Ptr(s))))
	}
	add(MF_STRING|MF_DEFAULT, cmdShow, g.T("menu_show"))
	add(MF_STRING, cmdFetch, g.T("menu_fetch_now"))
	add(MF_STRING, cmdSettings, g.T("menu_settings"))
	add(MF_SEPARATOR, 0, "")
	add(MF_STRING, cmdQuit, fill(g.T("menu_quit"), "app", appName))

	var pt POINT
	call(procGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	// Without this the menu does not close when clicking elsewhere.
	call(procSetForegroundWindow, uintptr(g.hwnd))
	cmd := call(procTrackPopupMenuEx, m, TPM_RIGHTBUTTON|TPM_BOTTOMALIGN|TPM_RETURNCMD|TPM_NONOTIFY,
		uintptr(pt.X), uintptr(pt.Y), uintptr(g.hwnd), 0)
	postMessage(g.hwnd, WM_NULL, 0, 0)
	if cmd != 0 {
		g.command(int(cmd))
	}
}

// --- the question asked when the window is closed ------------------------------

type closeChoice int

const (
	closeChoiceCancel closeChoice = iota
	closeChoiceQuit
	closeChoiceClose
)

const (
	idQuit      = 1001
	idJustClose = 1002
)

// askClose asks whether to quit or only close the window, with the buttons
// the macOS window's sheet has.
func (g *gui) askClose() closeChoice {
	if !hasTaskDialog() {
		// Yes, No and Cancel stand for the three.
		r := call(procMessageBoxW, uintptr(g.hwnd),
			uintptr(unsafe.Pointer(utf16Ptr(g.T("close_alert_title")+"\n\n"+g.T("close_alert_message")+"\n"+g.T("close_alert_setting")+"\n\n"+
				g.T("close_alert_quit")+" / "+g.T("close_alert_close")+" / "+g.T("close_alert_cancel")))),
			uintptr(unsafe.Pointer(utf16Ptr(g.T("window_title")))), 0x23) // MB_YESNOCANCEL | MB_ICONQUESTION
		switch r {
		case 6: // IDYES
			return closeChoiceQuit
		case 7: // IDNO
			return closeChoiceClose
		}
		return closeChoiceCancel
	}
	// The note at the foot: the question can be turned off in the settings.
	switch taskDialog(g.hwnd, g.T("window_title"), g.T("close_alert_title"),
		g.T("close_alert_message")+"\n"+g.T("tray_hint"), g.T("close_alert_setting"), []dialogButton{
			{idQuit, g.T("close_alert_quit")}, {idJustClose, g.T("close_alert_close")}, {IDCANCEL, g.T("close_alert_cancel")},
		}, idQuit) {
	case idQuit:
		return closeChoiceQuit
	case idJustClose:
		return closeChoiceClose
	}
	return closeChoiceCancel
}
