// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package latency

import "testing"

func TestPrevState_InitialEmpty(t *testing.T) {
	p := newPrevState()
	if p.rows == nil {
		t.Error("rows must be initialized to non-nil map")
	}
	if len(p.rows) != 0 {
		t.Errorf("rows must start empty, got %d", len(p.rows))
	}
	if p.ticksSinceLastEvent != 0 {
		t.Errorf("ticksSinceLastEvent = %d, want 0", p.ticksSinceLastEvent)
	}
	if p.ticksTotal != 0 {
		t.Errorf("ticksTotal = %d, want 0", p.ticksTotal)
	}
	if p.eventsEmitted != 0 {
		t.Errorf("eventsEmitted = %d, want 0", p.eventsEmitted)
	}
}

func TestPrevState_SnapshotReplacesRows(t *testing.T) {
	p := newPrevState()
	p.snapshot([]RunResult{
		makeResult("a", true, 100, ""),
		makeResult("b", true, 50, ""),
	})
	if len(p.rows) != 2 {
		t.Fatalf("after first snapshot want 2 rows, got %d", len(p.rows))
	}
	p.snapshot([]RunResult{
		makeResult("a", true, 100, ""),
	})
	if len(p.rows) != 1 {
		t.Errorf("after second snapshot want 1 row, got %d", len(p.rows))
	}
	if _, ok := p.rows["b"]; ok {
		t.Error("stale 'b' must NOT be in prev.rows after second snapshot")
	}
}

// TestPrevState_SnapshotDoesNotAccumulateStale verifies the subscription
// refresh invariant: prev.rows is replaced (not merged) on each snapshot,
// so a proxy that disappeared from cur is gone from prev.rows on the next
// tick. Without this, prev.rows grows monotonically and keeps emitting
// diff events for proxies the user no longer cares about.
func TestPrevState_SnapshotDoesNotAccumulateStale(t *testing.T) {
	p := newPrevState()
	p.snapshot([]RunResult{
		makeResult("a", true, 100, ""),
		makeResult("b", true, 50, ""),
		makeResult("c", true, 75, ""),
	})
	if len(p.rows) != 3 {
		t.Fatalf("setup: want 3 rows, got %d", len(p.rows))
	}
	p.snapshot([]RunResult{
		makeResult("a", false, 0, "x"),
		makeResult("b", true, 50, ""),
	})
	if len(p.rows) != 2 {
		t.Errorf("after refresh want 2 rows, got %d (stale entries leaked)", len(p.rows))
	}
	if _, ok := p.rows["c"]; ok {
		t.Error("stale 'c' must NOT leak into prev.rows after refresh")
	}
}
