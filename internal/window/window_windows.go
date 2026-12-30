// Package window is the app on the screen: a small button that stays on
// FL Studio's window, and the chat window that it opens.
//
// Nothing is injected into FL Studio. The button is a window of our own that
// follows FL Studio's main window through Windows' accessibility events.
package window

import (
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/settings"
)

// Config connects the window to the rest of the app.
type Config struct {
	Files   fs.FS // the page
	Data    string
	Preload bool // load the page at once, even if FL Studio is closed
	// Request answers one message of the page. It runs on its own goroutine.
	Request func([]byte) ([]byte, error)
	Button  func() settings.Button
	Moved   func(settings.Button) // the user dragged the button
	Studio  func(open bool)       // FL Studio opened or closed
	Fatal   func(error)           // the page component failed
}

// origin is the page's address. Nothing listens there: every request is
// answered inside this process, and all other addresses are refused.
const origin = "https://" + brand.ID + ".localhost"

const buttonSize = 32

// Window is both windows. Its exported methods may be called from anywhere.
type Window struct {
	Config
	mu    sync.Mutex
	queue []func()

	// The rest belongs to the window thread.
	host, button, panel uintptr
	page                *edge.Chromium
	web                 *edge.ICoreWebView2
	early               [][]byte // events from before the page could listen
	loaded              bool
	fl                  uintptr
	flPID               uint32
	flRect              Rect
	flHidden            bool
	hooks               []uintptr
	studioHook          uintptr
	place               *Panel
	shown, moving       bool
	shape               string // "panel", "bar" or "setup"
	hotkey              bool
	back                bool // the panel comes back when FL Studio is restored
	look                Look
	drawn               struct {
		look Look
		size int32
	}
	down, dragging bool
	grab           point
}

var current *Window // callbacks from Windows carry no pointer of ours

// Signal asks a running copy of the app to appear or to end. It returns
// false if there is none.
func Signal(quit bool) bool {
	h, _, _ := pFindWindowEx.Call(hwndMessage, 0, uintptr(unsafe.Pointer(utf16(brand.ID+"-host"))), 0)
	if h == 0 {
		return false
	}
	msg := uintptr(msgShow)
	if quit {
		msg = msgQuit
	}
	pAllowForeground.Call(uintptr(processOf(h)))
	pPostMessage.Call(h, msg, 0, 0)
	return true
}

// New prepares the windows. New and Run must be called on the same goroutine.
func New(c Config) (*Window, error) {
	runtime.LockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, syscall.Errno(1)) {
		return nil, err
	}
	w := &Window{Config: c, shape: "panel"}
	current = w
	if p := new(Panel); fsx.ReadJSON(w.placeFile(), p) == nil {
		w.place = p
	}
	register(brand.ID+"-host", w.hostProc)
	register(brand.ID+"-button", w.buttonProc)
	register(brand.ID+"-panel", w.panelProc)
	var err error
	if w.host, err = create(0, brand.ID+"-host", brand.Name, 0, hwndMessage); err != nil {
		return nil, err
	}
	if w.button, err = create(wsExLayered|wsExTool|wsExNoActive, brand.ID+"-button", brand.Name, wsPopup, 0); err != nil {
		return nil, err
	}
	if w.panel, err = create(wsExTool, brand.ID+"-panel", brand.Name, wsPopup|wsThickFrame, 0); err != nil {
		return nil, err
	}
	round, dark := uint32(2), uint32(1)
	pDwmSet.Call(w.panel, 33, uintptr(unsafe.Pointer(&round)), 4) // rounded corners (Windows 11)
	pDwmSet.Call(w.panel, 20, uintptr(unsafe.Pointer(&dark)), 4)
	margins := [4]int32{0, 0, 1, 0} // keeps the system's shadow
	pDwmExtend.Call(w.panel, uintptr(unsafe.Pointer(&margins)))
	for _, ev := range [][2]uintptr{{evForeground, evForeground}, {evMinimizeStart, evMinimizeEnd}} {
		h, _, _ := pSetWinEventHook.Call(ev[0], ev[1], 0, eventProc, 0, 0, 0)
		w.hooks = append(w.hooks, h)
	}
	return w, nil
}

