package collector

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/loadbars/internal/stats"
)

// fakeStore records every section it receives.
type fakeStore struct {
	mu   sync.Mutex
	load []LoadAvg
	cpu  []map[string]CPULine
	mem  []map[string]int64
	net  []map[string]stats.NetStamp
	disk []map[string]stats.DiskStamp
}

func (f *fakeStore) SetLoadAvg(_ string, l LoadAvg) { f.add(func() { f.load = append(f.load, l) }) }
func (f *fakeStore) SetCPU(_ string, m map[string]CPULine) {
	f.add(func() { f.cpu = append(f.cpu, m) })
}
func (f *fakeStore) SetMem(_ string, m map[string]int64) { f.add(func() { f.mem = append(f.mem, m) }) }
func (f *fakeStore) SetNet(_ string, m map[string]stats.NetStamp) {
	f.add(func() { f.net = append(f.net, m) })
}
func (f *fakeStore) SetDisk(_ string, m map[string]stats.DiskStamp) {
	f.add(func() { f.disk = append(f.disk, m) })
}
func (f *fakeStore) add(change func()) { f.mu.Lock(); defer f.mu.Unlock(); change() }

func TestParseStream_StoresCompleteSections(t *testing.T) {
	const in = `Welcome to the server: this is noise
M LOADAVG
1.0;0.5;0.2
M MEMSTATS
MemTotal: 100 kB
Buffers: 5 kB
MemFree: 40 kB
M NETSTATS
lo:b=1;tb=1;p=0;tp=0 e=0;te=0;d=0;td=0
eth0:b=2;tb=3;p=0;tp=0 e=0;te=0;d=0;td=0
M DISKSTATS
sda:rs=1;ws=2;rt=3;wt=4;io=5
M END
M CPUSTATS
cpu  2 0 0 8;cpu0 1 0 0 4;cpu1 1 0 0 4;
M END
M CPUSTATS
cpu  4 0 0 9
cpu0 4 0 0 9
intr 1 2 3
cpu  5 0 0 10
cpu0 5 0 0 10
M LOADAVG
2.0;0.5;0.2`
	var f fakeStore
	sections := 0
	if err := parseStream(strings.NewReader(in), "h", &f, func() { sections++ }); err != nil {
		t.Fatal(err)
	}
	if len(f.load) != 1 || f.load[0].Load1 != "1.0" { // the last section is incomplete
		t.Errorf("load = %+v", f.load)
	}
	if len(f.mem) != 1 || len(f.mem[0]) != 2 || f.mem[0]["MemFree"] != 40 {
		t.Errorf("mem = %+v", f.mem)
	}
	if len(f.net) != 1 || f.net[0]["eth0"].Tb != 3 || f.net[0]["eth0"].Stamp == 0 || f.net[0]["eth0"].Stamp != f.net[0]["lo"].Stamp {
		t.Errorf("net = %+v", f.net)
	}
	if len(f.disk) != 1 || f.disk[0]["sda"].IoTicks != 5 || f.disk[0]["sda"].Stamp == 0 {
		t.Errorf("disk = %+v", f.disk)
	}
	if len(f.cpu) != 3 || len(f.cpu[0]) != 3 || f.cpu[0]["cpu1"].Idle != 4 || f.cpu[1]["cpu"].User != 4 || f.cpu[2]["cpu0"].User != 5 {
		t.Errorf("cpu = %+v", f.cpu)
	}
	if sections != 7 {
		t.Errorf("onSection called %d times, want 7", sections)
	}
}

func TestParseStream_LongLines(t *testing.T) {
	// Hosts with hundreds of CPUs exceed the 64 KB limit of a default bufio.Scanner.
	var sb strings.Builder
	sb.WriteString("M CPUSTATS\ncpu 1 2 3 4;")
	for i := range 1024 {
		sb.WriteString("cpu" + strings.Repeat("1", 1+i%3) + " 123456789 123456789 123456789 123456789 123456789 123456789 123456789;")
	}
	sb.WriteString("\nM END\n")
	if err := parseStream(strings.NewReader(sb.String()), "h", &fakeStore{}, func() {}); err != nil {
		t.Error(err)
	}
}

