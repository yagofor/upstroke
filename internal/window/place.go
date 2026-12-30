package window

import "github.com/yagofor/upstroke/internal/settings"

// Rect is a rectangle on the screen, in pixels.
type Rect struct{ Left, Top, Right, Bottom int32 }

func (r Rect) w() int32 { return r.Right - r.Left }
func (r Rect) h() int32 { return r.Bottom - r.Top }

func scaled(v int, dpi uint32) int32 { return int32(v * int(dpi) / 96) }
func unscaled(v int32, dpi uint32) int {
	return int(v) * 96 / int(dpi)
}

// buttonAt is where the button's top left goes on the studio window.
func buttonAt(fl Rect, b settings.Button, size int32, dpi uint32) (x, y int32) {
	dx, dy := scaled(b.X, dpi), scaled(b.Y, dpi)
	x, y = fl.Left+dx, fl.Top+dy
	if b.Corner == "tr" || b.Corner == "br" {
		x = fl.Right - dx - size
	}
	if b.Corner == "bl" || b.Corner == "br" {
		y = fl.Bottom - dy - size
	}
	// A small studio window must not push the button outside.
	return clamp(x, fl.Left, fl.Right-size), clamp(y, fl.Top, fl.Bottom-size)
}

// buttonFrom turns a place that the user dragged the button to into a corner
// and a distance.
func buttonFrom(fl Rect, x, y, size int32, dpi uint32) settings.Button {
	x, y = clamp(x, fl.Left, fl.Right-size), clamp(y, fl.Top, fl.Bottom-size)
	b := settings.Button{Corner: "tl", X: unscaled(x-fl.Left, dpi), Y: unscaled(y-fl.Top, dpi)}
	right, bottom := x+size/2 > (fl.Left+fl.Right)/2, y+size/2 > (fl.Top+fl.Bottom)/2
	if right {
		b.X = unscaled(fl.Right-size-x, dpi)
	}
	if bottom {
		b.Y = unscaled(fl.Bottom-size-y, dpi)
	}
	b.Corner = map[[2]bool]string{{false, false}: "tl", {true, false}: "tr", {false, true}: "bl", {true, true}: "br"}[[2]bool{right, bottom}]
	return b
}

// Panel is the chat window's size and its place relative to the studio
// window, in units of 1/96 inch. It is kept between starts.
type Panel struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
	// Bar is where the one-line form was dragged to: the distance of its top
	// right corner from the studio window's.
	Bar *Offset `json:"bar,omitempty"`
}

// Offset is a distance in units of 1/96 inch.
type Offset struct {
	X int `json:"x"`
	Y int `json:"y"`
}

const (
	minW, minH         = 360, 440
	defaultW, defaultH = 440, 800
	gap                = 12
	barW, barH         = 388, 40
	setupW, setupH     = 640, 460
)

// barAt is the place of the one-line form: in FL Studio's title bar, left of
// the button, unless the user has moved it.
func barAt(p *Panel, around, screen Rect, dpi uint32) Rect {
	at := Offset{112, 7}
	if p != nil && p.Bar != nil {
		at = *p.Bar
	}
	w, h := scaled(barW, dpi), scaled(barH, dpi)
	x := clamp(around.Right-scaled(at.X, dpi)-w, screen.Left, screen.Right-w)
	y := clamp(around.Top+scaled(at.Y, dpi), screen.Top, screen.Bottom-h)
	return Rect{x, y, x + w, y + h}
}

// setupAt centers the first-run window on the screen.
func setupAt(screen Rect, dpi uint32) Rect {
	w, h := min(scaled(setupW, dpi), screen.w()), min(scaled(setupH, dpi), screen.h())
	x, y := (screen.Left+screen.Right-w)/2, (screen.Top+screen.Bottom-h)/2
	return Rect{x, y, x + w, y + h}
}

// panelAt decides the chat window's rectangle. around is the studio window,
// or the screen when it is closed; screen is the usable part of the monitor.
func panelAt(p *Panel, around, screen Rect, dpi uint32) Rect {
	var r Rect
	if p != nil {
		w, h := scaled(max(p.W, minW), dpi), scaled(max(p.H, minH), dpi)
		r.Left, r.Top = around.Left+scaled(p.X, dpi), around.Top+scaled(p.Y, dpi)
		r.Right, r.Bottom = r.Left+w, r.Top+h
	} else { // the right side, clear of the studio's top bars
		w, h := scaled(defaultW, dpi), scaled(defaultH, dpi)
		r.Right, r.Bottom = around.Right-scaled(gap, dpi), around.Bottom-scaled(gap, dpi)
		r.Left, r.Top = r.Right-w, r.Bottom-h
	}
	w, h := min(r.w(), screen.w()), min(r.h(), screen.h())
	r.Left, r.Top = clamp(r.Left, screen.Left, screen.Right-w), clamp(r.Top, screen.Top, screen.Bottom-h)
	r.Right, r.Bottom = r.Left+w, r.Top+h
	return r
}

func clamp(v, lo, hi int32) int32 { return max(lo, min(v, hi)) }