func (w *Window) placeFile() string { return filepath.Join(w.Data, "window.json") }

// Run shows the button whenever FL Studio is open. It returns after Quit.
func (w *Window) Run() {
	pSetTimer.Call(w.host, 1, 1000, 0)
	w.look1s()
	if w.Preload {
		w.load()
	}
	var m message
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || int32(r) == -1 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	for _, h := range append(w.hooks, w.studioHook) {
		if h != 0 {
			pUnhookWinEvent.Call(h)
		}
	}
	w.unnotify()
	if w.page != nil {
		w.page.ShuttingDown()
	}
}

// do runs f on the window thread.
func (w *Window) do(f func()) {
	w.mu.Lock()
	w.queue = append(w.queue, f)
	w.mu.Unlock()
	pPostMessage.Call(w.host, msgWork, 0, 0)
}

func (w *Window) work() {
	w.mu.Lock()
	q := w.queue
	w.queue = nil
	w.mu.Unlock()
	for _, f := range q {
		f()
	}
}

// Send passes a message to the page.
func (w *Window) Send(b []byte) { w.do(func() { w.post(b) }) }

// Show opens the chat window and gives it the keyboard.
func (w *Window) Show() { w.do(w.show) }

// Hide closes the chat window. Work goes on.
func (w *Window) Hide() { w.do(w.hide) }

// Quit ends Run.
func (w *Window) Quit() { w.do(func() { pPostQuit.Call(0) }) }

// ButtonChanged applies new settings for the button.
func (w *Window) ButtonChanged() { w.do(w.follow) }

// SetMark changes the button's dot.
func (w *Window) SetMark(m Mark) {
	w.do(func() { w.look.Mark = m; w.paint() })
}

// Shape makes the chat window a "panel", a "bar" of one line, or the wide
// "setup" window of the first run.
func (w *Window) Shape(name string) {
	w.do(func() {
		if w.shape != name {
			w.shape = name
			w.placePanel()
		}
	})
}

// Drag lets the user move the chat window (edge "") or resize it by an edge
// such as "left" or "bottom-right". The page calls it when a press begins.
func (w *Window) Drag(edge string) {
	hit, ok := map[string]uintptr{"": 2, "left": 10, "right": 11, "top": 12, "top-left": 13, "top-right": 14,
		"bottom": 15, "bottom-left": 16, "bottom-right": 17}[edge]
	if ok {
		w.do(func() {
			pReleaseCapture.Call()
			pPostMessage.Call(w.panel, wmNcLButtonDown, hit, 0)
		})
	}
}

func (w *Window) hostProc(h, msg, wp, lp uintptr) uintptr {
	switch msg {
	case msgWork:
		w.work()
		return 0
	case msgShow:
		w.show()
		return 0
	case msgQuit:
		pPostQuit.Call(0)
		return 0
	case wmTimer:
		w.look1s()
		return 0
	case wmHotkey:
		if w.shown {
			w.hide()
		} else {
			w.show()
		}
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, msg, wp, lp)
	return r
}

var eventProc = syscall.NewCallback(func(_, event, h, object, _, _, _ uintptr) uintptr {
	w := current
	switch {
	case w == nil:
	case event == evForeground:
		w.arrange()
	case w.fl == 0:
	case h != w.fl || int32(object) != 0:
	default: // moved, resized, minimized or restored
		w.follow()
	}
	return 0
})

