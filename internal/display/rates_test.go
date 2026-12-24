package display

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
	"github.com/veandco/go-sdl2/sdl"
)

// drawTestFrames draws each snapshot of a single host the given number of times.
func drawTestFrames(t *testing.T, state *runState, frames int, snaps ...*stats.HostStats) *sdl.Surface {
	t.Helper()
	renderer, surface, err := createTestRenderer(state.winW, state.winH)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { renderer.Destroy(); surface.Free() })
	cfg := defaultTestConfig()
	for _, h := range snaps {
		src := &mockSource{data: map[string]*stats.HostStats{"h": h}}
		for range frames {
			drawFrame(renderer, src, cfg, state)
		}
	}
	renderer.Present()
	return surface
}

func newTestState(w, h int32) *runState {
	cfg := defaultTestConfig()
	cfg.CPUMode = constants.CPUModeOff
	return newRunState(cfg, w, h)
}

// A sample arrives every ~3s but is drawn ~20 times: the bars must reach its value
// instead of taking a single small step per sample.
func TestNetAndDiskBars_GlideBetweenSamples(t *testing.T) {
	sample := func(n int64) *stats.HostStats {
		return &stats.HostStats{
			Net:  map[string]stats.NetStamp{"eth0": {B: n * 100e6, Tb: n * 50e6, Stamp: float64(n)}},
			Disk: map[string]stats.DiskStamp{"sda": {SectorsRead: n * 6144, SectorsWrite: n * 2048, IoTicks: n * 500, Stamp: float64(n)}},
		}
	}
	state := newTestState(200, 100)
	state.showNet = true
	state.diskMode = constants.DiskModeAggregate
	drawTestFrames(t, state, 60, sample(1), sample(2))

	near := func(label string, got, want float64) {
		if math.Abs(got-want) > 1 {
			t.Errorf("%s = %.1f%%, want about %.1f%%", label, got, want)
		}
	}
	near("rx", state.smoothedNet["h"].rxPct, 80)
	near("tx", state.smoothedNet["h"].txPct, 40)
	near("disk read", state.smoothedDisk["h;disk;all"].readPct, 75) // 3 of 4 MB/s
	near("disk write", state.smoothedDisk["h;disk;all"].writePct, 25)
}

func TestUpdateNetRate_InterfacesComeAndGo(t *testing.T) {
	state := newTestState(10, 10)
	updateNetRate(map[string]stats.NetStamp{"eth0": {B: 1000, Stamp: 1}, "veth1": {B: 1e12, Stamp: 1}}, "h", state)
	if _, ok := state.netRates["h"]; ok {
		t.Error("rate known after a single sample")
	}
	updateNetRate(map[string]stats.NetStamp{"eth0": {B: 3000, Stamp: 2}, "tun0": {B: 1e12, Stamp: 2}, "lo": {B: 1e12, Stamp: 2}}, "h", state)
	if got := state.netRates["h"].rx; got != 2000 {
		t.Errorf("rx = %v, want 2000 (eth0 only)", got)
	}

	// Once only lo is left of the previous sample, the rate of the removed interfaces must
	// not live on. Each sample is drawn more than once, which must not change its rate.
	state = newTestState(10, 10)
	for i, tt := range []struct {
		iface    string
		b        int64
		wantRate float64
	}{
		{"eth0", 0, 0}, {"eth0", 100e6, 100e6}, {"tun0", 0, 0}, {"tun1", 0, 0}, {"tun2", 0, 0}, {"tun2", 500, 500},
	} {
		n := int64(i + 1)
		sample := map[string]stats.NetStamp{
			tt.iface: {B: tt.b, Tb: 2 * tt.b, Stamp: float64(n)},
			"lo":     {B: n * 1e12, Tb: n * 1e12, Stamp: float64(n)},
		}
		for frame := range 2 {
			updateNetRate(sample, "h", state)
			if got, want := state.netRates["h"], (netRate{rx: tt.wantRate, tx: 2 * tt.wantRate}); got != want {
				t.Errorf("%s at %d, frame %d: rate = %+v, want %+v", tt.iface, n, frame, got, want)
			}
		}
	}
}

// The bar only moves while a rate is known, so forgetting the rate of the removed
// interface is not enough: the bar would stay where it was.
func TestNetBar_ReplacedInterfaceLeavesNoTraffic(t *testing.T) {
	sample := func(iface string, b int64, stamp float64) *stats.HostStats {
		return &stats.HostStats{Net: map[string]stats.NetStamp{iface: {B: b, Tb: b, Stamp: stamp}}}
	}
	state := newTestState(200, 100)
	state.showNet = true
	surface := drawTestFrames(t, state, 60, sample("eth0", 0, 1), sample("eth0", 100e6, 2), sample("tun0", 0, 3))
	assertPixelColor(t, surface, 50, 10, constants.Black, 0, "RX after eth0 was replaced")
	assertPixelColor(t, surface, 150, 90, constants.Black, 0, "TX after eth0 was replaced")
}

