//go:build windows

package main

// A web view: a page shown by WebView2, the browser engine (Edge's) that
// comes with Windows. Only what reset_windows.go needs is here, called
// through the COM interfaces directly.
//
// WebView2Loader.dll, which finds the engine, is not part of Windows. The
// installer (tools/local-install) puts it next to the program; without it
// there is no web view. Everything here runs on the window thread, which
// WebView2 also calls back on.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const webViewLoaderName = "WebView2Loader.dll"

// The methods used, by their place in their interface's vtable (WebView2.h),
// and the IDs of the interfaces implemented here.
const (
	mAddRef                 = 1  // IUnknown::AddRef
	mCreateController       = 3  // ICoreWebView2Environment::CreateCoreWebView2Controller
	mPutIsVisible           = 4  // ICoreWebView2Controller::put_IsVisible
	mPutBounds              = 6  // ICoreWebView2Controller::put_Bounds
	mMoveFocus              = 12 // ICoreWebView2Controller::MoveFocus
	mNotifyPositionChanged  = 23 // ICoreWebView2Controller::NotifyParentWindowPositionChanged
	mControllerClose        = 24 // ICoreWebView2Controller::Close
	mGetCoreWebView2        = 25 // ICoreWebView2Controller::get_CoreWebView2
	mGetSource              = 4  // ICoreWebView2::get_Source
	mNavigate               = 5  // ICoreWebView2::Navigate
	mAddContentLoading      = 9  // ICoreWebView2::add_ContentLoading
	mAddSourceChanged       = 11 // ICoreWebView2::add_SourceChanged
	mAddNavigationCompleted = 15 // ICoreWebView2::add_NavigationCompleted
	mAddProcessFailed       = 25 // ICoreWebView2::add_ProcessFailed
	mCallDevToolsProtocol   = 36 // ICoreWebView2::CallDevToolsProtocolMethod
	mStop                   = 43 // ICoreWebView2::Stop
	mGetIsSuccess           = 3  // ICoreWebView2NavigationCompletedEventArgs::get_IsSuccess
	mGetWebErrorStatus      = 4  // ICoreWebView2NavigationCompletedEventArgs::get_WebErrorStatus
	mGetProcessFailedKind   = 3  // ICoreWebView2ProcessFailedEventArgs::get_ProcessFailedKind

	// COREWEBVIEW2_PROCESS_FAILED_KIND: the others recover by themselves.
	browserProcessExited = 0
	renderProcessExited  = 1

	eNoInterface = 0x80004002
)

var (
	iidUnknown             = guid("{00000000-0000-0000-C000-000000000046}")
	iidEnvironmentCreated  = guid("{4E8A3389-C9D8-4BD2-B6B5-124FEE6CC14D}")
	iidControllerCreated   = guid("{6C4819F3-C9B7-4260-8127-C9F5BDE7F68C}")
	iidDevToolsCompleted   = guid("{5C4889F0-5EF6-4C5A-952C-D8F1B92D0574}")
	iidNavigationCompleted = guid("{D33A35BF-1C49-4F98-93AB-006E0533FE1C}")
	iidContentLoading      = guid("{364471E7-F2BE-4910-BDBA-D72077D51C4B}")
	iidSourceChanged       = guid("{3C067F9F-5388-4772-8B48-79F7EF1AB37C}")
	iidProcessFailed       = guid("{79E0AEA4-990B-42D9-AA1D-0FCC2E5BC7F1}")

	procCoTaskMemFree = ole32.NewProc("CoTaskMemFree")
)

// winMemory is the memory Windows gave the address of; it is not Go's.
func winMemory(address uintptr) unsafe.Pointer {
	return unsafe.Add(unsafe.Pointer(nil), address)
}

// takeString returns the string at s, which Windows allocated for the
// caller, and frees it.
func takeString(s unsafe.Pointer) string {
	if s == nil {
		return ""
	}
	defer call(procCoTaskMemFree, uintptr(s))
	return windows.UTF16PtrToString((*uint16)(s))
}

// --- objects WebView2 calls back ----------------------------------------------

// comHandler is a COM object with one method, Invoke, as WebView2 takes for
// everything it reports. All of its Invokes have two parameters.
type comHandler struct {
	vtbl   *[4]uintptr // has to be first: this is what makes it a COM object
	iid    windows.GUID
	refs   int32
	invoke func(a, b uintptr)
}

