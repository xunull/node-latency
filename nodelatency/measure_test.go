// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package nodelatency

import (
	"context"
	"strings"
	"testing"
	"time"
)

// twoNodeSub is a plain (non-base64) URI list with two proxies. It sniffs as a
// "subscription" and exercises the full parse -> build -> run wiring. The hosts
// are unreachable, so with a tiny Timeout every probe fails fast (alive=false)
// — we assert plumbing (row count, fields), not real dial behavior.
const twoNodeSub = "ss://YWVzLTI1Ni1nY206dGVzdA==@a.invalid:1#node1\n" +
	"vmess://eyJ2IjoiMiIsInBzIjoibm9kZTIiLCJhZGQiOiJiLmludmFsaWQiLCJwb3J0IjoiNDQ0IiwiaWQiOiJiODMxMGJkMy0wMDAwLTAwMDAtMDAwMC0wMDAwMDAwMDAwMDAiLCJhaWQiOiIwIn0="

func fastOpts() Options {
	return Options{Timeout: 50 * time.Millisecond}
}

func TestMeasureBytes_AllRowsReturned(t *testing.T) {
	results, err := MeasureBytes(context.Background(), []byte(twoNodeSub), fastOpts())
	if err != nil {
		t.Fatalf("MeasureBytes: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("want 2 rows, got %d", len(results))
	}
	names := map[string]bool{}
	for _, r := range results {
		names[r.Name] = true
		// Unreachable hosts: every probe should be dead, never alive.
		if r.Alive {
			t.Errorf("row %q unexpectedly alive against an invalid host", r.Name)
		}
	}
	if !names["node1"] || !names["node2"] {
		t.Errorf("missing expected node names, got %v", names)
	}
}

func TestMeasureBytes_FilterApplied(t *testing.T) {
	opts := fastOpts()
	opts.Filter = "node1"
	results, err := MeasureBytes(context.Background(), []byte(twoNodeSub), opts)
	if err != nil {
		t.Fatalf("MeasureBytes: %v", err)
	}
	if len(results) != 1 || results[0].Name != "node1" {
		t.Fatalf("filter 'node1' should keep exactly node1, got %+v", results)
	}
}

func TestMeasureBytes_BadFilterRegex(t *testing.T) {
	opts := fastOpts()
	opts.Filter = "([" // invalid regex
	_, err := MeasureBytes(context.Background(), []byte(twoNodeSub), opts)
	if err == nil || !strings.HasPrefix(err.Error(), "filter:") {
		t.Fatalf("want filter: error for bad regex, got %v", err)
	}
}

func TestMeasureBytes_ParseError(t *testing.T) {
	// Not a valid subscription, YAML, or JSON proxy list.
	_, err := MeasureBytes(context.Background(), []byte("{ not valid"), fastOpts())
	if err == nil {
		t.Fatal("want an error for unparseable bytes, got nil")
	}
}

func TestConfigFromOptions_Defaults(t *testing.T) {
	cfg := configFromOptions(Options{})
	if cfg.TestURL != DefaultTestURL {
		t.Errorf("empty TestURL should default to DefaultTestURL, got %q", cfg.TestURL)
	}
	if cfg.Concurrency != 50 {
		t.Errorf("default Concurrency want 50, got %d", cfg.Concurrency)
	}
	if cfg.Timeout != 5*time.Second {
		t.Errorf("default Timeout want 5s, got %v", cfg.Timeout)
	}
	// The headline default: unified-delay stays true when Options.UnifiedDelay is nil.
	if !cfg.UnifiedDelay {
		t.Error("nil Options.UnifiedDelay must keep the default true (warm latency)")
	}
}

func TestConfigFromOptions_UnifiedDelayOptOut(t *testing.T) {
	off := false
	cfg := configFromOptions(Options{UnifiedDelay: &off})
	if cfg.UnifiedDelay {
		t.Error("UnifiedDelay=&false should set cold-connection measurement")
	}

	on := true
	if cfg := configFromOptions(Options{UnifiedDelay: &on}); !cfg.UnifiedDelay {
		t.Error("UnifiedDelay=&true should stay true")
	}
}

func TestConfigFromOptions_Overrides(t *testing.T) {
	cfg := configFromOptions(Options{
		TestURL:     "https://example.com/ping",
		Concurrency: 7,
		Timeout:     2 * time.Second,
		DebugTiming: true,
	})
	if cfg.TestURL != "https://example.com/ping" {
		t.Errorf("TestURL override lost, got %q", cfg.TestURL)
	}
	if cfg.Concurrency != 7 {
		t.Errorf("Concurrency override want 7, got %d", cfg.Concurrency)
	}
	if cfg.Timeout != 2*time.Second {
		t.Errorf("Timeout override want 2s, got %v", cfg.Timeout)
	}
	if !cfg.DebugTiming {
		t.Error("DebugTiming override lost")
	}
}
