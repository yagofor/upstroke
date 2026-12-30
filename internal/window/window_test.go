package window

import (
	"testing"

	"github.com/yagofor/upstroke/internal/settings"
)

func TestButtonKeepsItsCorner(t *testing.T) {
	fl := Rect{100, 50, 2020, 1130}
	for _, dpi := range []uint32{96, 144, 192} {
		size := scaled(32, dpi)
		for _, b := range []settings.Button{{Corner: "tl", X: 8, Y: 4}, {Corner: "tr", X: 150, Y: 4}, {Corner: "bl", X: 12, Y: 12}, {Corner: "br", X: 16, Y: 16}} {
			x, y := buttonAt(fl, b, size, dpi)
			if got := buttonFrom(fl, x, y, size, dpi); got != b {
				t.Errorf("dpi %d: %v became %v", dpi, b, got)
			}
			// The window grows: the distance to the corner stays.
			big := Rect{0, 0, 2560, 1440}
			x, y = buttonAt(big, b, size, dpi)
			if got := buttonFrom(big, x, y, size, dpi); got != b {
				t.Errorf("dpi %d, larger window: %v became %v", dpi, b, got)
			}
		}
	}
	if x, y := buttonAt(Rect{0, 0, 200, 100}, settings.Button{Corner: "tr", X: 900, Y: 900}, 32, 96); x != 0 || y != 68 {
		t.Errorf("outside a small window: %d,%d", x, y)
	}
}

func TestPanelStaysOnScreen(t *testing.T) {
	screen := Rect{0, 0, 1366, 728}
	for _, p := range []*Panel{nil, {X: -5000, Y: -5000, W: 400, H: 600}, {X: 5000, Y: 5000, W: 9000, H: 9000}, {W: 1, H: 1}} {
		r := panelAt(p, screen, screen, 120)
		if r.Left < 0 || r.Top < 0 || r.Right > screen.Right || r.Bottom > screen.Bottom || r.w() < 300 || r.h() < 400 {
			t.Errorf("%+v: %+v", p, r)
		}
	}
}

func TestButtonPicture(t *testing.T) {
	for _, l := range []Look{{}, {Hover: true}, {Mark: Asking}} {
		b := draw(48, l)
		if b[3] > 60 || b[(24*48+4)*4+3] != 255 { // see-through corner, solid plate
			t.Errorf("%+v: corner %d, middle %d", l, b[3], b[(24*48+4)*4+3])
		}
	}
}
