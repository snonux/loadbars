package display

import (
	"git.buetow.org/loadbars/internal/config"
	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
	"github.com/veandco/go-sdl2/sdl"
)

// barKind identifies what type of data a bar represents.
type barKind int

const (
	barCPU barKind = iota
	barMem
	barNet
	barLoad
	barDisk
)

// barDescriptor describes a single bar's position, host, and type.
type barDescriptor struct {
	host     string  // hostname this bar belongs to
	kind     barKind // CPU, mem, net, load, or disk
	cpuName  string  // CPU name (e.g. "cpu", "cpu0"); only set for barCPU
	diskName string  // disk device name (e.g. "sda", "all"); only set for barDisk
	key      string  // key of the bar's entries in the smoothState maps
	rect     sdl.Rect
}

// cpuKey and diskKey build the smoothState map keys of CPU and disk bars. The other
// bars exist once per host and use the host name.
func cpuKey(host, cpuName string) string   { return host + ";" + cpuName }
func diskKey(host, diskName string) string { return host + ";disk;" + diskName }

// buildBarMap produces bar descriptors with screen rectangles, in the canonical
// host/CPU/mem/net/load/disk order.
func buildBarMap(snap map[string]*stats.HostStats, cfg *config.Config, state *runState) []barDescriptor {
	numBars := countBars(snap, state.cpuMode, state.showMem, state.showNet, state.showLoad, state.diskMode)
	bars := make([]barDescriptor, 0, numBars)
	add := func(bar barDescriptor) {
		x, y, w, h := barRect(state.winW, state.winH, numBars, cfg.MaxBarsPerRow, len(bars))
		bar.rect = sdl.Rect{X: x, Y: y, W: w, H: h}
		bars = append(bars, bar)
	}
	for _, host := range sortedHosts(snap) {
		h := snap[host]
		if h == nil {
			continue
		}
		for _, name := range sortedCPUNames(h.CPU, state.cpuMode) {
			add(barDescriptor{host: host, kind: barCPU, cpuName: name, key: cpuKey(host, name)})
		}
		if state.showMem {
			add(barDescriptor{host: host, kind: barMem, key: host})
		}
		if state.showNet {
			add(barDescriptor{host: host, kind: barNet, key: host})
		}
		if state.showLoad {
			add(barDescriptor{host: host, kind: barLoad, key: host})
		}
		for _, name := range sortedDiskNames(h.Disk, state.diskMode) {
			add(barDescriptor{host: host, kind: barDisk, diskName: name, key: diskKey(host, name)})
		}
	}
	return bars
}

// layoutParams are the settings that determine which bars exist and where they are.
type layoutParams struct {
	cpuMode, diskMode          int
	showMem, showNet, showLoad bool
	winW, winH                 int32
	maxBarsPerRow              int
}

// layoutCache keeps the bars of the last frame. Hosts, CPUs and disks rarely change,
// so nearly every frame can reuse them instead of sorting all names again.
type layoutCache struct {
	params layoutParams
	hosts  map[string]hostDevices // nil until the first use
	bars   []barDescriptor
}

// hostDevices lists the devices of a host that the bars were built from.
type hostDevices struct{ cpus, disks []string }

// currentBars returns the bars for snap, rebuilding them only when they changed.
// The result is valid until the next call.
func currentBars(snap map[string]*stats.HostStats, cfg *config.Config, state *runState) []barDescriptor {
	params := layoutParams{
		cpuMode: state.cpuMode, diskMode: state.diskMode,
		showMem: state.showMem, showNet: state.showNet, showLoad: state.showLoad,
		winW: state.winW, winH: state.winH, maxBarsPerRow: cfg.MaxBarsPerRow,
	}
	c := &state.layout
	if c.hosts != nil && c.params == params && c.sameDevices(snap) {
		return c.bars
	}
	c.params = params
	c.bars = buildBarMap(snap, cfg, state)
	c.hosts = make(map[string]hostDevices, len(snap))
	for host, h := range snap {
		if h != nil {
			c.hosts[host] = hostDevices{cpus: mapKeys(h.CPU), disks: mapKeys(h.Disk)}
		}
	}
	return c.bars
}

// sameDevices reports whether snap has the same hosts, CPUs and disks as the snapshot
// the cached bars were built from.
func (c *layoutCache) sameDevices(snap map[string]*stats.HostStats) bool {
	n := 0
	for host, h := range snap {
		if h == nil {
			continue
		}
		n++
		dev, ok := c.hosts[host]
		if !ok || !hasExactly(h.CPU, dev.cpus) ||
			c.params.diskMode == constants.DiskModeDevices && !hasExactly(h.Disk, dev.disks) {
			return false
		}
	}
	return n == len(c.hosts)
}

func mapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// hasExactly reports whether keys are all the keys of m.
func hasExactly[V any](m map[string]V, keys []string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

// hitTest returns the bar descriptor under the given point, or nil if none.
func hitTest(bars []barDescriptor, mx, my int32) *barDescriptor {
	for i := range bars {
		r := &bars[i].rect
		if mx >= r.X && mx < r.X+r.W && my >= r.Y && my < r.Y+r.H {
			return &bars[i]
		}
	}
	return nil
}
