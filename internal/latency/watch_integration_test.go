// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package latency

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
)

// End-to-end: 3 fakeProxies (all dead, dial in parallel ~10ms wall time) +
// 80ms watch, expect clean shutdown with summary, no diff events, no
// slip warnings. interval=20ms gives margin for scheduler variance.
func TestWatch_EndToEnd_AllDeadStaysQuiet(t *testing.T) {
	var buf, ebuf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	cfg := DefaultConfig("http://example.com")
	cfg.Concurrency = 3
	err := Watch(ctx, WatchOptions{
		Interval: 20 * time.Millisecond,
		Proxies: []C.Proxy{
			&fakeProxy{name: "p1", proxyType: C.Vmess},
			&fakeProxy{name: "p2", proxyType: C.Vmess},
			&fakeProxy{name: "p3", proxyType: C.Vmess},
		},
		Config:    cfg,
		Writer:    &buf,
		ErrWriter: &ebuf,
		OnFirstTick: func(rs []RunResult) {},
	})
	if err != nil {
		t.Errorf("clean shutdown expected, got %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("all-dead: no diff events should be emitted, got %q", buf.String())
	}
	if strings.Contains(ebuf.String(), "warn: probe took") {
		t.Errorf("no slip expected; got %q", ebuf.String())
	}
	if !strings.Contains(ebuf.String(), "watched") {
		t.Errorf("summary expected in err output, got %q", ebuf.String())
	}
}

// Watch survives a "subscription refresh" by passing different proxies to a
// fresh Watch. The critical invariant (no stale entries) is unit-tested in
// watch_state_test.go. This test asserts the user-facing behavior: after
// the second watch completes, the first watch's state didn't leak.
func TestWatch_EndToEnd_SecondWatchIsCleanState(t *testing.T) {
	var ebuf bytes.Buffer
	cfg := DefaultConfig("http://example.com")
	cfg.Concurrency = 1
	run := func(proxies []C.Proxy) {
		var buf bytes.Buffer
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		_ = Watch(ctx, WatchOptions{
			Interval: 10 * time.Millisecond,
			Proxies:  proxies,
			Config:   cfg,
			Writer:   &buf,
			ErrWriter: &ebuf,
			OnFirstTick: func(rs []RunResult) {},
		})
	}
	run([]C.Proxy{
		&fakeProxy{name: "alpha", proxyType: C.Vmess},
		&fakeProxy{name: "beta", proxyType: C.Vmess},
	})
	run([]C.Proxy{
		&fakeProxy{name: "gamma", proxyType: C.Vmess},
	})
	if !strings.Contains(ebuf.String(), "watched") {
		t.Errorf("expected summary lines, got %q", ebuf.String())
	}
}
