package window

import (
	"image"
	"math"
)

// Look is what the button on FL Studio shows.
type Look struct {
	Hover, Pressed bool
	Mark           Mark
}

// Mark is the small dot on the button.
type Mark int

const (
	NoMark Mark = iota
	Working
	Asking // a change waits for the user's answer
)

type rgb struct{ r, g, b float64 }

// Colours of the button. The design decides these; nothing else depends on them.
var (
	plate      = rgb{27, 28, 31}
	plateHover = rgb{44, 46, 51}
	glyph      = rgb{244, 244, 242}
	accent     = rgb{143, 180, 255}
	working    = rgb{255, 210, 74}
	asking     = rgb{255, 107, 87}
)

// draw paints the button as premultiplied BGRA, n by n pixels. It is drawn
// from shapes, so it is sharp at every display scale.
func draw(n int, l Look) []byte {
	out := make([]byte, n*n*4)
	bg := plate
	if l.Hover || l.Pressed {
		bg = plateHover
	}
	s := float64(n)
	for y := range n {
		for x := range n {
			// Work in units of the button's size, from -0.5 to 0.5.
			px, py := (float64(x)+0.5)/s-0.5, (float64(y)+0.5)/s-0.5
			c, a := bg, cover(box(px, py, 0.5, 0.21), s)
			mix := func(d float64, col rgb) {
				t := cover(d, s)
				c = rgb{c.r + (col.r-c.r)*t, c.g + (col.g-c.g)*t, c.b + (col.b-c.b)*t}
			}
			cup, stroke := logo(px, py)
			mix(cup, glyph)
			mix(stroke, accent)
			if l.Mark != NoMark {
				d := math.Hypot(px-0.31, py-0.31)
				mix(d-0.17, bg)
				col := working
				if l.Mark == Asking {
					col = asking
				}
				mix(d-0.11, col)
			}
			i := (y*n + x) * 4
			out[i], out[i+1], out[i+2], out[i+3] = byte(c.b*a+0.5), byte(c.g*a+0.5), byte(c.r*a+0.5), byte(a*255+0.5)
		}
	}
	return out
}

// cover turns a distance to a shape's edge into how much of the pixel it fills.
func cover(d, scale float64) float64 { return math.Max(0, math.Min(1, 0.5-d*scale)) }

func box(x, y, half, radius float64) float64 {
	qx, qy := math.Abs(x)-half+radius, math.Abs(y)-half+radius
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - radius
}

// logo returns the distances to the two parts of the logo: a cup, and the
// raised stroke beside it. It is drawn on a grid of 24, on a button of 33.
func logo(x, y float64) (cup, stroke float64) {
	const button, half = 33, 1.8
	u, v := x*button+12, y*button+12
	if v < 15.2 {
		top := math.Min(0, v-11.5)
		cup = math.Min(math.Hypot(u-4, top), math.Hypot(u-13.6, top))
	} else {
		cup = math.Abs(math.Hypot(u-8.8, v-15.2) - 4.8)
	}
	stroke = math.Hypot(u-20, v-math.Max(4.2, math.Min(11.2, v)))
	return (cup - half) / button, (stroke - half) / button
}

// Icon is the same picture for the program file, n by n pixels.
func Icon(n int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, n, n)) // premultiplied, like draw
	for i, b := 0, draw(n, Look{}); i < len(b); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = b[i+2], b[i+1], b[i], b[i+3]
	}
	return img
}
