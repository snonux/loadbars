package app

import (
	"maps"
	"sync"

	"git.buetow.org/loadbars/internal/collector"
	"git.buetow.org/loadbars/internal/stats"
)

// Store holds current stats from all hosts and implements collector.StatsStore.
//
// Everything reachable from hosts is immutable: a setter replaces the whole
// HostStats of its host instead of changing it. Snapshot can therefore hand out
// the stored values without copying any of the per-CPU, per-interface or
// per-device maps.
type Store struct {
	mu    sync.Mutex
	hosts map[string]*stats.HostStats
	snap  map[string]*stats.HostStats // last snapshot; nil when hosts has changed since
}

// Compile-time interface satisfaction checks.
var _ stats.Source = (*Store)(nil)
var _ collector.StatsStore = (*Store)(nil)

// NewStore creates an empty store.
func NewStore() *Store {
	return &Store{hosts: make(map[string]*stats.HostStats)}
}

// SetLoadAvg sets the load average for the given host.
func (s *Store) SetLoadAvg(host string, load collector.LoadAvg) {
	s.update(host, func(h *stats.HostStats) {
		h.LoadAvg1, h.LoadAvg5, h.LoadAvg15 = load.Load1, load.Load5, load.Load15
	})
}

// SetCPU replaces the CPU counters of the given host.
func (s *Store) SetCPU(host string, cpu map[string]collector.CPULine) {
	s.update(host, func(h *stats.HostStats) { h.CPU = cpu })
}

// SetMem replaces the meminfo values of the given host.
func (s *Store) SetMem(host string, mem map[string]int64) {
	s.update(host, func(h *stats.HostStats) { h.Mem = mem })
}

// SetNet replaces the network counters of the given host.
func (s *Store) SetNet(host string, net map[string]stats.NetStamp) {
	s.update(host, func(h *stats.HostStats) { h.Net = net })
}

// SetDisk replaces the disk counters of the given host.
func (s *Store) SetDisk(host string, disk map[string]stats.DiskStamp) {
	s.update(host, func(h *stats.HostStats) { h.Disk = disk })
}

// Snapshot returns the current stats of all hosts. The result is shared and must
// not be modified; later updates of the store do not change it.
func (s *Store) Snapshot() map[string]*stats.HostStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snap == nil {
		s.snap = maps.Clone(s.hosts)
	}
	return s.snap
}

// update applies change to a copy of the host's stats and publishes the copy.
func (s *Store) update(host string, change func(*stats.HostStats)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := &stats.HostStats{}
	if cur := s.hosts[host]; cur != nil {
		*next = *cur
	}
	change(next)
	s.hosts[host] = next
	s.snap = nil
}
