//go:build windows

package graphwin

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

// Supported reports whether the WebView2 window exists on this OS.
const Supported = true

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	pRegisterClassEx = user32.NewProc("RegisterClassExW")
	pCreateWindowEx  = user32.NewProc("CreateWindowExW")
	pDefWindowProc   = user32.NewProc("DefWindowProcW")
	pGetMessage      = user32.NewProc("GetMessageW")
	pTranslateMsg    = user32.NewProc("TranslateMessage")
	pDispatchMsg     = user32.NewProc("DispatchMessageW")
	pPostQuitMessage = user32.NewProc("PostQuitMessage")
	pPostMessage     = user32.NewProc("PostMessageW")
	pDestroyWindow   = user32.NewProc("DestroyWindow")
	pShowWindow      = user32.NewProc("ShowWindow")
	pFindWindow      = user32.NewProc("FindWindowW")
	pSetForeground   = user32.NewProc("SetForegroundWindow")
	pIsIconic        = user32.NewProc("IsIconic")
	pLoadImage       = user32.NewProc("LoadImageW")
	pLoadCursor      = user32.NewProc("LoadCursorW")
	pGetDpiForSystem = user32.NewProc("GetDpiForSystem")
)

const (
	wmDestroy          = 0x0002
	wmMove             = 0x0003
	wmSize             = 0x0005
	wmClose            = 0x0010
	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000
	swShow             = 5
	swRestore          = 9
	imageIcon          = 1
	lrDefaultSize      = 0x0040
	lrShared           = 0x8000
	idcArrow           = 32512
	colorWindow        = 5
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
	Private uint32
}

func className(id string) string { return "latency-tray-graph-" + id }

// Focus brings an existing graph window for id to the front.
func Focus(id string) bool {
	cls, _ := windows.UTF16PtrFromString(className(id))
	hwnd, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(cls)), 0)
	if hwnd == 0 {
		return false
	}
	if iconic, _, _ := pIsIconic.Call(hwnd); iconic != 0 {
		pShowWindow.Call(hwnd, swRestore)
	}
	pSetForeground.Call(hwnd)
	return true
}

// The one webview of this process, used by wndProc.
var chromium *edge.Chromium

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmSize:
		if chromium != nil {
			chromium.Resize()
		}
		return 0
	case wmMove:
		if chromium != nil {
			_ = chromium.NotifyParentWindowPositionChanged()
		}
		return 0
	case wmClose:
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

// Run is the child process: read the page URL from stdin, show it in a
// WebView2 window, and exit when the window closes or stdin closes. It
// returns ExitFallback when WebView2 cannot be used.
func Run(id, dataDir string, stdin io.Reader, logf func(string, ...any)) int {
	runtime.LockOSThread() // the window and its message loop stay on one thread

	in := bufio.NewReader(stdin)
	page, err := readPageURL(in)
	if err != nil {
		logf("graph window: %v", err)
		return 2
	}

	// Only the installed Evergreen runtime is used; it is found by reading
	// its registry keys and loaded from Program Files with LoadLibrary.
	version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil || version == "" {
		logf("graph window: WebView2 runtime not found (%v)", err)
		return ExitFallback
	}

	hinst, err := hInstance()
	if err != nil {
		return ExitFallback
	}
	cls, _ := windows.UTF16PtrFromString(className(id))
	title, _ := windows.UTF16PtrFromString("latency-tray")
	appIcon, _ := windows.UTF16PtrFromString("APP") // go-winres icon name
	icon, _, _ := pLoadImage.Call(uintptr(hinst), uintptr(unsafe.Pointer(appIcon)), imageIcon, 0, 0, lrDefaultSize|lrShared)
	cursor, _, _ := pLoadCursor.Call(0, idcArrow)
	wc := wndClassEx{
		WndProc:    windows.NewCallback(wndProc),
		Instance:   hinst,
		Icon:       windows.Handle(icon),
		IconSm:     windows.Handle(icon),
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(colorWindow + 1),
		ClassName:  cls,
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		logf("graph window: RegisterClassEx: %v", err)
		return ExitFallback
	}

	dpi := uintptr(96)
	if pGetDpiForSystem.Find() == nil {
		if d, _, _ := pGetDpiForSystem.Call(); d != 0 {
			dpi = d
		}
	}
	hwnd, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow, cwUseDefault, cwUseDefault, 1280*dpi/96, 960*dpi/96, 0, 0, uintptr(hinst), 0)
	if hwnd == 0 {
		logf("graph window: CreateWindowEx: %v", err)
		return ExitFallback
	}

	// Close the window when the tray closes our stdin (quit or crash).
	go func() {
		_, _ = io.Copy(io.Discard, in)
		pPostMessage.Call(hwnd, wmClose, 0, 0)
	}()

	c := edge.NewChromium()
	c.DataPath = filepath.Join(dataDir, "WebView2")
	c.AdditionalBrowserArgs = []string{
		"--disable-features=msSmartScreenProtection",
		"--disable-background-networking",
	}
	// The library exits the process after any WebView2 error; make that
	// exit code tell the tray to use the browser instead.
	c.SetErrorCallback(func(err error) {
		logf("graph window: WebView2 error: %v", err)
		os.Exit(ExitFallback)
	})
	chromium = c
	pShowWindow.Call(hwnd, swShow)
	if !c.Embed(hwnd) || c.GetController() == nil {
		logf("graph window: WebView2 did not start")
		return ExitFallback
	}
	if s, err := c.GetSettings(); err == nil {
		_ = s.PutAreDevToolsEnabled(false)
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutIsStatusBarEnabled(false)
		_ = s.PutAreHostObjectsAllowed(false)
	}
	_ = c.PutIsGeneralAutofillEnabled(false)
	_ = c.PutIsPasswordAutosaveEnabled(false)
	c.Resize()
	c.Navigate(page)
	logf("graph window opened (WebView2 %s)", version)

	var m winMsg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
	c.ShuttingDown()
	return 0
}

func hInstance() (windows.Handle, error) {
	var h windows.Handle
	err := windows.GetModuleHandleEx(0, nil, &h)
	return h, err
}
