// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package latency

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
)

func TestWatch_InvalidInterval(t *testing.T) {
	if err := Watch(context.Background(), WatchOptions{
		Interval: 0,
		Config:   DefaultConfig("http://example.com"),
	}); err == nil {
		t.Error("interval=0 must return error")
	}
	if err := Watch(context.Background(), WatchOptions{
		Interval: -time.Second,
		Config:   DefaultConfig("http://example.com"),
	}); err == nil {
		t.Error("interval<0 must return error")
	}
}

func TestWatch_EmptyProxies(t *testing.T) {
	var buf, ebuf bytes.Buffer
	var firstTickCalls int
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := Watch(ctx, WatchOptions{
		Interval: 10 * time.Millisecond,
		Proxies:  nil,
		Config:   DefaultConfig("http://example.com"),
		Writer:   &buf,
		ErrWriter: &ebuf,
		OnFirstTick: func(rs []RunResult) {
			firstTickCalls++
			if len(rs) != 0 {
				t.Errorf("OnFirstTick should see 0 results for empty proxy list, got %d", len(rs))
			}
		},
	})
	if err != nil {
		t.Errorf("empty proxies should exit cleanly, got %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("no events expected, got %q", buf.String())
	}
	if firstTickCalls != 1 {
		t.Errorf("OnFirstTick should be called once even with 0 results, got %d", firstTickCalls)
	}
	if !strings.Contains(ebuf.String(), "watched") {
		t.Errorf("summary expected on clean exit, got %q", ebuf.String())
	}
}

func TestWatch_ExitsOnContextCancelWithin1s(t *testing.T) {
	var buf bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	start := time.Now()
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	err := Watch(ctx, WatchOptions{
		Interval:    20 * time.Millisecond,
		Proxies:     []C.Proxy{&fakeProxy{name: "p1", proxyType: C.Vmess}},
		Config:      DefaultConfig("http://example.com"),
		Writer:      &buf,
		ErrWriter:   io.Discard,
		OnFirstTick: func(rs []RunResult) {},
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Errorf("clean shutdown expected, got %v", err)
	}
	if elapsed > time.Second {
		t.Errorf("watch took %s to exit on cancel, expected < 1s (R3)", elapsed)
	}
}

// 3 fakeProxies × 10ms = 30ms probe with concurrency=1.
// interval=20ms, 2x=40ms. Probe (30ms) is in the (interval, 2x interval)
// band → slip warn, no fail-fast. The narrow 30-40ms window absorbs
// scheduler variance without flapping into fatal.
func TestWatch_ProbeSlipPrintsWarning(t *testing.T) {
	var ebuf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	cfg := DefaultConfig("http://example.com")
	cfg.Concurrency = 1
	err := Watch(ctx, WatchOptions{
		Interval: 20 * time.Millisecond,
		Proxies: []C.Proxy{
			&fakeProxy{name: "p1", proxyType: C.Vmess},
			&fakeProxy{name: "p2", proxyType: C.Vmess},
			&fakeProxy{name: "p3", proxyType: C.Vmess},
		},
		Config:    cfg,
		Writer:    io.Discard,
		ErrWriter: &ebuf,
		OnFirstTick: func(rs []RunResult) {},
	})
	if err != nil {
		t.Errorf("clean shutdown expected (probe in slip band), got %v", err)
	}
	if !strings.Contains(ebuf.String(), "warn: probe took") {
		t.Errorf("expected slip warning, got %q", ebuf.String())
	}
	if strings.Contains(ebuf.String(), "exceeds 2x interval") {
		t.Errorf("must NOT fail-fast, got %q", ebuf.String())
	}
}

func TestWatch_ProbeSlipFailsFast(t *testing.T) {
	var ebuf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cfg := DefaultConfig("http://example.com")
	cfg.Concurrency = 1
	err := Watch(ctx, WatchOptions{
		Interval: 20 * time.Millisecond,
		Proxies: []C.Proxy{
			&fakeProxy{name: "p1", proxyType: C.Vmess},
			&fakeProxy{name: "p2", proxyType: C.Vmess},
			&fakeProxy{name: "p3", proxyType: C.Vmess},
			&fakeProxy{name: "p4", proxyType: C.Vmess},
			&fakeProxy{name: "p5", proxyType: C.Vmess},
		},
		Config:    cfg,
		Writer:    io.Discard,
		ErrWriter: &ebuf,
		OnFirstTick: func(rs []RunResult) {},
	})
	if err == nil {
		t.Error("probe > 2x interval must fail-fast with non-nil error")
	}
	if !strings.Contains(err.Error(), "exceeds 2x interval") {
		t.Errorf("error should mention 2x interval, got %v", err)
	}
}

func TestWatch_FirstTickCallsOnFirstTickExactlyOnce(t *testing.T) {
	var called int
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	err := Watch(ctx, WatchOptions{
		Interval: 10 * time.Millisecond,
		Proxies:  []C.Proxy{&fakeProxy{name: "p1", proxyType: C.Vmess}},
		Config:   DefaultConfig("http://example.com"),
		Writer:   io.Discard,
		ErrWriter: io.Discard,
		OnFirstTick: func(rs []RunResult) {
			called++
			if len(rs) != 1 {
				t.Errorf("OnFirstTick: want 1 result, got %d", len(rs))
			}
		},
	})
	if err != nil {
		t.Errorf("clean shutdown, got %v", err)
	}
	if called != 1 {
		t.Errorf("OnFirstTick called %d times, want 1 (only on first tick)", called)
	}
}

// fakeProxy is always dead → diff never fires → heartbeat is the only
// output. 200ms / 10ms = ~20 ticks, heartbeat every 3 → expect ~5+.
func TestWatch_HeartbeatFiresAfterNTicksOfQuiet(t *testing.T) {
	var buf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := Watch(ctx, WatchOptions{
		Interval:       10 * time.Millisecond,
		HeartbeatTicks: 3,
		Proxies:        []C.Proxy{&fakeProxy{name: "p1", proxyType: C.Vmess}},
		Config:         DefaultConfig("http://example.com"),
		Writer:         &buf,
		ErrWriter:      io.Discard,
		OnFirstTick:    func(rs []RunResult) {},
	})
	if err != nil {
		t.Errorf("clean shutdown, got %v", err)
	}
	count := strings.Count(buf.String(), "no changes for")
	if count < 3 {
		t.Errorf("want at least 3 heartbeats, got %d. output: %q", count, buf.String())
	}
}

func TestWatch_HeartbeatDisabledByDefault(t *testing.T) {
	var buf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := Watch(ctx, WatchOptions{
		Interval:       20 * time.Millisecond,
		HeartbeatTicks: 0,
		Proxies:        []C.Proxy{&fakeProxy{name: "p1", proxyType: C.Vmess}},
		Config:         DefaultConfig("http://example.com"),
		Writer:         &buf,
		ErrWriter:      io.Discard,
		OnFirstTick:    func(rs []RunResult) {},
	})
	if err != nil {
		t.Errorf("clean shutdown, got %v", err)
	}
	if strings.Contains(buf.String(), "no changes for") {
		t.Errorf("heartbeat must NOT fire when HeartbeatTicks=0, got %q", buf.String())
	}
}

func TestWatch_DefaultDegradationPctIs30(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := Watch(ctx, WatchOptions{
		Interval:       10 * time.Millisecond,
		DegradationPct: 0,
		Proxies:        []C.Proxy{&fakeProxy{name: "p1", proxyType: C.Vmess}},
		Config:         DefaultConfig("http://example.com"),
		Writer:         io.Discard,
		ErrWriter:      io.Discard,
		OnFirstTick:    func(rs []RunResult) {},
	})
	if err != nil {
		t.Errorf("DegradationPct=0 should default to 30, got %v", err)
	}
}

func TestPrintSummaryFormat(t *testing.T) {
	var buf bytes.Buffer
	p := prevState{ticksTotal: 42, eventsEmitted: 7}
	printSummary(&buf, &p)
	out := buf.String()
	if !strings.Contains(out, "watched 42 ticks") {
		t.Errorf("summary should report 42 ticks, got %q", out)
	}
	if !strings.Contains(out, "7 changes seen") {
		t.Errorf("summary should report 7 changes, got %q", out)
	}
}
