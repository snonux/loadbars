package display

import (
	"git.buetow.org/loadbars/internal/constants"
	"github.com/veandco/go-sdl2/sdl"
)

// painter draws filled rectangles. It skips the calls into SDL that have no effect,
// and can invert all colors, which is how the hovered host is highlighted. (An SDL
// blend mode could invert too, but the software renderer does not support that.)
type painter struct {
	renderer *sdl.Renderer
	invert   bool
	color    constants.RGB
	colorSet bool
	rect     sdl.Rect // reused, as a rect passed to SDL would be allocated each time
}

// fill draws a w×h rectangle at (x, y).
func (p *painter) fill(c constants.RGB, x, y, w, h int32) {
	if w <= 0 || h <= 0 {
		return
	}
	if p.invert {
		c = constants.RGB{R: 255 - c.R, G: 255 - c.G, B: 255 - c.B}
	}
	if !p.colorSet || c != p.color {
		p.renderer.SetDrawColor(c.R, c.G, c.B, 255)
		p.color, p.colorSet = c, true
	}
	p.rect = sdl.Rect{X: x, Y: y, W: w, H: h}
	p.renderer.FillRect(&p.rect)
}

// background prepares the area of a bar. The window has been cleared to black
// already, so there is only something to draw for other colors.
func (p *painter) background(c constants.RGB, r sdl.Rect) {
	if c != constants.Black || p.invert {
		p.fill(c, r.X, r.Y, r.W, r.H)
	}
}
