package display

import (
	"sort"
	"strings"

	"git.buetow.org/loadbars/internal/constants"
	"git.buetow.org/loadbars/internal/stats"
	"github.com/veandco/go-sdl2/sdl"
)

// ignoredDiskPrefixes are virtual devices and those stacked on top of other disks,
// whose I/O would be counted twice (device-mapper, software RAID).
var ignoredDiskPrefixes = []string{"loop", "ram", "zram", "dm-", "md"}

// letterDiskPrefixes are disks named with letters, so that digits after them are the
// partition: sda1, vda2, xvda3, hda1.
var letterDiskPrefixes = []string{"sd", "vd", "xvd", "hd"}

// numberedDiskPrefixes are disks whose name ends with a number, so that the partition
// is separated by a "p": nvme0n1p1, mmcblk0p2, nbd0p1.
var numberedDiskPrefixes = []string{"nvme", "mmcblk", "nbd"}

// isWholeDisk returns true if the device name represents a whole disk (not a partition,
// loop, ram, device-mapper or md device). Used to filter /proc/diskstats entries.
// It runs for every device in every frame, hence no regular expressions.
func isWholeDisk(name string) bool {
	for _, p := range ignoredDiskPrefixes {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	base := strings.TrimRight(name, "0123456789")
	if base == name {
		return true // no number at the end
	}
	for _, p := range letterDiskPrefixes {
		if rest, ok := strings.CutPrefix(base, p); ok && rest != "" && isLowerLetters(rest) {
			return false
		}
	}
	for _, p := range numberedDiskPrefixes {
		if rest, ok := strings.CutPrefix(base, p); ok {
			disk, isPart := strings.CutSuffix(rest, "p")
			return !isPart || disk == ""
		}
	}
	return true
}

func isLowerLetters(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return true
}

// sortedDiskNames returns the list of disk device names to display based on the disk mode.
// In aggregate mode, returns ["all"]; in device mode, returns sorted whole-disk names;
// in off mode, returns nil.
func sortedDiskNames(disk map[string]stats.DiskStamp, diskMode int) []string {
	switch diskMode {
	case constants.DiskModeAggregate:
		return []string{"all"}
	case constants.DiskModeDevices:
		var names []string
		for dev := range disk {
			if isWholeDisk(dev) {
				names = append(names, dev)
			}
		}
		sort.Strings(names)
		return names
	default:
		return nil
	}
}

// diskRate is what a disk bar shows: the throughput in bytes/sec and the share of
// time it was busy (0..1) between the last two samples.
type diskRate struct{ read, write, util float64 }

// updateDiskRates computes the rates of all disk bars for which the collector has
// delivered a new sample. Samples arrive only every few seconds; in between, the last
// rate stays valid.
func updateDiskRates(snap map[string]*stats.HostStats, bars []barDescriptor, state *runState) {
	for i := range bars {
		bar := &bars[i]
		if bar.kind != barDisk {
			continue
		}
		cur := snap[bar.host].Disk
		rate, status := diskRateBetween(cur, state.prevDisk[bar.key], bar.diskName)
		if status == sampleUnchanged {
			continue
		}
		if status == sampleNew {
			state.diskRates[bar.key] = rate
		}
		state.prevDisk[bar.key] = cur
	}
}

// sampleStatus is the result of comparing two samples.
type sampleStatus int

const (
	sampleFirst     sampleStatus = iota // nothing to compare with yet
	sampleUnchanged                     // both are the same sample
	sampleNew                           // the rate between them is known
)

// diskRateBetween returns the rate of the named disk, or of all whole disks together for
// "all". Deltas are taken per disk, so that one which appears or disappears does not
// distort the sum.
func diskRateBetween(cur, prev map[string]stats.DiskStamp, name string) (rate diskRate, status sampleStatus) {
	usedDisks := 0
	for dev, c := range cur {
		if dev != name && (name != "all" || !isWholeDisk(dev)) {
			continue
		}
		p, ok := prev[dev]
		if !ok {
			continue
		}
		dt := c.Stamp - p.Stamp
		if dt <= 0 {
			return diskRate{}, sampleUnchanged
		}
		status = sampleNew
		rate.read += perSecond(c.SectorsRead-p.SectorsRead, dt) * 512
		rate.write += perSecond(c.SectorsWrite-p.SectorsWrite, dt) * 512
		if c.IoTicks > 0 {
			// Average over the disks that have ever done any I/O: an empty CD drive
			// should not halve the utilization of the only real disk.
			usedDisks++
			rate.util += min(perSecond(c.IoTicks-p.IoTicks, dt)/1000, 1) // ticks are ms
		}
	}
	rate.util /= float64(max(usedDisks, 1))
	return rate, status
}

// updateDiskPeak updates the auto-scale disk peak (bytes/sec) with slow decay.
// When diskMax > 0, the fixed value is used instead.
func updateDiskPeak(bars []barDescriptor, state *runState, diskMax float64) {
	if diskMax > 0 {
		state.diskPeak = diskMax
		return
	}
	// Slow per-frame decay toward idle baseline
	state.diskPeak = max(state.diskPeak*0.9999, diskPeakFloor)
	for i := range bars {
		if bars[i].kind == barDisk {
			rate := state.diskRates[bars[i].key]
			state.diskPeak = max(state.diskPeak, rate.read+rate.write)
		}
	}
}

// drawDiskBar draws a single disk bar with read (from the top, purple) and write (from
// the bottom, darker purple) as a share of diskPeak, gliding toward the current rate
// with every frame. In extended mode a line shows the utilization.
func drawDiskBar(p *painter, state *runState, key string, factor float64, r sdl.Rect) {
	// A dim purple distinguishes "disk bar present but idle" from the background.
	p.background(constants.RGB{R: 0x18, G: 0x00, B: 0x28}, r)

	smoothed := state.smoothedDisk[key]
	if smoothed == nil {
		smoothed = &struct{ readPct, writePct float64 }{}
		state.smoothedDisk[key] = smoothed
	}
	rate, ok := state.diskRates[key]
	if !ok {
		return // needs two samples
	}
	smoothed.readPct += (100*rate.read/state.diskPeak - smoothed.readPct) * factor
	smoothed.writePct += (100*rate.write/state.diskPeak - smoothed.writePct) * factor

	halfH := r.H / 2
	pxPerPct := float64(r.H) / 100.0
	readH := int32(min(smoothed.readPct, 100) * pxPerPct)
	readH = min(readH, halfH)
	p.fill(constants.DiskRead, r.X, r.Y, r.W, readH)
	writeH := int32(min(smoothed.writePct, 100) * pxPerPct)
	writeH = min(writeH, halfH)
	p.fill(constants.DiskWrite, r.X, r.Y+r.H-writeH, r.W, writeH)

	if state.extended {
		drawDiskUtilLine(p, rate.util, r)
	}
}

// drawDiskUtilLine draws a 3px-thick horizontal line showing disk utilization
// (fraction of time the device had I/O in progress), from 0% at the top to 100% at
// the bottom.
func drawDiskUtilLine(p *painter, util float64, r sdl.Rect) {
	lineY := r.Y + min(int32(util*float64(r.H)), r.H-1)
	top := max(lineY-1, r.Y)
	bottom := min(lineY+2, r.Y+r.H)
	p.fill(constants.DiskUtil, r.X, top, r.W, bottom-top)
}
