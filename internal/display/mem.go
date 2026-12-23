package display

import (
	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
	"github.com/veandco/go-sdl2/sdl"
)

// usedPct returns how much of total is not free, in percent (0 without a total).
func usedPct(total, free int64) float64 {
	if total <= 0 {
		return 0
	}
	return min(max(100-100*float64(free)/float64(total), 0), 100)
}

// drawMemBarSmoothed draws RAM (left half) and swap (right half) from the bottom up.
func drawMemBarSmoothed(p *painter, h *stats.HostStats, smoothed *struct{ ramUsed, swapUsed float64 }, factor float64, r sdl.Rect) {
	p.background(constants.Black, r)
	if h.Mem == nil {
		return
	}
	smoothed.ramUsed += (usedPct(h.Mem["MemTotal"], h.Mem["MemFree"]) - smoothed.ramUsed) * factor
	smoothed.swapUsed += (usedPct(h.Mem["SwapTotal"], h.Mem["SwapFree"]) - smoothed.swapUsed) * factor

	halfW := r.W / 2 // the right half gets the extra pixel of an odd width
	pxPerPct := float64(r.H) / 100.0
	ramH := int32(smoothed.ramUsed * pxPerPct)
	p.fill(constants.DarkGrey, r.X, r.Y+r.H-ramH, halfW, ramH)
	swapH := int32(smoothed.swapUsed * pxPerPct)
	p.fill(constants.Grey, r.X+halfW, r.Y+r.H-swapH, r.W-halfW, swapH)
}
