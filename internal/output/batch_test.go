// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Tests for batch renderer (RenderBatch) and summaryLine. The full
// per-section table is delegated to RenderTable which has its own
// tests in table_test.go; here we only assert the batch-specific
// shape: per-sub section headers, summary lines, and the failed-sub
// placeholder.

package output

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xunull/node-latency/internal/latency"
)

func TestSummaryLine_NormalCounts(t *testing.T) {
	results := []latency.RunResult{
		{Name: "a", Alive: true},
		{Name: "b", Alive: true},
		{Name: "c", Alive: false},
	}
	got := summaryLine("home", results)
	want := "home: 3 probes, 2 alive, 1 dead"
	if got != want {
		t.Errorf("summaryLine = %q, want %q", got, want)
	}
}

func TestSummaryLine_EmptyResultsR7SpecialCase(t *testing.T) {
	got := summaryLine("home", nil)
	want := "home: 0 probes (no proxies matched filter/type)"
	if got != want {
		t.Errorf("summaryLine = %q, want %q", got, want)
	}
}

func TestRenderBatch_PerSubSectionHeaders(t *testing.T) {
	results := []latency.BatchResult{
		{Source: "home", Results: []latency.RunResult{{Name: "h1", Type: "Vmess", Delay: 42, Alive: true, Duration: 65}}},
		{Source: "work", Results: []latency.RunResult{{Name: "w1", Type: "Trojan", Delay: 88, Alive: true, Duration: 120}}},
	}
	var buf bytes.Buffer
	if err := RenderBatch(&buf, results, false, true); err != nil {
		t.Fatalf("RenderBatch: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"━━ home ━━", "━━ work ━━", "h1", "w1"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestRenderBatch_FailedSourcePlaceholder(t *testing.T) {
	results := []latency.BatchResult{
		{Source: "home", Err: nil, Results: []latency.RunResult{{Name: "h1", Type: "Vmess", Delay: 42, Alive: true, Duration: 65}}},
		{Source: "broken", Err: errFake("fetch failed")},
		{Source: "empty", Results: nil},
	}
	var buf bytes.Buffer
	if err := RenderBatch(&buf, results, false, true); err != nil {
		t.Fatalf("RenderBatch: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "✗ broken (error: fetch failed)") {
		t.Errorf("failed-source placeholder missing in:\n%s", out)
	}
	if !strings.Contains(out, "empty: 0 probes (no proxies matched filter/type)") {
		t.Errorf("0-probes summary line missing in:\n%s", out)
	}
}

type errFake string

func (e errFake) Error() string { return string(e) }