// look1s runs every second. It notices FL Studio opening and closing, and
// repairs the button's place if an event was missed.
func (w *Window) look1s() {
	if w.fl != 0 && truth(pIsWindow, w.fl) {
		w.follow()
		return
	}
	was := w.fl != 0
	w.fl = findStudio()
	if w.studioHook != 0 {
		pUnhookWinEvent.Call(w.studioHook)
		w.studioHook = 0
	}
	if w.fl != 0 {
		w.flPID = processOf(w.fl)
		w.studioHook, _, _ = pSetWinEventHook.Call(evLocation, evLocation, 0, eventProc, uintptr(w.flPID), 0, 0)
		w.load() // so that the first click is quick
		w.follow()
	} else if was {
		w.flPID, w.back = 0, false
		pShowWindow.Call(w.button, swHide)
		if w.shape != "setup" {
			w.hide()
		}
	}
	if was != (w.fl != 0) && w.Studio != nil {
		go w.Studio(w.fl != 0)
	}
}

// follow puts the button, and an open chat window, where they belong.
func (w *Window) follow() {
	if w.fl == 0 {
		return
	}
	if truth(pIsIconic, w.fl) || !truth(pIsWindowVisible, w.fl) {
		if !w.flHidden {
			w.flHidden = true
			pShowWindow.Call(w.button, swHide)
			if w.back = w.shown; w.shown {
				w.hide()
			}
		}
		return
	}
	r := rectOf(w.fl)
	_, dpi := monitorOf(w.fl)
	size := scaled(buttonSize, dpi)
	changed := r != w.flRect
	w.flRect = r
	if !w.dragging {
		x, y := buttonAt(r, w.Button(), size, dpi)
		if have := rectOfWindow(w.button); have.Left != x || have.Top != y || have.w() != size || w.drawn.size != size {
			w.paintAt(x, y, size)
		}
	}
	if w.shown && changed && !w.moving {
		w.placePanel()
	}
	if w.flHidden || !truth(pIsWindowVisible, w.button) {
		w.flHidden = false
		pShowWindow.Call(w.button, swShowNoAct)
		if w.back {
			w.back = false
			w.reveal(false)
		}
		w.arrange()
	}
}

func rectOfWindow(h uintptr) Rect {
	var r Rect
	pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r
}