var (
	comHandlerVtbl [4]uintptr
	comHandlerOnce sync.Once
	// comHandlers has the handlers WebView2 holds a reference to, by their
	// address, which also keeps them from being freed. Go does not move
	// what is on the heap.
	comHandlersMu sync.Mutex
	comHandlers   = map[uintptr]*comHandler{}
)

func (h *comHandler) address() uintptr { return uintptr(unsafe.Pointer(h)) }

// newHandler makes a handler with one reference, the caller's, to be given
// back with done.
func newHandler(iid windows.GUID, invoke func(a, b uintptr)) *comHandler {
	comHandlerOnce.Do(func() {
		comHandlerVtbl = [4]uintptr{
			syscall.NewCallback(handlerQueryInterface),
			syscall.NewCallback(func(this uintptr) uintptr { return handlerCount(this, 1) }),
			syscall.NewCallback(func(this uintptr) uintptr { return handlerCount(this, -1) }),
			syscall.NewCallback(handlerInvoke),
		}
	})
	h := &comHandler{vtbl: &comHandlerVtbl, iid: iid, refs: 1, invoke: invoke}
	comHandlersMu.Lock()
	comHandlers[h.address()] = h
	comHandlersMu.Unlock()
	return h
}

func (h *comHandler) done() { handlerCount(h.address(), -1) }

func handlerAt(this uintptr) *comHandler {
	comHandlersMu.Lock()
	defer comHandlersMu.Unlock()
	return comHandlers[this]
}

func handlerCount(this uintptr, by int32) uintptr {
	comHandlersMu.Lock()
	defer comHandlersMu.Unlock()
	h := comHandlers[this]
	if h == nil {
		return 0
	}
	h.refs += by
	if h.refs <= 0 {
		delete(comHandlers, this)
	}
	return uintptr(h.refs)
}

func handlerQueryInterface(this, iid, out uintptr) uintptr {
	h := handlerAt(this)
	want := *(*windows.GUID)(winMemory(iid))
	if h == nil || (want != iidUnknown && want != h.iid) {
		*(*uintptr)(winMemory(out)) = 0
		return eNoInterface
	}
	handlerCount(this, 1)
	*(*uintptr)(winMemory(out)) = this
	return 0
}

func handlerInvoke(this, a, b uintptr) uintptr {
	if h := handlerAt(this); h != nil {
		h.invoke(a, b)
	}
	return 0
}

// --- the loader ---------------------------------------------------------------

// webViewLoaderDir is where the loader is: next to the program, and nowhere
// else, so that no other DLL of that name is taken.
var webViewLoaderDir = func() (string, error) {
	exe, err := os.Executable()
	return filepath.Dir(exe), err
}

var webViewLoader windows.Handle

func webViewProc(name string) (uintptr, error) {
	if webViewLoader == 0 {
		dir, err := webViewLoaderDir()
		if err != nil {
			return 0, err
		}
		h, err := windows.LoadLibraryEx(filepath.Join(dir, webViewLoaderName), 0,
			windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", webViewLoaderName, err)
		}
		webViewLoader = h
	}
	return windows.GetProcAddress(webViewLoader, name)
}

// webViewVersion returns the version of the WebView2 runtime, or an error
// when there can be no web view.
func webViewVersion() (string, error) {
	fn, err := webViewProc("GetAvailableCoreWebView2BrowserVersionString")
	if err != nil {
		return "", err
	}
	var s unsafe.Pointer
	if err := hresult("looking for the WebView2 runtime", procCall(fn, 0, uintptr(unsafe.Pointer(&s)))); err != nil {
		return "", err
	}
	v := takeString(s)
	if v == "" {
		return "", errors.New("there is no WebView2 runtime")
	}
	return v, nil
}

// procCall is call for a function known by its address.
//
//go:uintptrescapes
func procCall(fn uintptr, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(fn, args...)
	return r
}

// --- the web view ---------------------------------------------------------------

// webView is a page in a window. It takes a while to come up: until then
// what is asked of it is remembered (navigate, setBounds) or fails
// (evaluate).
type webView struct {
	hwnd                  windows.HWND
	env, controller, core unsafe.Pointer
	closed                bool

	wanted string // the address to go to once it is up
	bounds RECT

	// committed is whether the page last navigated to has begun to arrive;
	// before that, the one before is still there.
	committed bool

	onSource     func()                       // the address changed
	onLoadFailed func(status int32)           // a COREWEBVIEW2_WEB_ERROR_STATUS
	onBroken     func(what string, err error) // it is of no use any more
}