func TestDiskBar_UtilizationLine(t *testing.T) {
	sample := func(n int64) *stats.HostStats {
		return &stats.HostStats{Disk: map[string]stats.DiskStamp{"sda": {IoTicks: n * 500, Stamp: float64(n)}}}
	}
	state := newTestState(100, 100)
	state.diskMode = constants.DiskModeAggregate
	state.extended = true
	surface := drawTestFrames(t, state, 3, sample(1), sample(2))
	for y := int32(49); y <= 51; y++ {
		assertPixelColor(t, surface, 50, y, constants.DiskUtil, 0, "50% utilization")
	}
	assertPixelColor(t, surface, 50, 30, constants.RGB{R: 0x18, B: 0x28}, 0, "idle background")
}

// The second half of a bar with an odd width used to leave its last pixel black.
func TestHalvedBars_FillOddWidth(t *testing.T) {
	state := newTestState(101, 100)
	state.showMem = true
	surface := drawTestFrames(t, state, 60, &stats.HostStats{Mem: map[string]int64{"MemTotal": 100, "SwapTotal": 100}})
	assertPixelColor(t, surface, 100, 90, constants.Grey, 0, "last pixel of the swap half")
}

func TestCPUBarTargetPcts_GuestIsPartOfUser(t *testing.T) {
	// The kernel counts guest time in user and guest nice time in nice as well.
	prev := stats.CPULine{Idle: 100}
	cur := stats.CPULine{Idle: 150, User: 40, Guest: 30, Nice: 10, GuestNice: 5}
	got, ok := cpuBarTargetPcts(cur, prev)
	want := [10]float64{1: 10, 2: 5, 3: 50, 7: 30, 9: 5}
	if !ok || got != want {
		t.Errorf("got %v, %v, want %v", got, ok, want)
	}
}

func TestSortedCPUNames_NumericOrder(t *testing.T) {
	cpu := map[string]stats.CPULine{"cpu": {}}
	want := []string{"cpu"}
	for i := range 12 {
		name := fmt.Sprintf("cpu%d", i)
		cpu[name] = stats.CPULine{}
		want = append(want, name)
	}
	if got := sortedCPUNames(cpu, constants.CPUModeCores); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestAvgLines_HiddenWithoutCPUBars(t *testing.T) {
	state := newTestState(100, 100)
	state.showAvgLine, state.showIOAvgLine = true, true
	state.smoothedCPU["h;cpu"] = &[10]float64{1: 50, 3: 30, 4: 20} // left from when CPU was on
	surface := drawTestFrames(t, state, 1, &stats.HostStats{})
	assertPixelColor(t, surface, 50, 50, constants.Black, 0, "CPU average line")
	assertPixelColor(t, surface, 50, 20, constants.Black, 0, "I/O average line")
}

func TestCurrentBars_FollowsChanges(t *testing.T) {
	cfg := defaultTestConfig()
	cfg.CPUMode = constants.CPUModeCores
	cfg.DiskMode = constants.DiskModeDevices
	state := newRunState(cfg, 100, 100)
	host := func(cpus, disks []string) *stats.HostStats {
		h := &stats.HostStats{CPU: map[string]stats.CPULine{}, Disk: map[string]stats.DiskStamp{}}
		for _, c := range cpus {
			h.CPU[c] = stats.CPULine{}
		}
		for _, d := range disks {
			h.Disk[d] = stats.DiskStamp{}
		}
		return h
	}
	snap := map[string]*stats.HostStats{"a": host([]string{"cpu", "cpu0"}, []string{"sda"})}
	check := func(label string, want int, wantReused bool) {
		t.Helper()
		var before *barDescriptor
		if len(state.layout.bars) > 0 {
			before = &state.layout.bars[0]
		}
		bars := currentBars(snap, cfg, state)
		if !slices.Equal(bars, buildBarMap(snap, cfg, state)) || len(bars) != want {
			t.Errorf("%s: got %+v, want %d current bars", label, bars, want)
		}
		if reused := before == &bars[0]; reused != wantReused {
			t.Errorf("%s: reused = %v, want %v", label, reused, wantReused)
		}
	}
	check("first", 3, false)
	check("unchanged", 3, true)
	snap = map[string]*stats.HostStats{"a": host([]string{"cpu", "cpu0"}, []string{"sdb"})}
	check("disk replaced", 3, false)
	snap["a"] = host([]string{"cpu", "cpu0", "cpu1"}, []string{"sdb"})
	check("CPU added", 4, false)
	snap["b"] = host([]string{"cpu"}, nil)
	check("host added", 5, false)
	state.showMem = true
	check("memory on", 7, false)
	state.winW = 200
	check("resized", 7, false)
	cfg.MaxBarsPerRow = 2
	check("rows", 7, false)
	check("unchanged again", 7, true)
}

func TestLinkScaleIndex_Aliases(t *testing.T) {
	for in, want := range map[string]int{"1mbit": 0, "10mbit": 1, "1gbit": 3, "10gbit": 4, "2500": 3} {
		if got := linkScaleIndex(in); got != want {
			t.Errorf("linkScaleIndex(%q) = %d, want %d", in, got, want)
		}
	}
}