// arrange keeps our windows above FL Studio, and below any other program
// that the user works in.
func (w *Window) arrange() {
	front, _, _ := pGetForeground.Call()
	pid := processOf(front)
	w.listen(w.fl != 0 && (pid == w.flPID || pid == windows.GetCurrentProcessId()))
	if w.fl == 0 {
		return
	}
	after := hwndTopmost
	if pid != w.flPID && pid != windows.GetCurrentProcessId() {
		after = hwndNoTopmost
		// Right above FL Studio is right below the window over it.
		over := w.fl
		for {
			over, _, _ = pGetWindow.Call(over, 3) // the next one up
			if over != w.button && over != w.panel {
				break
			}
		}
		if over != 0 {
			if ex, _, _ := pGetWindowLong.Call(over, gwlExStyle); ex&wsExTopmost == 0 {
				after = over
			}
		}
	}
	// The last one ends on top: an open chat covers the button.
	for _, h := range []uintptr{w.button, w.panel} {
		pSetWindowPos.Call(h, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}

// ---- the button

func (w *Window) buttonProc(h, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		return 3 // the click does not take the keyboard away from FL Studio
	case wmMouseMove:
		if !w.look.Hover {
			w.look.Hover = true
			t := struct {
				size, flags uint32
				hwnd        uintptr
				hover       uint32
			}{flags: 2, hwnd: h}
			t.size = uint32(unsafe.Sizeof(t))
			pTrackMouse.Call(uintptr(unsafe.Pointer(&t)))
			w.paint()
		}
		if w.down {
			p := pointer()
			r := rectOfWindow(h)
			x, y := p.X-w.grab.X, p.Y-w.grab.Y
			if !w.dragging && abs(x-r.Left)+abs(y-r.Top) > 6 {
				w.dragging = true
			}
			if w.dragging {
				x = clamp(x, w.flRect.Left, w.flRect.Right-r.w())
				y = clamp(y, w.flRect.Top, w.flRect.Bottom-r.h())
				pSetWindowPos.Call(h, 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
			}
		}
		return 0
	case wmMouseLeave:
		w.look.Hover = false
		w.paint()
		return 0
	case wmLButtonDown:
		p := pointer()
		r := rectOfWindow(h)
		w.grab = point{p.X - r.Left, p.Y - r.Top}
		w.down, w.look.Pressed = true, true
		pSetCapture.Call(h)
		w.paint()
		return 0
	case wmLButtonUp:
		down, dragged := w.down, w.dragging
		w.down, w.dragging, w.look.Pressed = false, false, false
		pReleaseCapture.Call()
		w.paint()
		switch {
		case dragged:
			r := rectOfWindow(h)
			_, dpi := monitorOf(w.fl)
			go w.Moved(buttonFrom(w.flRect, r.Left, r.Top, r.w(), dpi))
		case down && w.shown:
			w.hide()
		case down:
			w.show()
		}
		return 0
	case wmCaptureChange:
		w.down, w.dragging, w.look.Pressed = false, false, false
		return 0
	case msgNotice:
		switch lp & 0xffff {
		case 0x405: // the notification was clicked
			w.unnotify()
			w.show()
		case 0x403, 0x404: // it went away
			w.unnotify()
		}
		return 0
	case wmClose:
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, msg, wp, lp)
	return r
}

// pointer is where the mouse was when the current message was made. The mouse may
// be elsewhere by now, if the page has kept this thread busy.
func pointer() point {
	v, _, _ := pGetMessagePos.Call()
	return point{int32(int16(v)), int32(int16(v >> 16))}
}

func abs(v int32) int32 { return max(v, -v) }

func (w *Window) paint() {
	if r := rectOfWindow(w.button); w.drawn.size != 0 && w.drawn.look != w.look {
		w.paintAt(r.Left, r.Top, w.drawn.size)
	}
}

func (w *Window) paintAt(x, y, n int32) {
	w.drawn.look, w.drawn.size = w.look, n
	header := struct {
		size                   uint32
		w, h                   int32
		planes, bits           uint16
		compression, imageSize uint32
		xppm, yppm             int32
		used, important        uint32
	}{size: 40, w: n, h: -n, planes: 1, bits: 32}
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen)
	dc, _, _ := pCreateDC.Call(screen)
	defer pDeleteDC.Call(dc)
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIB.Call(dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return
	}
	defer pDeleteObject.Call(bmp)
	copy(unsafe.Slice((*byte)(bits), n*n*4), draw(int(n), w.look))
	old, _, _ := pSelectObject.Call(dc, bmp)
	defer pSelectObject.Call(dc, old)
	at, size, from := point{x, y}, point{n, n}, point{}
	blend := [4]byte{0, 0, 255, 1} // per-pixel alpha
	pUpdateLayered.Call(w.button, screen, uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&from)), 0, uintptr(unsafe.Pointer(&blend)), 2)
}

// ---- the chat window

func (w *Window) panelProc(h, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmNcCalcSize:
		if wp != 0 {
			return 0 // no system frame: the page draws everything
		}
	case wmEraseBkgnd:
		return 1
	case wmGetMinMax:
		_, dpi := monitorOf(h)
		info := *(**[5]point)(unsafe.Pointer(&lp)) // memory that Windows owns during this call
		info[3] = point{scaled(minW, dpi), scaled(minH, dpi)}
		if w.shape != "panel" { // one size only
			info[3] = point{scaled(barW, dpi), scaled(barH, dpi)}
			if w.shape == "setup" {
				info[3] = point{scaled(setupW, dpi), scaled(setupH, dpi)}
			}
			info[4] = info[3]
		}
		return 0
	case wmSize:
		if w.page != nil {
			w.page.Resize()
		}
		return 0
	case wmMove:
		if w.page != nil {
			_ = w.page.NotifyParentWindowPositionChanged()
		}
		return 0
	case wmDpiChanged:
		w.zoom()
		return 0
	case wmActivate:
		if wp&0xffff != 0 && w.web != nil {
			w.page.Focus()
		}
	case wmEnterSizeMove:
		w.moving = true
	case wmExitSizeMove:
		w.moving = false
		w.remember()
		w.zoom()
	case wmClose:
		w.hide()
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, msg, wp, lp)
	return r
}

