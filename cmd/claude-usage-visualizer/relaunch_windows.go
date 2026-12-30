//go:build windows

package main

// Starting again outside the job of whatever started this copy.
//
// Windows can end a whole job at once: an application that keeps the
// programs started in it in a job (a terminal, an editor, an agent) takes
// them all along when it closes or is updated. This application is meant to
// stay in the notification area long after that, and being ended that way
// leaves no trace: no window message, no crash report.
//
// So a copy started in someone else's job asks the shell (Explorer) to start
// the program, as if it had been double-clicked there, and ends once the new
// copy is up. The request goes through the shell's own automation interface
// (IShellDispatch2::ShellExecute), the documented way to have Explorer start
// something; the new copy is then Explorer's child, outside the job, with
// Explorer's environment, as any program started from the desktop.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
)

var (
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	oleaut32 = windows.NewLazySystemDLL("oleaut32.dll")

	procIsProcessInJob           = kernel32.NewProc("IsProcessInJob")
	procGetShellWindow           = user32.NewProc("GetShellWindow")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procCoCreateInstance         = ole32.NewProc("CoCreateInstance")
	procSysAllocString           = oleaut32.NewProc("SysAllocString")
	procSysFreeString            = oleaut32.NewProc("SysFreeString")
	procGetConsoleWindow         = kernel32.NewProc("GetConsoleWindow")
)

// relaunch starts this program again from the shell, with args, when this
// copy runs in someone else's job (see leaveJob).
func relaunch(p paths.Paths, args []string) (bool, error) {
	return leaveJob(instanceName(p.Base), args)
}

// relaunchWait is how long the new copy has to come up.
var relaunchWait = 10 * time.Second