// start brings the web view up in hwnd, keeping its cookies and the like in
// dataDir. The functions have to be set before. A failure is reported to
// onBroken, now or later.
func (w *webView) start(dataDir string) {
	fn, err := webViewProc("CreateCoreWebView2EnvironmentWithOptions")
	if err != nil {
		w.onBroken("loading the WebView2 loader", err)
		return
	}
	h := newHandler(iidEnvironmentCreated, func(hr, env uintptr) {
		if w.closed {
			return
		}
		if err := hresult("starting WebView2", hr); err != nil || env == 0 {
			w.onBroken("starting WebView2", err)
			return
		}
		w.env = winMemory(env)
		comCall(w.env, mAddRef)
		w.makeController()
	})
	defer h.done()
	hr := procCall(fn, 0, uintptr(unsafe.Pointer(utf16Ptr(dataDir))), 0, uintptr(unsafe.Pointer(h)))
	if err := hresult("starting WebView2", hr); err != nil {
		w.onBroken("starting WebView2", err)
	}
}

func (w *webView) makeController() {
	h := newHandler(iidControllerCreated, func(hr, controller uintptr) {
		if controller != 0 && w.closed {
			comCall(winMemory(controller), mControllerClose)
			return
		}
		if w.closed {
			return
		}
		if err := hresult("making the web view", hr); err != nil || controller == 0 {
			w.onBroken("making the web view", err)
			return
		}
		w.controller = winMemory(controller)
		comCall(w.controller, mAddRef)
		if err := hresult("getting the web view", comCall(w.controller, mGetCoreWebView2, uintptr(unsafe.Pointer(&w.core)))); err != nil || w.core == nil {
			w.onBroken("getting the web view", err)
			return
		}
		w.listen()
		// Also while the window is hidden: looking for a reset happens out
		// of sight, and the page has to run for that.
		comCall(w.controller, mPutIsVisible, 1)
		w.setBounds(w.bounds)
		if w.wanted != "" {
			w.navigate(w.wanted)
		}
	})
	defer h.done()
	hr := comCall(w.env, mCreateController, uintptr(w.hwnd), uintptr(unsafe.Pointer(h)))
	if err := hresult("making the web view", hr); err != nil {
		w.onBroken("making the web view", err)
	}
}

func (w *webView) listen() {
	on := func(add int, iid windows.GUID, f func(args unsafe.Pointer)) {
		h := newHandler(iid, func(_, args uintptr) {
			if !w.closed {
				f(winMemory(args))
			}
		})
		defer h.done()
		var token int64
		comCall(w.core, add, uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&token)))
	}
	on(mAddContentLoading, iidContentLoading, func(unsafe.Pointer) { w.committed = true })
	on(mAddSourceChanged, iidSourceChanged, func(unsafe.Pointer) { w.onSource() })
	on(mAddNavigationCompleted, iidNavigationCompleted, func(args unsafe.Pointer) {
		var ok, status int32
		comCall(args, mGetIsSuccess, uintptr(unsafe.Pointer(&ok)))
		comCall(args, mGetWebErrorStatus, uintptr(unsafe.Pointer(&status)))
		// 1 to 13 are failures to get a page at all, from a bad certificate
		// to an unknown host. A page that came with an HTTP error has 0,
		// and a navigation replaced by another one 14.
		if ok == 0 && status >= 1 && status <= 13 {
			w.onLoadFailed(status)
		}
	})
	on(mAddProcessFailed, iidProcessFailed, func(args unsafe.Pointer) {
		var kind int32
		comCall(args, mGetProcessFailedKind, uintptr(unsafe.Pointer(&kind)))
		if kind == browserProcessExited || kind == renderProcessExited {
			w.onBroken("showing the page", fmt.Errorf("a WebView2 process ended (kind %d)", kind))
		}
	})
}

// close ends the web view, and with it the processes of the engine.
func (w *webView) close() {
	if w.closed {
		return
	}
	w.closed = true
	if w.controller != nil {
		comCall(w.controller, mControllerClose)
	}
	release(w.core)
	release(w.controller)
	release(w.env)
	w.core, w.controller, w.env = nil, nil, nil
}

