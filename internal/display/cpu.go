package display

import (
	"cmp"
	"slices"

	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
	"github.com/veandco/go-sdl2/sdl"
)

func peakPctForBar(state *runState, key string, cpuAvg int, s *[10]float64) float64 {
	if !state.extended || s == nil {
		return 0
	}
	userSys := (*s)[0] + (*s)[1]
	hist := append(state.peakHistory[key], userSys)
	if drop := len(hist) - max(cpuAvg, 1); drop > 0 {
		hist = append(hist[:0], hist[drop:]...) // move in place to keep the capacity
	}
	state.peakHistory[key] = hist
	var max float64
	for _, v := range hist {
		if v > max {
			max = v
		}
	}
	return max
}

// sortedCPUNames returns the CPUs to display: the aggregate "cpu" first, followed in
// core mode by the cores in numeric order.
func sortedCPUNames(cpu map[string]stats.CPULine, cpuMode int) []string {
	if cpuMode == constants.CPUModeOff {
		return nil
	}
	var names []string
	for name := range cpu {
		if name == "cpu" || cpuMode == constants.CPUModeCores {
			names = append(names, name)
		}
	}
	// All names are "cpu" plus a number, so shorter ones come first (cpu2 < cpu10).
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
	})
	return names
}

// cpuBarTargetPcts returns the 10 segment percentages (system, user, nice, idle, iowait, irq, softirq,
// guest, steal, guest nice) from cur/prev delta. The kernel counts guest time as user and guest
// nice time as nice too, so it is subtracted there.
func cpuBarTargetPcts(cur, prev stats.CPULine) (out [10]float64, ok bool) {
	totalCur := cur.Total()
	totalPrev := prev.Total()
	if totalPrev == 0 || totalCur <= totalPrev {
		return out, false
	}
	scale := float64(totalCur-totalPrev) / 100.0
	if scale <= 0 {
		return out, false
	}
	out[0] = float64(cur.System-prev.System) / scale
	out[1] = float64((cur.User-cur.Guest)-(prev.User-prev.Guest)) / scale
	out[2] = float64((cur.Nice-cur.GuestNice)-(prev.Nice-prev.GuestNice)) / scale
	out[3] = float64(cur.Idle-prev.Idle) / scale
	out[4] = float64(cur.Iowait-prev.Iowait) / scale
	out[5] = float64(cur.IRQ-prev.IRQ) / scale
	out[6] = float64(cur.SoftIRQ-prev.SoftIRQ) / scale
	out[7] = float64(cur.Guest-prev.Guest) / scale
	out[8] = float64(cur.Steal-prev.Steal) / scale
	out[9] = float64(cur.GuestNice-prev.GuestNice) / scale
	for i := range out {
		if out[i] < 0 {
			out[i] = 0
		}
		if out[i] > 100 {
			out[i] = 100
		}
	}
	return out, true
}

func normalizePcts(s *[10]float64) {
	var sum float64
	for i := 0; i < 10; i++ {
		sum += (*s)[i]
	}
	if sum <= 0 {
		return
	}
	for i := 0; i < 10; i++ {
		(*s)[i] = (*s)[i] * 100 / sum
	}
}

// cpuSegments lists the segments of a CPU bar from the bottom up: the index in the
// percentages and the color. Idle is not drawn; it only takes up space.
var cpuSegments = [...]struct {
	idx   int
	color constants.RGB
}{
	{0, constants.Blue},      // system
	{1, constants.Yellow},    // user
	{2, constants.Green},     // nice
	{9, constants.LimeGreen}, // guest nice
	{cpuIdle, constants.Black},
	{4, constants.Purple}, // iowait
	{5, constants.White},  // IRQ
	{6, constants.White},  // soft IRQ
	{7, constants.Red},    // guest
	{8, constants.Red},    // steal
}

// cpuIdle is the index of the idle percentage.
const cpuIdle = 3

func drawCPUBarFromPcts(p *painter, s *[10]float64, r sdl.Rect, extended bool, peakPct float64) {
	p.background(constants.Black, r)
	pxPerPct := float64(r.H) / 100.0
	curY := r.Y + r.H
	for _, seg := range cpuSegments {
		pct := s[seg.idx]
		if pct <= 0 {
			continue
		}
		h := max(int32(pct*pxPerPct), 1)
		curY -= h
		if seg.idx != cpuIdle {
			p.fill(seg.color, r.X, curY, r.W, h)
		}
	}
	if !extended || peakPct <= 0 {
		return
	}
	peakY := r.Y + r.H - int32(peakPct*pxPerPct)
	peakY = min(max(peakY, r.Y), r.Y+r.H-1)
	color := constants.Yellow
	if peakPct > constants.UserOrangeThreshold {
		color = constants.Orange
	} else if peakPct > constants.UserYellowThreshold {
		color = constants.Yellow0
	}
	p.fill(color, r.X, peakY, r.W, 1)
}
