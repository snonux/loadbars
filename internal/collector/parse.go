package collector

import (
	"fmt"
	"strconv"
	"strings"
)

// nextField returns the first whitespace-separated field of s and what follows it.
// Looping over it avoids the slice that strings.Fields allocates for every line.
func nextField(s string) (field, rest string) {
	s = strings.TrimLeft(s, " \t")
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

// ParseCPULine parses a /proc/stat line: "cpu 100 0 50 200 0 0 0 0 0 0" (name + 10 numbers).
// Older kernels may have fewer fields; missing ones are treated as 0.
func ParseCPULine(line string) (CPULine, error) {
	name, rest := nextField(line)
	field, rest := nextField(rest)
	if field == "" {
		return CPULine{}, fmt.Errorf("cpu line too short: %q", line)
	}
	var nums [10]int64
	for i := 0; i < len(nums) && field != ""; i++ {
		nums[i], _ = strconv.ParseInt(field, 10, 64)
		field, rest = nextField(rest)
	}
	return CPULine{
		Name:      name,
		User:      nums[0],
		Nice:      nums[1],
		System:    nums[2],
		Idle:      nums[3],
		Iowait:    nums[4],
		IRQ:       nums[5],
		SoftIRQ:   nums[6],
		Steal:     nums[7],
		Guest:     nums[8],
		GuestNice: nums[9],
	}, nil
}

// ParseMemLine parses a /proc/meminfo line: "MemTotal:       123456 kB".
func ParseMemLine(line string) (MemLine, bool) {
	key, rest, ok := strings.Cut(line, ":")
	if !ok || key == "" {
		return MemLine{}, false
	}
	num, _ := nextField(rest)
	v, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return MemLine{}, false
	}
	return MemLine{Key: key, Value: v}, true
}

// nextPair returns the first "key=value" pair of s, where pairs are separated by
// ";" or a space, and what follows it. An invalid value is returned as 0.
func nextPair(s string) (key string, value int64, rest string) {
	pair := s
	if i := strings.IndexAny(s, "; "); i >= 0 {
		pair, rest = s[:i], s[i+1:]
	}
	key, num, _ := strings.Cut(pair, "=")
	value, _ = strconv.ParseInt(num, 10, 64)
	return key, value, rest
}

// ParseNetLine parses a protocol net line: "eth0:b=0;tb=0;p=0;tp=0 e=0;te=0;d=0;td=0".
// There may be a space between first block (b,tb,p,tp) and second (e,te,d,td).
func ParseNetLine(line string) (NetLine, error) {
	iface, rest, ok := strings.Cut(line, ":")
	if !ok {
		return NetLine{}, fmt.Errorf("net line missing colon: %q", line)
	}
	net := NetLine{Iface: strings.TrimSpace(iface)}
	for rest != "" {
		var k string
		var v int64
		k, v, rest = nextPair(rest)
		switch k {
		case "b":
			net.B = v
		case "tb":
			net.Tb = v
		case "p":
			net.P = v
		case "tp":
			net.Tp = v
		case "e":
			net.E = v
		case "te":
			net.Te = v
		case "d":
			net.D = v
		case "td":
			net.Td = v
		}
	}
	return net, nil
}

// ParseLoadAvg parses "1.0;0.5;0.2" into Load1, Load5, Load15.
func ParseLoadAvg(line string) LoadAvg {
	load1, rest, _ := strings.Cut(line, ";")
	load5, load15, _ := strings.Cut(rest, ";")
	return LoadAvg{
		Load1:  strings.TrimSpace(load1),
		Load5:  strings.TrimSpace(load5),
		Load15: strings.TrimSpace(load15),
	}
}

// ParseDiskLine parses "device:rs=N;ws=N;rt=N;wt=N;io=N" from the M DISKSTATS section.
func ParseDiskLine(line string) (DiskLine, error) {
	device, rest, ok := strings.Cut(line, ":")
	if !ok {
		return DiskLine{}, fmt.Errorf("disk line missing colon: %q", line)
	}
	d := DiskLine{Device: strings.TrimSpace(device)}
	for rest != "" {
		var k string
		var v int64
		k, v, rest = nextPair(rest)
		switch k {
		case "rs":
			d.SectorsRead = v
		case "ws":
			d.SectorsWrite = v
		case "rt":
			d.ReadTicks = v
		case "wt":
			d.WriteTicks = v
		case "io":
			d.IoTicks = v
		}
	}
	return d, nil
}
