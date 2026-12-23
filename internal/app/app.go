package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"git.buetow.org/loadbars/internal/collector"
	"git.buetow.org/loadbars/internal/config"
	"git.buetow.org/loadbars/internal/display"
)

// Run starts the loadbars application: collectors and display.
// It blocks until the user quits (e.g. 'q' key).
func Run(cfg *config.Config) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	store := NewStore()

	var wg sync.WaitGroup
	for _, h := range uniqueHosts(cfg.Hosts) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runCollectorLoop(ctx, h, cfg, store)
		}()
	}

	err := display.Run(ctx, cfg, store)
	cancel()
	wg.Wait()
	return err
}

func runCollectorLoop(ctx context.Context, host string, cfg *config.Config, store *Store) {
	backoff := time.Second
	for {
		started := time.Now()
		err := collector.Run(ctx, host, cfg, store)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			// The stream ended cleanly, e.g. the SSH connection dropped: reconnect too.
			err = errors.New("connection closed")
		}
		fmt.Fprintf(os.Stderr, "!!! collector %s failed: %v\n", host, err)
		if !collector.IsRemote(host) {
			return
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second // the connection was healthy for a while; retry quickly
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

// uniqueHosts drops repeated hosts, e.g. one that is given as an argument and is
// also part of the cluster. Stats are kept per host name, so a second connection
// would only add load and mix two streams. The first entry wins.
func uniqueHosts(hosts []string) []string {
	seen := make(map[string]bool, len(hosts))
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if name := collector.HostName(h); !seen[name] {
			seen[name] = true
			out = append(out, h)
		}
	}
	return out
}
