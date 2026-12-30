package window

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")

	pRegisterClass     = user32.NewProc("RegisterClassExW")
	pCreateWindow      = user32.NewProc("CreateWindowExW")
	pDefWindowProc     = user32.NewProc("DefWindowProcW")
	pGetMessage        = user32.NewProc("GetMessageW")
	pTranslateMessage  = user32.NewProc("TranslateMessage")
	pDispatchMessage   = user32.NewProc("DispatchMessageW")
	pPostMessage       = user32.NewProc("PostMessageW")
	pSendMessage       = user32.NewProc("SendMessageW")
	pPostQuit          = user32.NewProc("PostQuitMessage")
	pSetTimer          = user32.NewProc("SetTimer")
	pShowWindow        = user32.NewProc("ShowWindow")
	pSetWindowPos      = user32.NewProc("SetWindowPos")
	pGetWindowRect     = user32.NewProc("GetWindowRect")
	pIsWindow          = user32.NewProc("IsWindow")
	pIsWindowVisible   = user32.NewProc("IsWindowVisible")
	pIsIconic          = user32.NewProc("IsIconic")
	pGetWindow         = user32.NewProc("GetWindow")
	pGetWindowLong     = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLong     = user32.NewProc("SetWindowLongPtrW")
	pGetForeground     = user32.NewProc("GetForegroundWindow")
	pSetForeground     = user32.NewProc("SetForegroundWindow")
	pAllowForeground   = user32.NewProc("AllowSetForegroundWindow")
	pGetThreadProcess  = user32.NewProc("GetWindowThreadProcessId")
	pGetClassName      = user32.NewProc("GetClassNameW")
	pEnumWindows       = user32.NewProc("EnumWindows")
	pFindWindowEx      = user32.NewProc("FindWindowExW")
	pSetWinEventHook   = user32.NewProc("SetWinEventHook")
	pUnhookWinEvent    = user32.NewProc("UnhookWinEvent")
	pSetCapture        = user32.NewProc("SetCapture")
	pReleaseCapture    = user32.NewProc("ReleaseCapture")
	pTrackMouse        = user32.NewProc("TrackMouseEvent")
	pGetMessagePos     = user32.NewProc("GetMessagePos")
	pOpenClipboard     = user32.NewProc("OpenClipboard")
	pEmptyClipboard    = user32.NewProc("EmptyClipboard")
	pSetClipboardData  = user32.NewProc("SetClipboardData")
	pCloseClipboard    = user32.NewProc("CloseClipboard")
	pLoadCursor        = user32.NewProc("LoadCursorW")
	pLoadIcon          = user32.NewProc("LoadIconW")
	pUpdateLayered     = user32.NewProc("UpdateLayeredWindow")
	pGetDC             = user32.NewProc("GetDC")
	pReleaseDC         = user32.NewProc("ReleaseDC")
	pMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfo    = user32.NewProc("GetMonitorInfoW")

	pCreateDC      = gdi32.NewProc("CreateCompatibleDC")
	pDeleteDC      = gdi32.NewProc("DeleteDC")
	pCreateDIB     = gdi32.NewProc("CreateDIBSection")
	pSelectObject  = gdi32.NewProc("SelectObject")
	pDeleteObject  = gdi32.NewProc("DeleteObject")
	pDwmGet        = dwmapi.NewProc("DwmGetWindowAttribute")
	pDwmSet        = dwmapi.NewProc("DwmSetWindowAttribute")
	pDwmExtend     = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	pDpiForMonitor = shcore.NewProc("GetDpiForMonitor")
)

const (
	wsPopup       = 0x80000000
	wsThickFrame  = 0x00040000
	wsExTopmost   = 0x00000008
	wsExTool      = 0x00000080
	wsExApp       = 0x00040000
	wsExLayered   = 0x00080000
	wsExNoActive  = 0x08000000
	gwlExStyle    = ^uintptr(19) // -20
	swHide        = 0
	swShow        = 5
	swShowNoAct   = 8
	swpNoSize     = 0x1
	swpNoMove     = 0x2
	swpNoZOrder   = 0x4
	swpNoActivate = 0x10
	swpFrame      = 0x20

	wmDestroy       = 0x2
	wmMove          = 0x3
	wmSize          = 0x5
	wmActivate      = 0x6
	wmClose         = 0x10
	wmEraseBkgnd    = 0x14
	wmMouseActivate = 0x21
	wmGetMinMax     = 0x24
	wmNcCalcSize    = 0x83
	wmNcLButtonDown = 0xA1
	wmTimer         = 0x113
	wmMouseMove     = 0x200
	wmLButtonDown   = 0x201
	wmLButtonUp     = 0x202
	wmCaptureChange = 0x215
	wmEnterSizeMove = 0x231
	wmExitSizeMove  = 0x232
	wmMouseLeave    = 0x2A3
	wmDpiChanged    = 0x2E0
	wmApp           = 0x8000

	wmHotkey = 0x312

	msgWork   = wmApp + 1 // functions wait in the queue
	msgShow   = wmApp + 2 // another start of the app asks this one to appear
	msgQuit   = wmApp + 3 // setup or uninstall asks this one to end
	msgNotice = wmApp + 4 // something happened to our notification

	evForeground    = 0x3
	evMinimizeStart = 0x16
	evMinimizeEnd   = 0x17
	evLocation      = 0x800B
)