// leaveJob has the shell start this program again, with args and in the
// same directory, when this copy runs in a job and was not started by the
// shell; it reports true once the new copy is up (it has created the mutex
// named instance, which every window copy does), after which this copy
// should end. It reports false when this copy should go on: because there is
// no need, or, with an error, because it could not be done.
//
// Being in a job is not by itself a reason: what Explorer starts may be in
// one too, which does no harm. So a copy that Explorer started stays. The
// caller also marks the new copy in args, so that it never starts yet
// another.
func leaveJob(instance string, args []string) (bool, error) {
	// These are for looking at the drawing from a script, which wants to
	// keep hold of the process.
	if os.Getenv("CUV_HIDDEN") != "" || os.Getenv("CUV_SNAPSHOT_DIR") != "" {
		return false, nil
	}
	var in int32
	if call(procIsProcessInJob, uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&in))) == 0 || in == 0 {
		return false, nil
	}
	var shell uint32
	if w := windows.HWND(call(procGetShellWindow)); w != 0 {
		windows.GetWindowThreadProcessId(w, &shell)
	}
	if shell == 0 {
		return false, errors.New("no shell to start it from")
	}
	if os.Getppid() == int(shell) {
		return false, nil
	}
	// The shell of another user (as with "run as") would start the
	// program as that user.
	if same, err := sameUser(shell); err != nil || !same {
		if err == nil {
			err = errors.New("the shell runs as another user")
		}
		return false, err
	}
	name, err := windows.UTF16PtrFromString(`Local\` + instance)
	if err != nil {
		return false, err
	}
	if isRunning(name) {
		return false, nil // a copy runs already; this one shows it and ends
	}
	if err := shellExecuteSelf(shell, args); err != nil {
		return false, err
	}
	for end := time.Now().Add(relaunchWait); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if isRunning(name) {
			return true, nil
		}
	}
	// Should the new copy come up later after all, it finds this one
	// running, shows it and ends.
	return false, fmt.Errorf("the copy the shell was asked to start did not come up within %s", relaunchWait)
}

// isRunning reports whether the mutex a window copy holds exists.
func isRunning(name *uint16) bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

// sameUser reports whether the process pid runs as the same user as this
// one.
func sameUser(pid uint32) (bool, error) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(process)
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

// COM: the methods used, by their place in their interface's vtable, and
// the constants they take.
const (
	mQueryInterface   = 0  // IUnknown::QueryInterface
	mRelease          = 2  // IUnknown::Release
	mFindWindowSW     = 15 // IShellWindows::FindWindowSW
	mQueryService     = 3  // IServiceProvider::QueryService
	mQueryActiveView  = 15 // IShellBrowser::QueryActiveShellView
	mGetItemObject    = 15 // IShellView::GetItemObject
	mGetApplication   = 7  // IShellFolderViewDual::get_Application
	mShellExecute     = 31 // IShellDispatch2::ShellExecute
	swcDesktop        = 8  // SWC_DESKTOP
	swfoNeedDispatch  = 1  // SWFO_NEEDDISPATCH
	svgioBackground   = 0  // SVGIO_BACKGROUND
	clsctxLocalServer = 4  // CLSCTX_LOCAL_SERVER
	coinitApartment   = 2  // COINIT_APARTMENTTHREADED
	vtBSTR            = 8  // VT_BSTR
	vtI4              = 3  // VT_I4
	rpcEChangedMode   = 0x80010106
	swShowNormal      = 1
	swHide            = 0
)

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString(s)
	if err != nil {
		panic(err)
	}
	return g
}

var (
	clsidShellWindows      = guid("{9BA05972-F6A8-11CF-A442-00A0C90A8F39}")
	iidShellWindows        = guid("{85CB6900-4D95-11CF-960C-0080C7F4EE85}")
	iidServiceProvider     = guid("{6D5140C1-7436-11CE-8034-00AA006009FA}")
	sidTopLevelBrowser     = guid("{4C96BE40-915C-11CF-99D3-00AA004AE837}")
	iidShellBrowser        = guid("{000214E2-0000-0000-C000-000000000046}")
	iidDispatch            = guid("{00020400-0000-0000-C000-000000000046}")
	iidShellFolderViewDual = guid("{E7A1AF80-4D96-11CF-960C-0080C7F4EE85}")
	iidShellDispatch2      = guid("{A4C6892C-3BA9-11D2-9DEA-00C04FB16162}")
)

// comCall calls the method at the given place in the vtable of the COM
// object obj, which is Windows' memory. Pointers among args are converted
// right in its argument lists, as for call.
//
//go:uintptrescapes
func comCall(obj unsafe.Pointer, method int, args ...uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	fn := *(*uintptr)(unsafe.Add(vtbl, method*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func release(obj unsafe.Pointer) {
	if obj != nil {
		comCall(obj, mRelease)
	}
}

// variant is a VARIANT holding a BSTR or a 32-bit integer: 16 bytes on a
// 32-bit system, 24 on a 64-bit one, the value at offset 8 on both.
type variant struct {
	vt  uint16
	_   [3]uint16
	val uintptr
	_   uintptr
}

// bstr makes a BSTR of s; free it with SysFreeString.
func bstr(s string) (uintptr, error) {
	u, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0, err
	}
	b := call(procSysAllocString, uintptr(unsafe.Pointer(u)))
	if b == 0 {
		return 0, errors.New("SysAllocString failed")
	}
	return b, nil
}

func hresult(what string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s: %w", what, syscall.Errno(hr))
	}
	return nil
}

// shellExecuteSelf asks the shell to start this program with args, in the
// same directory. The steps are those of the shell's
// documented automation: the desktop's window (IShellWindows), its browser
// (IShellBrowser), its view (IShellView), the view's automation object
// (IShellFolderViewDual), and from that the shell's (IShellDispatch2).
func shellExecuteSelf(shell uint32, cmdArgs []string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE (1): already initialized on this thread, which is fine and
	// is undone the same way. RPC_E_CHANGED_MODE: initialized otherwise,
	// which also works for this, but is not to be undone here.
	switch err := windows.CoInitializeEx(0, coinitApartment); {
	case err == nil || errors.Is(err, syscall.Errno(1)):
		defer windows.CoUninitialize()
	case errors.Is(err, syscall.Errno(rpcEChangedMode)):
	default:
		return fmt.Errorf("CoInitializeEx: %w", err)
	}

	var shellWindows unsafe.Pointer
	if err := hresult("CoCreateInstance(ShellWindows)", call(procCoCreateInstance,
		uintptr(unsafe.Pointer(&clsidShellWindows)), 0, clsctxLocalServer,
		uintptr(unsafe.Pointer(&iidShellWindows)), uintptr(unsafe.Pointer(&shellWindows)))); err != nil {
		return err
	}
	defer release(shellWindows)

	var loc, root variant // empty: the desktop has no location
	var hwnd int32
	var desktop unsafe.Pointer
	if err := hresult("FindWindowSW", comCall(shellWindows, mFindWindowSW,
		uintptr(unsafe.Pointer(&loc)), uintptr(unsafe.Pointer(&root)), swcDesktop,
		uintptr(unsafe.Pointer(&hwnd)), swfoNeedDispatch, uintptr(unsafe.Pointer(&desktop)))); err != nil {
		return err
	}
	if desktop == nil {
		return errors.New("FindWindowSW: no desktop")
	}
	defer release(desktop)

	var provider, browser, view, viewDisp, folderView, appDisp, dispatch2 unsafe.Pointer
	defer func() {
		for _, o := range []unsafe.Pointer{dispatch2, appDisp, folderView, viewDisp, view, browser, provider} {
			release(o)
		}
	}()
	if err := hresult("QueryInterface(IServiceProvider)", comCall(desktop, mQueryInterface,
		uintptr(unsafe.Pointer(&iidServiceProvider)), uintptr(unsafe.Pointer(&provider)))); err != nil {
		return err
	}
	if err := hresult("QueryService(IShellBrowser)", comCall(provider, mQueryService,
		uintptr(unsafe.Pointer(&sidTopLevelBrowser)), uintptr(unsafe.Pointer(&iidShellBrowser)), uintptr(unsafe.Pointer(&browser)))); err != nil {
		return err
	}
	if err := hresult("QueryActiveShellView", comCall(browser, mQueryActiveView, uintptr(unsafe.Pointer(&view)))); err != nil {
		return err
	}
	if err := hresult("GetItemObject", comCall(view, mGetItemObject, svgioBackground,
		uintptr(unsafe.Pointer(&iidDispatch)), uintptr(unsafe.Pointer(&viewDisp)))); err != nil {
		return err
	}
	if err := hresult("QueryInterface(IShellFolderViewDual)", comCall(viewDisp, mQueryInterface,
		uintptr(unsafe.Pointer(&iidShellFolderViewDual)), uintptr(unsafe.Pointer(&folderView)))); err != nil {
		return err
	}
	if err := hresult("get_Application", comCall(folderView, mGetApplication, uintptr(unsafe.Pointer(&appDisp)))); err != nil {
		return err
	}
	if err := hresult("QueryInterface(IShellDispatch2)", comCall(appDisp, mQueryInterface,
		uintptr(unsafe.Pointer(&iidShellDispatch2)), uintptr(unsafe.Pointer(&dispatch2)))); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		wd = filepath.Dir(exe)
	}
	var strs []uintptr
	defer func() {
		for _, s := range strs {
			call(procSysFreeString, s)
		}
	}()
	str := func(s string) (variant, error) {
		b, err := bstr(s)
		if err != nil {
			return variant{}, err
		}
		strs = append(strs, b)
		return variant{vt: vtBSTR, val: b}, nil
	}
	file, err := bstr(exe)
	if err != nil {
		return err
	}
	strs = append(strs, file)
	args, err := str(windows.ComposeCommandLine(cmdArgs))
	if err != nil {
		return err
	}
	dir, err := str(wd)
	if err != nil {
		return err
	}
	verb, err := str("open")
	if err != nil {
		return err
	}
	// A build that is a console program (go run, the tests) would get a
	// console window of its own; the installed GUI program has none.
	show := variant{vt: vtI4, val: swShowNormal}
	if call(procGetConsoleWindow) != 0 {
		show.val = swHide
	}
	// The shell may bring the new copy to the front.
	call(procAllowSetForegroundWindow, uintptr(shell))

	// The VARIANTs go by value: on 386 as four words each; on amd64 and
	// arm64, larger than 8 (16) bytes, as a pointer to a copy.
	var hr uintptr
	if runtime.GOARCH == "386" {
		hr = comCall(dispatch2, mShellExecute, file,
			uintptr(args.vt), 0, args.val, 0,
			uintptr(dir.vt), 0, dir.val, 0,
			uintptr(verb.vt), 0, verb.val, 0,
			uintptr(show.vt), 0, show.val, 0)
	} else {
		argsCopy, dirCopy, verbCopy, showCopy := args, dir, verb, show
		hr = comCall(dispatch2, mShellExecute, file,
			uintptr(unsafe.Pointer(&argsCopy)), uintptr(unsafe.Pointer(&dirCopy)),
			uintptr(unsafe.Pointer(&verbCopy)), uintptr(unsafe.Pointer(&showCopy)))
	}
	return hresult("ShellExecute", hr)
}
