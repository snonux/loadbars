package display

import (
	"fmt"
	"testing"
	"time"

	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
)

// benchFleet returns two snapshots of a fleet with all kinds of bars.
func benchFleet(hosts, cores int) [2]map[string]*stats.HostStats {
	var snaps [2]map[string]*stats.HostStats
	for i := range snaps {
		snaps[i] = make(map[string]*stats.HostStats)
		n := int64(i + 1)
		for h := range hosts {
			hs := &stats.HostStats{
				LoadAvg1: "1.5", LoadAvg5: "1.0", LoadAvg15: "0.5",
				Mem:  map[string]int64{"MemTotal": 1000, "MemFree": 300, "SwapTotal": 1000, "SwapFree": 900},
				Net:  map[string]stats.NetStamp{"lo": {Stamp: float64(n)}, "eth0": {B: n * 1e7, Tb: n * 1e7, Stamp: float64(n)}},
				CPU:  make(map[string]stats.CPULine),
				Disk: make(map[string]stats.DiskStamp),
			}
			for _, dev := range []string{"sda", "sda1", "sda2", "nvme0n1", "nvme0n1p1", "loop0", "loop1"} {
				hs.Disk[dev] = stats.DiskStamp{SectorsRead: n * 1e5, SectorsWrite: n * 1e5, IoTicks: n * 100, Stamp: float64(n)}
			}
			for c := -1; c < cores; c++ {
				name := "cpu"
				if c >= 0 {
					name = fmt.Sprintf("cpu%d", c)
				}
				hs.CPU[name] = stats.CPULine{Name: name, User: n * 30, System: n * 20, Idle: n * 40, Iowait: n * 10}
			}
			snaps[i][fmt.Sprintf("host%02d", h)] = hs
		}
	}
	return snaps
}

func benchmarkDrawFrame(b *testing.B, hover bool) {
	const w, h int32 = 1900, 300
	renderer, surface, err := createTestRenderer(w, h)
	if err != nil {
		b.Fatal(err)
	}
	defer renderer.Destroy()
	defer surface.Free()
	cfg := defaultTestConfig()
	cfg.CPUMode = constants.CPUModeCores
	cfg.DiskMode = constants.DiskModeDevices
	cfg.ShowMem, cfg.ShowNet, cfg.ShowLoad, cfg.ShowAvgLine = true, true, true, true
	state := newRunState(cfg, w, h)
	if hover {
		state.mouseX, state.mouseY = 100, 100
	}
	snaps := benchFleet(20, 16)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if hover {
			state.mouseLastMove = time.Now()
		}
		drawFrame(renderer, &mockSource{data: snaps[i%2]}, cfg, state)
		renderer.Present() // SDL queues the drawing until here
	}
}

func BenchmarkDrawFrame(b *testing.B)      { benchmarkDrawFrame(b, false) }
func BenchmarkDrawFrameHover(b *testing.B) { benchmarkDrawFrame(b, true) }
