package collector

import (
	"bufio"
	"io"
	"strings"
	"time"

	"git.buetow.org/loadbars/internal/stats"
)

// maxLineLen is the longest accepted protocol line. All CPUs of a sample are sent
// in one line of up to about 100 bytes per CPU.
const maxLineLen = 1 << 20

// sectionReader collects the lines of the current protocol section and hands them to
// the store at once when the section is complete. The display therefore never sees
// a mix of old and new counters (which would look like a huge rate, as they carry
// different timestamps), and devices that have disappeared are dropped.
type sectionReader struct {
	host      string
	store     StatsStore
	onSection func() // called after each complete section

	mode string
	load *LoadAvg
	cpu  map[string]CPULine
	mem  map[string]int64
	net  map[string]stats.NetStamp
	disk map[string]stats.DiskStamp
}

// parseStream reads the protocol from r and stores complete sections until r ends.
// All CPUs (cpu, cpu0, cpu1, ...) are always collected, so the display can toggle
// the per-core view with key 1 without a reconnect.
func parseStream(r io.Reader, host string, store StatsStore, onSection func()) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 4096), maxLineLen)
	s := sectionReader{host: host, store: store, onSection: onSection}
	for scanner.Scan() {
		s.line(strings.TrimSpace(scanner.Text()))
	}
	return scanner.Err()
}

// line processes one protocol line.
func (s *sectionReader) line(line string) {
	if strings.HasPrefix(line, "M ") {
		s.flush()
		s.mode = line
		return
	}
	switch s.mode {
	case ModeLoadAvg:
		if line != "" {
			load := ParseLoadAvg(line)
			s.load = &load
		}
	case ModeMemStats:
		s.addMem(line)
	case ModeNetStats:
		s.addNet(line)
	case ModeDiskStats:
		s.addDisk(line)
	case ModeCPUStats:
		for line != "" {
			var one string
			one, line, _ = strings.Cut(line, ";")
			s.addCPU(one)
		}
	}
}

func (s *sectionReader) addMem(line string) {
	mem, ok := ParseMemLine(line)
	if !ok {
		return
	}
	switch mem.Key {
	case "MemTotal", "MemFree", "SwapTotal", "SwapFree": // the ones the display uses
		if s.mem == nil {
			s.mem = make(map[string]int64, 4)
		}
		s.mem[mem.Key] = mem.Value
	}
}

func (s *sectionReader) addNet(line string) {
	net, err := ParseNetLine(line)
	if err != nil {
		return
	}
	if s.net == nil {
		s.net = make(map[string]stats.NetStamp)
	}
	s.net[net.Iface] = stats.NetStamp{B: net.B, Tb: net.Tb}
}

func (s *sectionReader) addDisk(line string) {
	d, err := ParseDiskLine(line)
	if err != nil {
		return
	}
	if s.disk == nil {
		s.disk = make(map[string]stats.DiskStamp)
	}
	s.disk[d.Device] = stats.DiskStamp{
		SectorsRead:  d.SectorsRead,
		SectorsWrite: d.SectorsWrite,
		IoTicks:      d.IoTicks,
	}
}

func (s *sectionReader) addCPU(line string) {
	if !strings.HasPrefix(line, "cpu") {
		return
	}
	cpu, err := ParseCPULine(line)
	if err != nil {
		return
	}
	if s.cpu == nil {
		s.cpu = make(map[string]CPULine)
	}
	if _, ok := s.cpu[cpu.Name]; ok {
		// The next sample has started without a marker in between.
		s.flush()
		s.cpu = make(map[string]CPULine)
	}
	s.cpu[cpu.Name] = cpu
}

// flush stores what the current section has collected. All counters of a section
// get the same timestamp.
func (s *sectionReader) flush() {
	now := float64(time.Now().UnixNano()) / 1e9
	switch {
	case s.load != nil:
		s.store.SetLoadAvg(s.host, *s.load)
	case s.mem != nil:
		s.store.SetMem(s.host, s.mem)
	case s.net != nil:
		for iface, n := range s.net {
			n.Stamp = now
			s.net[iface] = n
		}
		s.store.SetNet(s.host, s.net)
	case s.disk != nil:
		for dev, d := range s.disk {
			d.Stamp = now
			s.disk[dev] = d
		}
		s.store.SetDisk(s.host, s.disk)
	case s.cpu != nil:
		s.store.SetCPU(s.host, s.cpu)
	default:
		return // not in a section, or it was empty
	}
	s.load, s.mem, s.net, s.disk, s.cpu = nil, nil, nil, nil, nil
	s.onSection()
}
