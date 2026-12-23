package display

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/loadbars/internal/config"
	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
	"git.buetow.org/loadbars/internal/version"
	"github.com/veandco/go-sdl2/sdl"
)

// smoothFactor controls how quickly bars blend toward their target values each frame.
// Lower values produce smoother animations.
const smoothFactor = 0.12

// linkScales lists the supported network link speeds in ascending order,
// used by the f/v hotkeys to cycle through link scale values.
var linkScales = []string{"mbit", "10mbit", "100mbit", "gbit", "10gbit"}

const (
	loadPeakFloor = 2.0       // lowest auto-scale full height of load bars
	diskPeakFloor = 1048576.0 // lowest auto-scale full height of disk bars: 1 MB/s
)

type displayFlags struct {
	showAvgLine    bool
	showIOAvgLine  bool
	cpuMode        int // constants.CPUModeAverage / CPUModeCores / CPUModeOff
	showMem        bool
	showNet        bool
	showLoad       bool
	showSeparators bool
	extended       bool
	diskMode       int // constants.DiskModeAggregate / DiskModeDevices / DiskModeOff
}

type smoothState struct {
	prevCPU      map[string]stats.CPULine
	smoothedCPU  map[string]*[10]float64
	smoothedMem  map[string]*struct{ ramUsed, swapUsed float64 }
	smoothedNet  map[string]*struct{ rxPct, txPct float64 }
	prevNet      map[string]map[string]stats.NetStamp // last net sample seen per host
	peakHistory  map[string][]float64
	prevDisk     map[string]map[string]stats.DiskStamp // last disk sample seen per disk bar
	smoothedDisk map[string]*struct{ readPct, writePct float64 }
	netRates     map[string]netRate  // rates of the last sample, which the net bars glide to
	diskRates    map[string]diskRate // rates of the last sample, which the disk bars glide to
}

type peakState struct {
	loadPeak float64 // global max load1 across all hosts (for bar scaling)
	diskPeak float64 // auto-scale peak (bytes/sec) for disk bars
}

type mouseState struct {
	mouseX        int32     // last known mouse X position (for tooltip hit testing)
	mouseY        int32     // last known mouse Y position (for tooltip hit testing)
	mouseLastMove time.Time // timestamp of last mouse movement; tooltip hidden after 3s idle
}

// runState holds mutable state across the display loop (hotkeys, window size, smoothed data).
type runState struct {
	displayFlags
	smoothState
	peakState
	mouseState
	winW   int32
	winH   int32
	layout layoutCache
}

// newRunState builds initial run state from config.
// When cfg.LoadMax > 0 the load bar uses a fixed scale; otherwise it
// starts at the auto-scale floor of 2.0 and tracks the live maximum.
func newRunState(cfg *config.Config, winW, winH int32) *runState {
	initLoadPeak := loadPeakFloor
	if cfg.LoadMax > 0 {
		initLoadPeak = cfg.LoadMax
	}
	initDiskPeak := diskPeakFloor
	if cfg.DiskMax > 0 {
		initDiskPeak = cfg.DiskMax
	}
	return &runState{
		displayFlags: displayFlags{
			showAvgLine:    cfg.ShowAvgLine,
			showIOAvgLine:  cfg.ShowIOAvgLine,
			cpuMode:        cfg.CPUMode,
			showMem:        cfg.ShowMem,
			showNet:        cfg.ShowNet,
			showLoad:       cfg.ShowLoad,
			showSeparators: cfg.ShowSeparators,
			extended:       cfg.Extended,
			diskMode:       cfg.DiskMode,
		},
		smoothState: smoothState{
			prevCPU:      make(map[string]stats.CPULine),
			smoothedCPU:  make(map[string]*[10]float64),
			smoothedMem:  make(map[string]*struct{ ramUsed, swapUsed float64 }),
			smoothedNet:  make(map[string]*struct{ rxPct, txPct float64 }),
			prevNet:      make(map[string]map[string]stats.NetStamp),
			peakHistory:  make(map[string][]float64),
			prevDisk:     make(map[string]map[string]stats.DiskStamp),
			smoothedDisk: make(map[string]*struct{ readPct, writePct float64 }),
			netRates:     make(map[string]netRate),
			diskRates:    make(map[string]diskRate),
		},
		peakState: peakState{
			loadPeak: initLoadPeak,
			diskPeak: initDiskPeak,
		},
		mouseState: mouseState{
			mouseX: -1, // off-screen until first mouse move
			mouseY: -1,
		},
		winW: winW,
		winH: winH,
	}
}