var (
	hwndTopmost   = ^uintptr(0) // -1
	hwndNoTopmost = ^uintptr(1) // -2
	hwndMessage   = ^uintptr(2) // -3
)

type point struct{ X, Y int32 }

type message struct {
	hwnd    uintptr
	message uint32
	wparam  uintptr
	lparam  uintptr
	time    uint32
	pt      point
	private uint32
}

type windowClass struct {
	size, style            uint32
	proc                   uintptr
	clsExtra, wndExtra     int32
	instance, icon, cursor uintptr
	background             uintptr
	menu, name             *uint16
	iconSmall              uintptr
}

func utf16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func register(name string, proc func(hwnd, msg, w, l uintptr) uintptr) {
	var inst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &inst)
	cursor, _, _ := pLoadCursor.Call(0, 32512)     // arrow
	icon, _, _ := pLoadIcon.Call(uintptr(inst), 1) // the program's own icon
	c := windowClass{style: 0, proc: syscall.NewCallback(proc), instance: uintptr(inst), cursor: cursor, icon: icon, iconSmall: icon, name: utf16(name)}
	c.size = uint32(unsafe.Sizeof(c))
	pRegisterClass.Call(uintptr(unsafe.Pointer(&c)))
}

func create(ex uint32, class, title string, style uint32, parent uintptr) (uintptr, error) {
	h, _, err := pCreateWindow.Call(uintptr(ex), uintptr(unsafe.Pointer(utf16(class))), uintptr(unsafe.Pointer(utf16(title))), uintptr(style), 0, 0, 10, 10, parent, 0, 0, 0)
	if h == 0 {
		return 0, err
	}
	return h, nil
}

func rectOf(h uintptr) Rect {
	var r Rect
	// The visible frame: GetWindowRect includes invisible borders.
	if hr, _, _ := pDwmGet.Call(h, 9, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr != 0 || r.w() == 0 {
		pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	}
	return r
}

func monitorOf(h uintptr) (work Rect, dpi uint32) {
	m, _, _ := pMonitorFromWindow.Call(h, 2) // nearest
	info := struct {
		size          uint32
		monitor, work Rect
		flags         uint32
	}{}
	info.size = uint32(unsafe.Sizeof(info))
	pGetMonitorInfo.Call(m, uintptr(unsafe.Pointer(&info)))
	var x, y uint32
	if hr, _, _ := pDpiForMonitor.Call(m, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); hr != 0 || x == 0 {
		x = 96
	}
	return info.work, x
}

func processOf(h uintptr) uint32 {
	var pid uint32
	pGetThreadProcess.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func className(h uintptr) string {
	buf := make([]uint16, 64)
	pGetClassName.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf)
}

func programOf(pid uint32) string { return strings.ToLower(filepath.Base(pathOf(pid))) }

func pathOf(pid uint32) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func truth(p *windows.LazyProc, h uintptr) bool {
	r, _, _ := p.Call(h)
	return r != 0
}

var (
	enumFound uintptr // used on the window thread only
	enumProc  = syscall.NewCallback(func(h, _ uintptr) uintptr {
		if className(h) == studioClass && truth(pIsWindowVisible, h) {
			if n := programOf(processOf(h)); n == "fl64.exe" || n == "fl.exe" {
				enumFound = h
				return 0
			}
		}
		return 1
	})
)

// studioClass is the class name of FL Studio's main window.
const studioClass = "TFruityLoopsMainForm"

func findStudio() uintptr {
	enumFound = 0
	pEnumWindows.Call(enumProc, 0)
	return enumFound
}
