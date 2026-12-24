package display

import (
	"strconv"
	"strings"

	"git.buetow.org/loadbars/internal/config"
	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
	"github.com/veandco/go-sdl2/sdl"
)

// netLinkBytesPerSec returns the link speed reference, 1 Gbit/s if it is not valid.
func netLinkBytesPerSec(cfg *config.Config) int64 {
	s := strings.ToLower(strings.TrimSpace(cfg.NetLink))
	switch s {
	case "gbit", "1gbit":
		return int64(constants.BytesGbit)
	case "10gbit":
		return int64(constants.Bytes10Gbit)
	case "mbit", "1mbit":
		return int64(constants.BytesMbit)
	case "10mbit":
		return int64(constants.Bytes10Mbit)
	case "100mbit":
		return int64(constants.Bytes100Mbit)
	case "":
		return int64(constants.BytesGbit)
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		return n * int64(constants.BytesMbit)
	}
	return int64(constants.BytesGbit)
}

// netRate is the throughput between the last two samples of a host in bytes/sec.
type netRate struct{ rx, tx float64 }

// perSecond returns the rate of a cumulative counter that grew by delta within dt
// seconds. A counter that went backwards (reboot, device replaced) counts as idle.
func perSecond(delta int64, dt float64) float64 {
	return max(float64(delta), 0) / dt
}

// updateNetRate computes the rate over all interfaces except lo when the collector has
// delivered a new sample. Samples arrive only every few seconds; in between, the last
// rate stays valid. Deltas are taken per interface, so that one which appears or
// disappears (containers, VPNs) does not distort the sum. If all of them have been
// replaced, the sum is zero: keeping the last rate would show the traffic of removed
// interfaces as that of the new ones, and dropping it would freeze the bar.
func updateNetRate(cur map[string]stats.NetStamp, key string, state *runState) {
	prev, hasPrev := state.prevNet[key]
	var rate netRate
	for iface, c := range cur {
		if iface == "lo" {
			continue
		}
		p, ok := prev[iface]
		if ok && c.Stamp <= p.Stamp {
			return // still the same sample
		}
		if ok {
			dt := c.Stamp - p.Stamp
			rate.rx += perSecond(c.B-p.B, dt)
			rate.tx += perSecond(c.Tb-p.Tb, dt)
		}
	}
	if hasPrev { // the first sample has nothing to compare with
		state.netRates[key] = rate
	}
	state.prevNet[key] = cur
}

// hasNonLoIface reports whether there is an interface other than lo.
func hasNonLoIface(net map[string]stats.NetStamp) bool {
	_, hasLo := net["lo"]
	return len(net) > 1 || len(net) == 1 && !hasLo
}

// drawNetBar draws RX (left half, from the top) and TX (right half, from the bottom)
// as a share of the link speed, gliding toward the current rate with every frame.
func drawNetBar(p *painter, h *stats.HostStats, cfg *config.Config, state *runState, key string, factor float64, r sdl.Rect) {
	if !hasNonLoIface(h.Net) {
		if h.Net == nil {
			p.background(constants.Black, r) // no data yet
		} else {
			p.background(constants.Red, r)
		}
		return
	}
	p.background(constants.Black, r)
	updateNetRate(h.Net, key, state)

	smoothed := state.smoothedNet[key]
	if smoothed == nil {
		smoothed = &struct{ rxPct, txPct float64 }{}
		state.smoothedNet[key] = smoothed
	}
	if rate, ok := state.netRates[key]; ok {
		linkBps := float64(netLinkBytesPerSec(cfg))
		smoothed.rxPct += (100*rate.rx/linkBps - smoothed.rxPct) * factor
		smoothed.txPct += (100*rate.tx/linkBps - smoothed.txPct) * factor
	}

	halfW := r.W / 2 // the right half gets the extra pixel of an odd width
	pxPerPct := float64(r.H) / 100.0
	// RX and TX never overlap, so each may use the full bar height; 100%
	// utilisation of the link reference = full height.
	rxH := int32(min(smoothed.rxPct, 100) * pxPerPct)
	p.fill(constants.LightGreen, r.X, r.Y, halfW, rxH)
	txH := int32(min(smoothed.txPct, 100) * pxPerPct)
	p.fill(constants.LightGreen, r.X+halfW, r.Y+r.H-txH, r.W-halfW, txH)
}