// Run runs the SDL display loop until ctx is cancelled or user presses 'q'.
func Run(ctx context.Context, cfg *config.Config, src stats.Source) error {
	if err := sdl.Init(sdl.INIT_VIDEO); err != nil {
		return fmt.Errorf("sdl init: %w", err)
	}
	defer sdl.Quit()

	const minWindowWidth = 800
	width := clampInt(cfg.BarWidth, minWindowWidth, cfg.MaxWidth)
	height := cfg.Height
	if height < 1 {
		height = 1
	}
	title := cfg.Title
	if title == "" {
		title = "Loadbars " + version.Version + " (press h for help on stdout)"
	}
	window, renderer, err := sdl.CreateWindowAndRenderer(int32(width), int32(height), sdl.WINDOW_RESIZABLE)
	if err != nil {
		return fmt.Errorf("create window: %w", err)
	}
	defer window.Destroy()
	defer renderer.Destroy()
	window.SetTitle(title)

	// On macOS, bring the window to the foreground
	activateWindow()

	state := newRunState(cfg, int32(width), int32(height))
	ticker := time.NewTicker(time.Duration(constants.IntervalSDL * float64(time.Second)))
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if handleEvents(window, cfg, state) {
			return nil
		}
		drawFrame(renderer, src, cfg, state)
		renderer.Present()
		<-ticker.C
	}
}