func (w *webView) navigate(url string) {
	w.wanted, w.committed = url, false
	if w.core == nil {
		return
	}
	comCall(w.core, mStop)
	if err := hresult("opening the page", comCall(w.core, mNavigate, uintptr(unsafe.Pointer(utf16Ptr(url))))); err != nil {
		w.onBroken("opening the page", err)
	}
}

// source is the address of the page shown.
func (w *webView) source() string {
	if w.core == nil {
		return ""
	}
	var s unsafe.Pointer
	comCall(w.core, mGetSource, uintptr(unsafe.Pointer(&s)))
	return takeString(s)
}

func (w *webView) setBounds(r RECT) {
	w.bounds = r
	if w.controller == nil {
		return
	}
	// A RECT goes by value: on 386 as its four words, on arm64 in two
	// registers, on amd64 as a pointer to a copy.
	switch runtime.GOARCH {
	case "386":
		comCall(w.controller, mPutBounds, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
	case "arm64":
		pair := func(a, b int32) uintptr { return uintptr(uint64(uint32(a)) | uint64(uint32(b))<<32) }
		comCall(w.controller, mPutBounds, pair(r.Left, r.Top), pair(r.Right, r.Bottom))
	default:
		comCall(w.controller, mPutBounds, uintptr(unsafe.Pointer(&r)))
	}
}

func (w *webView) focus() {
	if w.controller != nil {
		comCall(w.controller, mMoveFocus, 0) // COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC
	}
}

// moved tells the web view that its window moved, which its menus and
// drop-down lists need to know.
func (w *webView) moved() {
	if w.controller != nil {
		comCall(w.controller, mNotifyPositionChanged)
	}
}

// devTools calls a method of the DevTools protocol and hands its result,
// JSON, to then.
func (w *webView) devTools(method string, params map[string]any, then func(result []byte, err error)) {
	if w.core == nil {
		then(nil, errors.New("the web view is not up"))
		return
	}
	data, err := json.Marshal(params)
	if err != nil {
		then(nil, err)
		return
	}
	h := newHandler(iidDevToolsCompleted, func(hr, result uintptr) {
		if w.closed {
			return
		}
		if err := hresult(method, hr); err != nil {
			then(nil, err)
			return
		}
		then([]byte(windows.UTF16PtrToString((*uint16)(winMemory(result)))), nil)
	})
	defer h.done()
	hr := comCall(w.core, mCallDevToolsProtocol, uintptr(unsafe.Pointer(utf16Ptr(method))),
		uintptr(unsafe.Pointer(utf16Ptr(string(data)))), uintptr(unsafe.Pointer(h)))
	if err := hresult(method, hr); err != nil {
		then(nil, err)
	}
}

// evaluate runs an expression in the page and hands the string it gives to
// then. It runs in a world of its own, which the page's scripts cannot
// reach; ExecuteScript has no such thing, the DevTools protocol does.
func (w *webView) evaluate(expression string, then func(value string, err error)) {
	w.devTools("Page.getFrameTree", map[string]any{}, func(r []byte, err error) {
		var tree struct {
			FrameTree struct {
				Frame struct {
					ID string `json:"id"`
				} `json:"frame"`
			} `json:"frameTree"`
		}
		if err == nil {
			err = json.Unmarshal(r, &tree)
		}
		if err != nil {
			then("", err)
			return
		}
		w.devTools("Page.createIsolatedWorld", map[string]any{
			"frameId": tree.FrameTree.Frame.ID, "worldName": appName,
		}, func(r []byte, err error) {
			var world struct {
				ID int64 `json:"executionContextId"`
			}
			if err == nil {
				err = json.Unmarshal(r, &world)
			}
			if err != nil {
				then("", err)
				return
			}
			w.devTools("Runtime.evaluate", map[string]any{
				"expression": expression, "contextId": world.ID, "returnByValue": true,
			}, func(r []byte, err error) {
				var out struct {
					Result struct {
						Value any `json:"value"`
					} `json:"result"`
					Exception *struct {
						Text string `json:"text"`
					} `json:"exceptionDetails"`
				}
				if err == nil {
					err = json.Unmarshal(r, &out)
				}
				if err == nil && out.Exception != nil {
					err = errors.New(out.Exception.Text)
				}
				value, _ := out.Result.Value.(string)
				then(value, err)
			})
		})
	})
}
