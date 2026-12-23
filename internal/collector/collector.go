package collector

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"git.buetow.org/loadbars/internal/config"
	"git.buetow.org/loadbars/internal/stats"
)

// stallTimeout is how long a remote host may stay silent, once it has sent data,
// before its connection is considered dead. CPU samples normally arrive every 0.14s.
const stallTimeout = 30 * time.Second

// exitGrace is how long a command may take to exit after closing its output, and
// how long its other pipes may stay open after it has exited.
const exitGrace = 5 * time.Second

// StatsStore is the interface for receiving parsed stats (implemented by app).
// Every call hands over one complete section. The maps belong to the store
// afterwards and are not modified by the collector anymore.
type StatsStore interface {
	SetLoadAvg(host string, load LoadAvg)
	SetCPU(host string, cpu map[string]CPULine)
	SetMem(host string, mem map[string]int64)
	SetNet(host string, net map[string]stats.NetStamp)
	SetDisk(host string, disk map[string]stats.DiskStamp)
}

// Run starts a collector for one host: runs the embedded remote script (local or over SSH)
// and parses the output stream into store. Host may be "host" or "host:user".
// It runs until ctx is cancelled or the command exits.
func Run(ctx context.Context, host string, cfg *config.Config, store StatsStore) error {
	hostKey, user := splitHostUser(host)
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if !isLocal(hostKey) {
		cmd := exec.CommandContext(cmdCtx, "ssh", sshArgs(hostKey, user, cfg.SSHOpts)...)
		return runCommand(ctx, cancel, cmd, hostKey, store, stallTimeout)
	}
	// Only Linux is supported for local monitoring.
	if st, err := os.Stat("/proc"); err != nil || !st.IsDir() {
		return fmt.Errorf("%s: local stats gathering requires Linux with /proc filesystem", hostKey)
	}
	return runCommand(ctx, cancel, exec.CommandContext(cmdCtx, "bash", "-s"), hostKey, store, 0)
}

// sshArgs builds the ssh command line that runs the script from stdin on hostKey.
func sshArgs(hostKey, user, sshOpts string) []string {
	args := []string{"-o", "StrictHostKeyChecking=no"}
	args = append(args, strings.Fields(sshOpts)...)
	if user != "" {
		args = append(args, "-l", user)
	}
	return append(args, hostKey, "bash -s")
}

// runCommand runs cmd with the embedded script on stdin and parses its output into
// store until the output ends. kill must cancel the context cmd was created with.
// With stall > 0, a command that sent data before is killed after being silent for
// that long.
func runCommand(ctx context.Context, kill context.CancelFunc, cmd *exec.Cmd, hostKey string, store StatsStore, stall time.Duration) error {
	stderr := &tailBuffer{}
	cmd.Stdin = bytes.NewReader(LinuxScript)
	cmd.Stderr = stderr
	cmd.WaitDelay = exitGrace // e.g. an ssh ControlMaster keeps stderr open forever
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("%s: %w", hostKey, err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", hostKey, err)
	}

	onSection := func() {}
	var stalled atomic.Bool
	if stall > 0 {
		watchdog := time.AfterFunc(stall, func() {
			stalled.Store(true)
			kill()
		})
		watchdog.Stop() // armed by the first section: logging in may take a while
		defer watchdog.Stop()
		onSection = func() { watchdog.Reset(stall) }
	}

	readErr := parseStream(stdout, hostKey, store, onSection)
	if readErr != nil {
		kill() // nobody reads the output anymore, so the command would block forever
	}
	graceTimer := time.AfterFunc(exitGrace, kill)
	defer graceTimer.Stop()
	waitErr := cmd.Wait()

	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case stalled.Load():
		return fmt.Errorf("%s: no data for %v", hostKey, stall)
	case readErr != nil:
		return fmt.Errorf("%s: read: %w", hostKey, readErr)
	case waitErr != nil:
		if msg := stderr.lastLine(); msg != "" {
			return fmt.Errorf("%s: %s (%w)", hostKey, msg, waitErr)
		}
		return fmt.Errorf("%s: %w", hostKey, waitErr)
	}
	return nil
}

// tailBuffer is an io.Writer that keeps only the end of what is written to it.
type tailBuffer struct{ buf []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	const limit = 1024
	t.buf = append(t.buf, p...)
	if n := len(t.buf) - limit; n > 0 {
		t.buf = append(t.buf[:0], t.buf[n:]...)
	}
	return len(p), nil
}

// lastLine returns the last non-empty line written.
func (t *tailBuffer) lastLine() string {
	s := strings.TrimSpace(string(t.buf))
	return strings.TrimSpace(s[strings.LastIndexByte(s, '\n')+1:])
}

// IsRemote reports whether host ("host" or "host:user") is monitored over SSH.
func IsRemote(host string) bool {
	return !isLocal(HostName(host))
}

// HostName returns the host part of "host" or "host:user".
func HostName(host string) string {
	h, _ := splitHostUser(host)
	return h
}

// splitHostUser splits "host:user" into (host, user). Without a user it returns
// (host, ""). IPv6 addresses contain colons themselves: they are written as they
// are without a user, and as "[address]:user" with one.
func splitHostUser(host string) (h, u string) {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") {
		if h, u, ok := strings.Cut(host[1:], "]"); ok {
			return h, strings.TrimSpace(strings.TrimPrefix(u, ":"))
		}
	}
	if strings.Count(host, ":") > 1 {
		return host, ""
	}
	h, u, _ = strings.Cut(host, ":")
	return strings.TrimSpace(h), strings.TrimSpace(u)
}

func isLocal(h string) bool {
	return h == "localhost" || h == "127.0.0.1"
}