// around is what the chat window's place is measured from.
func (w *Window) around() (around, screen Rect, dpi uint32) {
	from := w.panel
	if w.fl != 0 && !w.flHidden {
		from = w.fl
	}
	screen, dpi = monitorOf(from)
	if from == w.fl {
		return w.flRect, screen, dpi
	}
	return screen, screen, dpi
}

func (w *Window) placePanel() {
	around, screen, dpi := w.around()
	r := panelAt(w.place, around, screen, dpi)
	switch w.shape {
	case "bar":
		r = barAt(w.place, around, screen, dpi)
	case "setup":
		r = setupAt(screen, dpi)
	}
	pSetWindowPos.Call(w.panel, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.w()), uintptr(r.h()), swpNoZOrder|swpNoActivate|swpFrame)
	w.zoom()
}

func (w *Window) remember() {
	if w.shape == "setup" {
		return
	}
	around, screen, dpi := w.around()
	now := rectOfWindow(w.panel)
	r, bar := now, (*Offset)(nil)
	if w.place != nil {
		bar = w.place.Bar
	}
	if w.shape == "bar" {
		r = panelAt(w.place, around, screen, dpi)
		bar = &Offset{X: unscaled(around.Right-now.Right, dpi), Y: unscaled(now.Top-around.Top, dpi)}
	}
	w.place = &Panel{X: unscaled(r.Left-around.Left, dpi), Y: unscaled(r.Top-around.Top, dpi), W: unscaled(r.w(), dpi), H: unscaled(r.h(), dpi), Bar: bar}
	p := *w.place
	go func() { _ = fsx.WriteJSON(w.placeFile(), p) }()
}

func (w *Window) show() { w.reveal(true) }

func (w *Window) reveal(focus bool) {
	w.load()
	if !w.shown {
		ex := uintptr(wsExTool)
		if w.fl == 0 || w.flHidden || w.shape == "setup" {
			ex = wsExApp // alone it is an ordinary window with a place on the taskbar
		}
		pSetWindowLong.Call(w.panel, gwlExStyle, ex)
		w.shown = true
		w.placePanel()
		how := uintptr(swShow)
		if !focus {
			how = swShowNoAct
		}
		pShowWindow.Call(w.panel, how)
		if w.web != nil {
			_ = w.page.Show()
		}
		w.arrange()
	}
	if focus {
		pSetForeground.Call(w.panel)
		if w.web != nil {
			w.page.Focus()
		}
	}
	w.post([]byte(`{"event":"shown","data":null}`))
}

func (w *Window) hide() {
	if !w.shown {
		return
	}
	w.shown = false
	front, _, _ := pGetForeground.Call()
	pShowWindow.Call(w.panel, swHide)
	if w.web != nil {
		_ = w.page.Hide() // the browser part rests while it is not visible
	}
	if front == w.panel && w.fl != 0 && !w.flHidden {
		pSetForeground.Call(w.fl) // the keyboard goes back to FL Studio
	}
}

// zoom matches the page to the display's scale.
func (w *Window) zoom() {
	if w.web == nil {
		return
	}
	c := w.page.GetController()
	c3 := c.GetICoreWebView2Controller3()
	if c3 == nil {
		return
	}
	_, dpi := monitorOf(w.panel)
	if s, err := c3.GetRasterizationScale(); err == nil && s > 0 {
		_ = c.PutZoomFactor(float64(dpi) / 96 / s)
	}
}

