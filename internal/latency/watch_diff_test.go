// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Pure-function tests for diffEvents and the small helpers (absDiffUint16,
// countAlive). These do not run Watch — they only exercise the diff path,
// which is the place the user actually perceives a regression: "the
// wrong event fired", "the boundary case fires / doesn't fire", "stale
// nodes leak into the diff". Keeping these as unit tests means each case
// is one line of setup and one assertion.

package latency

import (
	"strings"
	"testing"
)

func makeResult(name string, alive bool, delay uint16, err string) RunResult {
	return RunResult{
		Name:      name,
		Type:      "Vmess",
		Delay:     delay,
		Alive:     alive,
		Error:     err,
		ErrorCode: "test",
	}
}

func TestDiffEvents_AliveToDead(t *testing.T) {
	prev := map[string]RunResult{
		"a": makeResult("a", true, 100, ""),
	}
	cur := []RunResult{
		makeResult("a", false, 0, "节点拒绝连接"),
	}
	events := diffEvents(prev, cur, 30)
	if len(events) != 1 {
		t.Fatalf("want 1 event, got %d: %v", len(events), events)
	}
	if events[0].Kind() != "died" {
		t.Errorf("Kind = %q, want %q", events[0].Kind(), "died")
	}
	if !strings.Contains(events[0].String(), "a died") {
		t.Errorf("String should contain 'a died', got %q", events[0].String())
	}
	if !strings.Contains(events[0].String(), "节点拒绝连接") {
		t.Errorf("String should carry the error message, got %q", events[0].String())
	}
}

func TestDiffEvents_DeadToAlive(t *testing.T) {
	prev := map[string]RunResult{
		"a": makeResult("a", false, 0, "err"),
	}
	cur := []RunResult{
		makeResult("a", true, 100, ""),
	}
	events := diffEvents(prev, cur, 30)
	if len(events) != 1 {
		t.Fatalf("want 1 event, got %d", len(events))
	}
	if events[0].Kind() != "recovered" {
		t.Errorf("Kind = %q, want %q", events[0].Kind(), "recovered")
	}
	if !strings.Contains(events[0].String(), "a recovered") {
		t.Errorf("String = %q", events[0].String())
	}
}

func TestDiffEvents_AliveStableNoEvent(t *testing.T) {
	prev := map[string]RunResult{
		"a": makeResult("a", true, 100, ""),
	}
	cur := []RunResult{
		makeResult("a", true, 100, ""),
	}
	if events := diffEvents(prev, cur, 30); len(events) != 0 {
		t.Errorf("stable state must emit 0 events, got %v", events)
	}
}

func TestDiffEvents_AliveDegradedOverThreshold(t *testing.T) {
	// 50→66 = 16/50 = 32% integer floor; integer compare is strict >.
	prev := map[string]RunResult{
		"a": makeResult("a", true, 50, ""),
	}
	cur := []RunResult{
		makeResult("a", true, 66, ""),
	}
	events := diffEvents(prev, cur, 30)
	if len(events) != 1 {
		t.Fatalf("+32%% must fire, got %d events", len(events))
	}
	if events[0].Kind() != "degraded" {
		t.Errorf("Kind = %q, want %q", events[0].Kind(), "degraded")
	}
	if !strings.Contains(events[0].String(), "(+32%") {
		t.Errorf("String should report +32%%, got %q", events[0].String())
	}
}

func TestDiffEvents_AliveDegradedAtThreshold(t *testing.T) {
	// 50→65 = 15/50 = exactly 30%. Strict-greater-than must NOT fire.
	prev := map[string]RunResult{
		"a": makeResult("a", true, 50, ""),
	}
	cur := []RunResult{
		makeResult("a", true, 65, ""),
	}
	if events := diffEvents(prev, cur, 30); len(events) != 0 {
		t.Errorf("50→65 is exactly at threshold (30%%), must NOT fire, got %v", events)
	}
}

func TestDiffEvents_AliveDegradedUnderThreshold(t *testing.T) {
	// 100→120 = 20/100 = 20% < threshold. Must NOT fire.
	prev := map[string]RunResult{
		"a": makeResult("a", true, 100, ""),
	}
	cur := []RunResult{
		makeResult("a", true, 120, ""),
	}
	if events := diffEvents(prev, cur, 30); len(events) != 0 {
		t.Errorf("+20%% is under threshold, must NOT fire, got %v", events)
	}
}

func TestDiffEvents_DownwardChangeNotReported(t *testing.T) {
	cases := []struct {
		prev, cur uint16
	}{
		{747, 285},
		{779, 224},
		{50, 0},
	}
	for _, c := range cases {
		prev := map[string]RunResult{
			"a": makeResult("a", true, c.prev, ""),
		}
		cur := []RunResult{
			makeResult("a", true, c.cur, ""),
		}
		if events := diffEvents(prev, cur, 30); len(events) != 0 {
			t.Errorf("prev=%d cur=%d is downward change, must NOT fire degraded, got %v",
				c.prev, c.cur, events)
		}
	}
}

func TestDiffEvents_NewNodeInCurNoEvent(t *testing.T) {
	prev := map[string]RunResult{
		"a": makeResult("a", true, 100, ""),
	}
	cur := []RunResult{
		makeResult("a", true, 100, ""),
		makeResult("b", true, 50, ""),
	}
	if events := diffEvents(prev, cur, 30); len(events) != 0 {
		t.Errorf("new node 'b' (no prev) must not fire, got %v", events)
	}
}

func TestDiffEvents_DeadStaysDeadNoEvent(t *testing.T) {
	prev := map[string]RunResult{
		"a": makeResult("a", false, 0, "err1"),
	}
	cur := []RunResult{
		makeResult("a", false, 0, "err2"),
	}
	if events := diffEvents(prev, cur, 30); len(events) != 0 {
		t.Errorf("dead→dead (no state change) must NOT emit, got %v", events)
	}
}

func TestDiffEvents_MultipleNodesInOrder(t *testing.T) {
	prev := map[string]RunResult{
		"a": makeResult("a", true, 100, ""),
		"b": makeResult("b", true, 100, ""),
		"c": makeResult("c", false, 0, "err"),
	}
	cur := []RunResult{
		makeResult("c", true, 100, ""),
		makeResult("a", false, 0, "err"),
		makeResult("b", true, 100, ""),
	}
	events := diffEvents(prev, cur, 30)
	if len(events) != 2 {
		t.Fatalf("want 2 events (c recovered, a died), got %d: %v", len(events), events)
	}
	if !strings.Contains(events[0].String(), "c recovered") {
		t.Errorf("first event should be 'c recovered', got %q", events[0].String())
	}
	if !strings.Contains(events[1].String(), "a died") {
		t.Errorf("second event should be 'a died', got %q", events[1].String())
	}
}

func TestAbsDiffUint16(t *testing.T) {
	cases := []struct {
		a, b, want uint16
	}{
		{100, 50, 50},
		{50, 100, 50},
		{0, 0, 0},
		{65535, 0, 65535},
		{1000, 1000, 0},
	}
	for _, c := range cases {
		if got := absDiffUint16(c.a, c.b); got != c.want {
			t.Errorf("absDiffUint16(%d, %d) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestCountAlive(t *testing.T) {
	results := []RunResult{
		makeResult("a", true, 100, ""),
		makeResult("b", false, 0, "x"),
		makeResult("c", true, 50, ""),
	}
	alive, total := countAlive(results)
	if alive != 2 || total != 3 {
		t.Errorf("want 2/3, got %d/%d", alive, total)
	}
}
