package app

import (
	"slices"
	"testing"

	"git.buetow.org/loadbars/internal/collector"
	"git.buetow.org/loadbars/internal/stats"
)

func TestStore_SectionsAreKeptSeparately(t *testing.T) {
	s := NewStore()
	s.SetDisk("host1", map[string]stats.DiskStamp{"sda": {SectorsRead: 1000, SectorsWrite: 2000, IoTicks: 50, Stamp: 1}})
	s.SetMem("host1", map[string]int64{"MemTotal": 7})
	s.SetNet("host1", map[string]stats.NetStamp{"eth0": {B: 8}})
	s.SetCPU("host1", map[string]collector.CPULine{"cpu": {User: 9}})
	s.SetLoadAvg("host1", collector.LoadAvg{Load1: "1", Load5: "2", Load15: "3"})
	s.SetMem("host2", map[string]int64{"MemTotal": 1})

	snap := s.Snapshot()
	h := snap["host1"]
	if len(snap) != 2 || h == nil {
		t.Fatalf("got hosts %v, want host1 and host2", snap)
	}
	want := stats.DiskStamp{SectorsRead: 1000, SectorsWrite: 2000, IoTicks: 50, Stamp: 1}
	if h.Disk["sda"] != want || h.Mem["MemTotal"] != 7 || h.Net["eth0"].B != 8 || h.CPU["cpu"].User != 9 ||
		h.LoadAvg1 != "1" || h.LoadAvg5 != "2" || h.LoadAvg15 != "3" {
		t.Errorf("sections mixed up: %+v", h)
	}
}

func TestStore_SnapshotIsNotChangedByUpdates(t *testing.T) {
	s := NewStore()
	s.SetDisk("host1", map[string]stats.DiskStamp{"sda": {SectorsRead: 100}, "sdb": {}})
	snap1 := s.Snapshot()

	s.SetDisk("host1", map[string]stats.DiskStamp{"sda": {SectorsRead: 999}})
	s.SetLoadAvg("host2", collector.LoadAvg{})

	if got := snap1["host1"].Disk["sda"].SectorsRead; got != 100 || len(snap1) != 1 {
		t.Errorf("snapshot was changed: sr=%d hosts=%d, want sr=100 hosts=1", got, len(snap1))
	}
	snap2 := s.Snapshot()
	if got := snap2["host1"].Disk; got["sda"].SectorsRead != 999 || len(got) != 1 || len(snap2) != 2 {
		t.Errorf("new snapshot is not current: %+v, %d hosts", got, len(snap2))
	}
}

func TestUniqueHosts(t *testing.T) {
	got := uniqueHosts([]string{"a", "b:root", "a", "b", "a:bob", "c"})
	if want := []string{"a", "b:root", "c"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