func run(t *testing.T, store StatsStore, stall time.Duration, name string, args ...string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmdCtx, kill := context.WithCancel(ctx)
	defer kill()
	return runCommand(ctx, kill, exec.CommandContext(cmdCtx, name, args...), "h", store, stall)
}

func TestRunCommand_ReportsStderr(t *testing.T) {
	err := run(t, &fakeStore{}, 0, "bash", "-c", "echo Warning >&2; echo 'Permission denied (publickey).' >&2; exit 255")
	if err == nil || !strings.Contains(err.Error(), "h: Permission denied (publickey).") {
		t.Errorf("err = %v, want the last line of stderr", err)
	}
}

func TestRunCommand_KillsStalledCommand(t *testing.T) {
	var f fakeStore
	err := run(t, &f, 200*time.Millisecond, "bash", "-c", "echo M LOADAVG; echo '1;2;3'; echo M END; exec sleep 60")
	if err == nil || !strings.Contains(err.Error(), "no data") || len(f.load) != 1 {
		t.Errorf("err = %v with %d sections, want a stall after 1", err, len(f.load))
	}
}

func TestRunCommand_KillsCommandAfterReadError(t *testing.T) {
	// Endless line without a newline: must not wait for the command to exit by itself.
	err := run(t, &fakeStore{}, 0, "bash", "-c", "exec tr '\\0' x < /dev/zero")
	if err == nil || !strings.Contains(err.Error(), "token too long") {
		t.Errorf("err = %v, want a read error", err)
	}
}

func TestScript_DeliversAllSections(t *testing.T) {
	if _, err := os.Stat("/proc/diskstats"); err != nil {
		t.Skip("needs Linux")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &fakeStore{}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, "localhost", nil, f) }()
	time.Sleep(time.Second)
	cancel()
	if err := <-done; err != context.Canceled {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if len(f.load) != 1 || len(f.mem) != 1 || len(f.net) != 1 {
		t.Errorf("got %d load, %d mem, %d net sections, want 1 each", len(f.load), len(f.mem), len(f.net))
	}
	if f.mem[0]["MemTotal"] <= 0 || f.load[0].Load15 == "" {
		t.Errorf("mem = %v, load = %v", f.mem[0], f.load[0])
	}
	// One sample every 0.14s; fewer on a busy machine, but never a busy loop.
	if n := len(f.cpu); n < 2 || n > 9 {
		t.Errorf("got %d CPU samples in 1s, want about 7", n)
	}
	if f.cpu[0]["cpu"].Total() <= 0 || f.cpu[0]["cpu0"].Total() <= 0 {
		t.Errorf("cpu = %v", f.cpu[0])
	}
}

func TestScript_CopiesAreInSync(t *testing.T) {
	for _, path := range []string{"scriptdata/loadbars-remote.sh", "../../scripts/loadbars-remote.sh"} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, LinuxScript) {
			t.Errorf("%s differs from the embedded script", path)
		}
	}
}

func TestSplitHostUser(t *testing.T) {
	for in, want := range map[string][2]string{
		"web01":              {"web01", ""},
		"web01:root":         {"web01", "root"},
		"2001:db8::1":        {"2001:db8::1", ""},
		"[2001:db8::1]:root": {"2001:db8::1", "root"},
	} {
		if h, u := splitHostUser(in); h != want[0] || u != want[1] {
			t.Errorf("splitHostUser(%q) = %q, %q, want %q", in, h, u, want)
		}
	}
}

func BenchmarkParseStream(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("M CPUSTATS\n")
	for range 65 {
		sb.WriteString("cpu12 123456789 1234 12345678 1234567890 12345 0 12345 0 0 0;")
	}
	sb.WriteString("\nM END\n")
	b.ReportAllocs()
	for b.Loop() {
		_ = parseStream(strings.NewReader(sb.String()), "h", &fakeStore{}, func() {})
	}
}