// ---- the page

// load starts the page once. It is not visible yet.
func (w *Window) load() {
	if w.page != nil {
		return
	}
	c := edge.NewChromium()
	w.page = c
	c.DataPath = filepath.Join(w.Data, "webview")
	c.SetErrorCallback(w.Fatal)
	c.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny) // no camera, microphone, location…
	c.WebResourceRequestedCallback = w.serve
	c.MessageCallback = w.receive
	c.ProcessFailedCallback = func(_ *edge.ICoreWebView2, a *edge.ICoreWebView2ProcessFailedEventArgs) {
		if kind, err := a.GetProcessFailedKind(); err == nil && kind == 1 { // only the page's process ended
			c.Navigate(origin + "/")
		} else if err == nil && kind == 0 {
			w.Fatal(errors.New("the WebView2 process ended"))
		}
	}
	w.placePanel()
	c.Embed(w.panel) // runs the message loop until the page component is ready
	web, err := c.GetController().GetCoreWebView2()
	if err != nil {
		w.Fatal(err)
		return
	}
	w.web = web
	if err := stay(web); err != nil {
		w.Fatal(err)
		return
	}
	if s, err := c.GetSettings(); err == nil {
		dev := brand.Version == "0.0.0"
		_ = s.PutAreDevToolsEnabled(dev)
		_ = s.PutAreDefaultContextMenusEnabled(false)
		_ = s.PutIsStatusBarEnabled(false)
		_ = s.PutAreHostObjectsAllowed(false)
		_ = s.PutAreDefaultScriptDialogsEnabled(false)
		_ = s.PutIsBuiltInErrorPageEnabled(false)
		_ = s.PutIsZoomControlEnabled(false)
		_ = s.PutIsPinchZoomEnabled(false)
		_ = s.PutIsSwipeNavigationEnabled(false)
		_ = s.PutAreBrowserAcceleratorKeysEnabled(dev)
	}
	c.SetBackgroundColour(17, 18, 21, 255)
	c.AddWebResourceRequestedFilter("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL)
	c.Resize()
	w.zoom()
	c.Navigate(origin + "/")
	if w.shown {
		_ = c.Show()
	}
}

func (w *Window) serve(req *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
	status, reason, body, kind := 403, "Forbidden", []byte(nil), "text/plain"
	if uri, err := req.GetUri(); err == nil {
		if rest, ok := strings.CutPrefix(uri, origin+"/"); ok {
			name, _, _ := strings.Cut(rest, "?")
			if name == "" {
				name = "index.html"
			}
			status, reason = 404, "Not Found"
			if b, err := fs.ReadFile(w.Files, name); err == nil {
				status, reason, body = 200, "OK", b
				kind = MIME(name)
			}
		}
	}
	res, err := w.page.Environment().CreateWebResourceResponse(nil, status, reason,
		"Content-Type: "+kind+"\r\nX-Content-Type-Options: nosniff\r\nCache-Control: no-store\r\nContent-Security-Policy: "+Policy)
	if err != nil {
		return
	}
	defer res.Release()
	if len(body) > 0 {
		_ = res.PutByteContent(body)
	}
	_ = args.PutResponse(res)
}

func (w *Window) receive(msg string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
	if from, err := args.GetSource(); err != nil || !strings.HasPrefix(from, origin+"/") {
		return
	}
	go func() {
		answer, err := w.Request([]byte(msg))
		if err != nil {
			return
		}
		w.do(func() {
			if !w.loaded {
				w.loaded = true
				for _, b := range w.early {
					w.post(b)
				}
				w.early = nil
			}
			w.post(answer)
		})
	}()
}

func (w *Window) post(b []byte) {
	if !w.loaded || w.web == nil {
		if len(w.early) < 1000 {
			w.early = append(w.early, b)
		}
		return
	}
	_ = w.web.PostWebMessageAsString(string(b))
}
