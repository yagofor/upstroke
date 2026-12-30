package window

import (
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

// The page is one address for its whole life. These two events are not part of
// the WebView2 package that we use, so they are called by their place in
// Microsoft's interface definition (WebView2.idl), which never changes.
const (
	addNavigationStarting = 7
	addNewWindowRequested = 44
	argsURI               = 3 // the same in both events
	navigationPutCancel   = 8
	newWindowPutHandled   = 6
)

// object is a COM object: its first field is the table of its methods.
type object struct{ table *[64]uintptr }

func (o *object) set(method int) {
	_, _, _ = syscall.SyscallN(o.table[method], uintptr(unsafe.Pointer(o)), 1)
}

func (o *object) uri() string {
	var p *uint16
	if r, _, _ := syscall.SyscallN(o.table[argsURI], uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&p))); int32(r) < 0 || p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return windows.UTF16PtrToString(p)
}

// Event handlers live as long as the program, so they do not count references.
var (
	noQuery = syscall.NewCallback(func(_, _ uintptr, out *uintptr) uintptr {
		if out != nil {
			*out = 0
		}
		return 0x80004002 // E_NOINTERFACE
	})
	noCount = syscall.NewCallback(func(uintptr) uintptr { return 1 })

	onNavigation = &object{&[64]uintptr{noQuery, noCount, noCount, syscall.NewCallback(func(_, _ uintptr, args *object) uintptr {
		if !strings.HasPrefix(args.uri(), origin+"/") {
			args.set(navigationPutCancel)
		}
		return 0
	})}}
	onNewWindow = &object{&[64]uintptr{noQuery, noCount, noCount, syscall.NewCallback(func(_, _ uintptr, args *object) uintptr {
		args.set(newWindowPutHandled) // without a window: nothing opens
		return 0
	})}}
)

// stay keeps the page where it is: it can neither leave for another address nor
// open a window, whatever a link in it says.
func stay(web *edge.ICoreWebView2) error {
	page := (*object)(unsafe.Pointer(web))
	for event, handler := range map[int]*object{addNavigationStarting: onNavigation, addNewWindowRequested: onNewWindow} {
		var token int64
		if r, _, _ := syscall.SyscallN(page.table[event], uintptr(unsafe.Pointer(page)), uintptr(unsafe.Pointer(handler)), uintptr(unsafe.Pointer(&token))); int32(r) < 0 {
			return syscall.Errno(r)
		}
	}
	return nil
}