func clampInt(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

// handleEvents processes all pending SDL events and updates state. Returns true if the user quit.
func handleEvents(window *sdl.Window, cfg *config.Config, state *runState) bool {
	for e := sdl.PollEvent(); e != nil; e = sdl.PollEvent() {
		switch ev := e.(type) {
		case *sdl.QuitEvent:
			return true
		case *sdl.KeyboardEvent:
			if ev.Type != sdl.KEYDOWN || ev.Repeat != 0 {
				continue
			}
			if handleKey(ev.Keysym.Sym, window, cfg, state) {
				return true
			}
		case *sdl.MouseMotionEvent:
			state.mouseX, state.mouseY = ev.X, ev.Y
			state.mouseLastMove = time.Now()
		case *sdl.WindowEvent:
			if ev.Event == sdl.WINDOWEVENT_RESIZED {
				state.winW, state.winH = ev.Data1, ev.Data2
			}
		}
	}
	return false
}

// handleKey handles one key press; returns true to quit.
// It delegates to focused helpers for toggle, adjust/save, and resize keys.
func handleKey(sym sdl.Keycode, window *sdl.Window, cfg *config.Config, state *runState) bool {
	if sym == sdl.K_q {
		return true
	}
	handleToggleKeys(sym, cfg, state)
	handleAdjustAndSave(sym, cfg, state)
	handleResizeKeys(sym, window, cfg, state)
	return false
}

// handleToggleKeys processes display-toggle hotkeys (1, 2/m, 3/n, 4/l, r, e, g, i, s).
func handleToggleKeys(sym sdl.Keycode, cfg *config.Config, state *runState) {
	switch sym {
	case sdl.K_1:
		cycleCPUMode(state)
	case sdl.K_2, sdl.K_m:
		toggleMem(state)
	case sdl.K_3, sdl.K_n:
		toggleNet(state)
	case sdl.K_4, sdl.K_l:
		toggleLoad(state)
	case sdl.K_5:
		cycleDiskMode(state)
	case sdl.K_r:
		resetAutoScalePeaks(cfg, state)
	case sdl.K_e:
		state.extended = !state.extended
		fmt.Println("==> Toggled extended (peak line):", state.extended)
	case sdl.K_g:
		state.showAvgLine = !state.showAvgLine
		fmt.Println("==> Toggled global avg line:", state.showAvgLine)
	case sdl.K_i:
		state.showIOAvgLine = !state.showIOAvgLine
		fmt.Println("==> Toggled global I/O avg line:", state.showIOAvgLine)
	case sdl.K_s:
		state.showSeparators = !state.showSeparators
		fmt.Println("==> Toggled host separators:", state.showSeparators)
	}
}

func cycleCPUMode(state *runState) {
	state.cpuMode = (state.cpuMode + 1) % constants.CPUModeCount
	switch state.cpuMode {
	case constants.CPUModeAverage:
		fmt.Println("==> CPU: average bar only")
	case constants.CPUModeCores:
		fmt.Println("==> CPU: individual cores")
	case constants.CPUModeOff:
		fmt.Println("==> CPU: off")
	}
}

func cycleDiskMode(state *runState) {
	state.diskMode = (state.diskMode + 1) % constants.DiskModeCount
	switch state.diskMode {
	case constants.DiskModeAggregate:
		fmt.Println("==> Disk: aggregate (all devices)")
	case constants.DiskModeDevices:
		fmt.Println("==> Disk: per-device")
	case constants.DiskModeOff:
		fmt.Println("==> Disk: off")
	}
}

func toggleMem(state *runState) {
	state.showMem = !state.showMem
	fmt.Println("==> Toggled show mem:", state.showMem)
}

func toggleNet(state *runState) {
	state.showNet = !state.showNet
	fmt.Println("==> Toggled show net:", state.showNet)
}

func toggleLoad(state *runState) {
	state.showLoad = !state.showLoad
	fmt.Println("==> Toggled show load:", state.showLoad)
}

func resetAutoScalePeaks(cfg *config.Config, state *runState) {
	if cfg.LoadMax == 0 {
		state.loadPeak = loadPeakFloor
		fmt.Println("==> Load peak reset to auto-scale floor (2.0)")
	} else {
		fmt.Println("==> Load peak reset ignored (fixed loadmax =", cfg.LoadMax, ")")
	}
	if state.diskMode == constants.DiskModeOff {
		return
	}
	if cfg.DiskMax == 0 {
		state.diskPeak = diskPeakFloor
		fmt.Println("==> Disk peak reset to auto-scale floor (1 MB/s)")
		return
	}
	fmt.Println("==> Disk peak reset ignored (fixed diskmax =", cfg.DiskMax, ")")
}

// handleAdjustAndSave processes sampling-adjust and config-write hotkeys (a, y, d, c, f, v, h, w).
func handleAdjustAndSave(sym sdl.Keycode, cfg *config.Config, state *runState) {
	switch sym {
	case sdl.K_a:
		cfg.CPUAverage++
		fmt.Println("==> CPU average samples:", cfg.CPUAverage)
	case sdl.K_y:
		if cfg.CPUAverage > 1 {
			cfg.CPUAverage--
		}
		fmt.Println("==> CPU average samples:", cfg.CPUAverage)
	case sdl.K_d:
		cfg.NetAverage++
		fmt.Println("==> Net average samples:", cfg.NetAverage)
	case sdl.K_c:
		if cfg.NetAverage > 1 {
			cfg.NetAverage--
		}
		fmt.Println("==> Net average samples:", cfg.NetAverage)
	case sdl.K_b:
		cfg.DiskAverage++
		fmt.Println("==> Disk average samples:", cfg.DiskAverage)
	case sdl.K_x:
		if cfg.DiskAverage > 1 {
			cfg.DiskAverage--
		}
		fmt.Println("==> Disk average samples:", cfg.DiskAverage)
	case sdl.K_f:
		scaleLinkUp(cfg)
	case sdl.K_v:
		scaleLinkDown(cfg)
	case sdl.K_h:
		printHotkeys()
	case sdl.K_w:
		// Copy mutable display state back to config before persisting.
		cfg.ShowAvgLine = state.showAvgLine
		cfg.ShowIOAvgLine = state.showIOAvgLine
		cfg.CPUMode = state.cpuMode
		cfg.ShowMem = state.showMem
		cfg.ShowNet = state.showNet
		cfg.ShowLoad = state.showLoad
		cfg.ShowSeparators = state.showSeparators
		cfg.DiskMode = state.diskMode
		cfg.Extended = state.extended
		// Keep a window resized with the arrow keys or the mouse at its new size.
		cfg.BarWidth = int(state.winW)
		cfg.Height = int(state.winH)
		if err := cfg.Write(); err != nil {
			fmt.Fprintf(os.Stderr, "!!! Write config: %v\n", err)
		} else {
			fmt.Println("==> Config written to ~/.loadbarsrc")
		}
	}
}

// handleResizeKeys processes window-resize hotkeys (arrow keys).
// window may be nil in tests; the guard prevents a nil-pointer panic.
func handleResizeKeys(sym sdl.Keycode, window *sdl.Window, cfg *config.Config, state *runState) {
	if window == nil {
		return
	}
	switch sym {
	case sdl.K_LEFT:
		state.winW -= 100
		if state.winW < 1 {
			state.winW = 1
		}
		window.SetSize(state.winW, state.winH)
	case sdl.K_RIGHT:
		state.winW += 100
		if state.winW > int32(cfg.MaxWidth) {
			state.winW = int32(cfg.MaxWidth)
		}
		window.SetSize(state.winW, state.winH)
	case sdl.K_UP:
		state.winH -= 100
		if state.winH < 1 {
			state.winH = 1
		}
		window.SetSize(state.winW, state.winH)
	case sdl.K_DOWN:
		state.winH += 100
		window.SetSize(state.winW, state.winH)
	}
}

// barBounds calculates the x position and width for a bar at the given index.
// This distributes remainder pixels evenly, ensuring all bars fill the window width.
func barBounds(winW int32, numBars int, barIndex int) (x int32, width int32) {
	if numBars <= 0 {
		return 0, winW
	}
	// Calculate start and end positions using scaled division to distribute remainder pixels
	startX := (winW * int32(barIndex)) / int32(numBars)
	endX := (winW * int32(barIndex+1)) / int32(numBars)
	return startX, endX - startX
}

// barRect computes the x, y, width, and height for a bar in a multi-row layout.
// When maxPerRow <= 0 or maxPerRow >= numBars, all bars fit in a single row (full height).
// Otherwise, bars wrap into multiple rows of equal height. The last row may have
// fewer bars, which become wider to fill the full window width.
func barRect(winW, winH int32, numBars, maxPerRow, barIndex int) (x, y, w, h int32) {
	if maxPerRow <= 0 || maxPerRow >= numBars {
		// Single row: full window height
		bx, bw := barBounds(winW, numBars, barIndex)
		return bx, 0, bw, winH
	}
	numRows := (numBars + maxPerRow - 1) / maxPerRow // ceil(numBars / maxPerRow)
	row := barIndex / maxPerRow
	col := barIndex % maxPerRow
	// Count how many bars are in this row (last row may have fewer)
	barsInRow := maxPerRow
	if row == numRows-1 {
		barsInRow = numBars - row*maxPerRow
	}
	// Divide window height evenly across rows
	rowY := (winH * int32(row)) / int32(numRows)
	rowH := (winH*int32(row+1))/int32(numRows) - rowY
	bx, bw := barBounds(winW, barsInRow, col)
	return bx, rowY, bw, rowH
}

// drawFrame updates state from the current snapshot and draws everything: all bars, then
// separators, global average lines and the tooltip on top.
func drawFrame(renderer *sdl.Renderer, src stats.Source, cfg *config.Config, state *runState) {
	snap := src.Snapshot()
	bars := currentBars(snap, cfg, state)
	// Always clear the entire window before drawing. SDL2 uses double-buffering,
	// so skipping clear leaves stale content in the back buffer.
	renderer.SetDrawColor(0, 0, 0, 255)
	renderer.Clear()
	// Update the global peaks before drawing so bar scales are current.
	if state.showLoad {
		updateLoadPeak(snap, state, cfg.LoadMax)
	}
	if state.diskMode != constants.DiskModeOff {
		updateDiskRates(snap, bars, state)
		updateDiskPeak(bars, state, cfg.DiskMax)
	}

	p := &painter{renderer: renderer}
	hovered := hoveredBar(bars, state)
	for i := range bars {
		bar := &bars[i]
		p.invert = hovered != nil && bar.host == hovered.host
		drawBar(p, snap[bar.host], bar, cfg, state)
	}
	p.invert = false
	if state.showSeparators {
		drawSeparators(p, bars)
	}
	// The average lines summarise the CPU bars, so they are hidden along with them.
	if state.cpuMode != constants.CPUModeOff {
		numRows := countRows(len(bars), cfg.MaxBarsPerRow)
		if state.showAvgLine {
			drawGlobalAvgLine(p, snap, state, numRows)
		}
		if state.showIOAvgLine {
			drawGlobalIOAvgLine(p, snap, state, numRows)
		}
	}
	if hovered != nil {
		lines := tooltipLines(hovered, snap, cfg, state)
		drawTooltip(renderer, lines, state.mouseX, state.mouseY, state.winW, state.winH)
	}
}

// countBars returns the total number of bars to display. The total is computed
// dynamically per snapshot: each host contributes its own CPU/mem/net/load bars
// plus its own disk device count (so servers with different numbers of devices
// are all included).
func countBars(snap map[string]*stats.HostStats, cpuMode int, showMem, showNet, showLoad bool, diskMode int) int {
	n := 0
	for _, h := range snap {
		if h != nil {
			n += len(sortedCPUNames(h.CPU, cpuMode))
			if showMem {
				n++
			}
			if showNet {
				n++
			}
			if showLoad {
				n++
			}
			// Per-host device count: aggregate=1 bar, devices=whole-disk count, off=0
			n += len(sortedDiskNames(h.Disk, diskMode))
		}
	}
	if n == 0 {
		n = 1
	}
	return n
}

// drawSeparators draws a 1px red vertical line (same color as CPU steal) where the bars
// of the next host begin.
func drawSeparators(p *painter, bars []barDescriptor) {
	for i := 1; i < len(bars); i++ {
		if r := bars[i].rect; bars[i].host != bars[i-1].host {
			p.fill(constants.Red, r.X, r.Y, 1, r.H)
		}
	}
}

// meanCPU returns the mean of value over the smoothed aggregate CPU percentages of all
// hosts; ok is false if there are none yet.
func meanCPU(snap map[string]*stats.HostStats, state *runState, value func(*[10]float64) float64) (mean float64, ok bool) {
	var total float64
	var hosts int
	for host, h := range snap {
		if h == nil {
			continue
		}
		if s := state.smoothedCPU[cpuKey(host, "cpu")]; s != nil {
			total += value(s)
			hosts++
		}
	}
	if hosts == 0 {
		return 0, false
	}
	return total / float64(hosts), true
}

// drawRowLines draws a 1px horizontal line across every row of bars, offset(rowH) pixels
// below the top of the row (kept within the row).
func drawRowLines(p *painter, color constants.RGB, state *runState, numRows int, offset func(rowH int32) int32) {
	for row := 0; row < numRows; row++ {
		rowY := (state.winH * int32(row)) / int32(numRows)
		rowH := (state.winH*int32(row+1))/int32(numRows) - rowY
		p.fill(color, 0, rowY+max(min(offset(rowH), rowH-1), 0), state.winW, 1)
	}
}

// drawGlobalAvgLine draws a 1px red horizontal line at the Y position
// corresponding to the mean CPU usage across all hosts. When bars are
// split into multiple rows, one line is drawn per row at the correct
// proportional position within that row.
func drawGlobalAvgLine(p *painter, snap map[string]*stats.HostStats, state *runState, numRows int) {
	avgPct, ok := meanCPU(snap, state, func(s *[10]float64) float64 {
		// Sum all segments except idle to get total CPU usage
		var usage float64
		for i, pct := range s {
			if i != cpuIdle {
				usage += pct
			}
		}
		return usage
	})
	if ok {
		drawRowLines(p, constants.Red, state, numRows, func(rowH int32) int32 {
			return rowH - int32(avgPct*float64(rowH)/100)
		})
	}
}

// drawGlobalIOAvgLine draws a 1px pink horizontal line, measured from the top,
// at the Y position corresponding to the mean I/O overhead (iowait + IRQ + softIRQ)
// across all hosts. When bars are split into multiple rows, one line is drawn per row.
func drawGlobalIOAvgLine(p *painter, snap map[string]*stats.HostStats, state *runState, numRows int) {
	avgPct, ok := meanCPU(snap, state, func(s *[10]float64) float64 { return s[4] + s[5] + s[6] })
	if ok {
		drawRowLines(p, constants.Pink, state, numRows, func(rowH int32) int32 {
			return int32(avgPct * float64(rowH) / 100)
		})
	}
}

func countRows(numBars, maxPerRow int) int {
	if maxPerRow > 0 && maxPerRow < numBars {
		return (numBars + maxPerRow - 1) / maxPerRow
	}
	return 1
}

func drawBar(p *painter, h *stats.HostStats, bar *barDescriptor, cfg *config.Config, state *runState) {
	switch bar.kind {
	case barCPU:
		s := smoothCPU(h.CPU[bar.cpuName], bar.key, state)
		peakPct := peakPctForBar(state, bar.key, cfg.CPUAverage, s)
		drawCPUBarFromPcts(p, s, bar.rect, state.extended, peakPct)
	case barMem:
		if state.smoothedMem[bar.key] == nil {
			state.smoothedMem[bar.key] = &struct{ ramUsed, swapUsed float64 }{}
		}
		drawMemBarSmoothed(p, h, state.smoothedMem[bar.key], smoothFactor, bar.rect)
	case barNet:
		drawNetBar(p, h, cfg, state, bar.key, smoothFactor, bar.rect)
	case barLoad:
		drawLoadAvgBar(p, h, state.loadPeak, bar.rect)
	case barDisk:
		drawDiskBar(p, state, bar.key, smoothFactor, bar.rect)
	}
}

// smoothCPU blends the usage since the previous sample into the smoothed percentages of
// a CPU bar and returns them.
func smoothCPU(cur stats.CPULine, key string, state *runState) *[10]float64 {
	target, ok := cpuBarTargetPcts(cur, state.prevCPU[key])
	state.prevCPU[key] = cur
	s := state.smoothedCPU[key]
	if s == nil {
		s = &[10]float64{}
		state.smoothedCPU[key] = s
		if ok {
			*s = target
		}
	} else if ok {
		for i := range s {
			s[i] += (target[i] - s[i]) * smoothFactor
		}
		normalizePcts(s)
	}
	return s
}

func sortedHosts(snap map[string]*stats.HostStats) []string {
	out := make([]string, 0, len(snap))
	for h := range snap {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

func printHotkeys() {
	fmt.Println("=> Hotkeys: 1=cpu mode 2/m=mem 3/n=net 4/l=load 5=disk r=reset load/disk peak e=extended g=avg line i=io avg s=separators h=help q=quit w=write config a/y=cpu avg d/c=net avg b/x=disk avg f/v=link scale arrows=resize")
}

// scaleLinkUp moves cfg.NetLink to the next higher link speed in linkScales.
// Clamps at the maximum (10gbit).
func scaleLinkUp(cfg *config.Config) {
	idx := linkScaleIndex(cfg.NetLink)
	if idx < len(linkScales)-1 {
		cfg.NetLink = linkScales[idx+1]
	}
	fmt.Println("==> Link scale:", cfg.NetLink)
}

// scaleLinkDown moves cfg.NetLink to the next lower link speed in linkScales.
// Clamps at the minimum (mbit).
func scaleLinkDown(cfg *config.Config) {
	idx := linkScaleIndex(cfg.NetLink)
	if idx > 0 {
		cfg.NetLink = linkScales[idx-1]
	}
	fmt.Println("==> Link scale:", cfg.NetLink)
}

// linkScaleIndex returns the index of the current NetLink value in linkScales.
// Defaults to 3 (gbit) if the value is not recognized.
func linkScaleIndex(netLink string) int {
	s := strings.ToLower(strings.TrimSpace(netLink))
	switch s { // other accepted names, see netLinkBytesPerSec
	case "1mbit":
		s = "mbit"
	case "1gbit":
		s = "gbit"
	}
	for i, v := range linkScales {
		if s == v {
			return i
		}
	}
	return 3 // default: gbit
}

// updateLoadPeak maintains the load scale used by the bar renderer.
// When loadMax > 0, the scale is pinned to that fixed value every frame
// (no decay, no tracking). When loadMax == 0, auto-scale is used: the
// global peak decays slowly (× 0.9999 per frame) with a floor of 2.0,
// and is updated with the current maximum 1-min load across all hosts.
func updateLoadPeak(snap map[string]*stats.HostStats, state *runState, loadMax float64) {
	if loadMax > 0 {
		state.loadPeak = loadMax // fixed scale: override every frame, skip auto logic
		return
	}
	state.loadPeak = max(state.loadPeak*0.9999, loadPeakFloor) // slow per-frame decay toward idle baseline
	for _, h := range snap {
		if h == nil {
			continue
		}
		if l1, err := strconv.ParseFloat(strings.TrimSpace(h.LoadAvg1), 64); err == nil {
			if l1 > state.loadPeak {
				state.loadPeak = l1
			}
		}
	}
}

// drawLoadAvgBar renders a load-average bar for one host.
// The teal fill extends from the top downward proportional to the smoothed 1-min
// load average relative to the global loadPeak scale.
// A yellow 1px line marks the 5-min average and a white 1px line marks the
// 15-min average, giving a visual indication of load trend direction:
// when load is rising the reference lines appear inside the fill;
// when load is falling they hang below it.
func drawLoadAvgBar(p *painter, h *stats.HostStats, loadPeak float64, r sdl.Rect) {
	p.background(constants.Black, r)

	// Load averages are already kernel-computed time averages; no further smoothing needed.
	l1, err1 := strconv.ParseFloat(strings.TrimSpace(h.LoadAvg1), 64)
	l5, err5 := strconv.ParseFloat(strings.TrimSpace(h.LoadAvg5), 64)
	l15, err15 := strconv.ParseFloat(strings.TrimSpace(h.LoadAvg15), 64)
	if err1 != nil || err5 != nil || err15 != nil {
		return // no valid data yet
	}
	height := func(load float64) int32 {
		return int32(min(max(load/loadPeak, 0), 1) * float64(r.H))
	}

	// Teal fill from top downward for 1-min load.
	p.fill(constants.Teal, r.X, r.Y, r.W, height(l1))
	// Yellow 1px line for 5-min average, white for 15-min average.
	if y := height(l5); y < r.H {
		p.fill(constants.Yellow, r.X, r.Y+y, r.W, 1)
	}
	if y := height(l15); y < r.H {
		p.fill(constants.White, r.X, r.Y+y, r.W, 1)
	}
}
