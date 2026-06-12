// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package output

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xunull/node-latency/internal/latency"
)

func TestRenderTable_Basic(t *testing.T) {
	results := []latency.RunResult{
		{Name: "hk-01", Type: "Vmess", Delay: 42, Alive: true, Duration: 65},
		{Name: "us-02", Type: "Trojan", Delay: 158, Alive: true, Duration: 201},
		{Name: "dead-1", Type: "Shadowsocks", Delay: 0, Alive: false, Duration: 5001,
			Error: "dial: no such host"},
	}
	var buf bytes.Buffer
	if err := RenderTable(&buf, results, false, true); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	out := buf.String()

	// Header is present.
	if !strings.Contains(out, "STATUS") {
		t.Errorf("missing STATUS header in:\n%s", out)
	}
	if !strings.Contains(out, "NAME") {
		t.Errorf("missing NAME header")
	}
	// ALIVE / DEAD labels appear.
	if !strings.Contains(out, "ALIVE") {
		t.Errorf("missing ALIVE label")
	}
	if !strings.Contains(out, "DEAD") {
		t.Errorf("missing DEAD label")
	}
	// Each row's data is rendered.
	for _, want := range []string{"hk-01", "us-02", "dead-1", "Vmess", "Trojan", "Shadowsocks"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output", want)
		}
	}
	// Footer counts.
	if !strings.Contains(out, "2 alive / 3 total") {
		t.Errorf("missing alive/total footer")
	}
}

func TestRenderTable_NoColorStripsANSI(t *testing.T) {
	// After the tablewriter-v1.1.4 layout bug fix, the output is
	// always ANSI-free (we use unicode symbols instead). The noColor
	// flag is currently a no-op kept for forward-compat.
	results := []latency.RunResult{
		{Name: "n1", Type: "Vmess", Delay: 50, Alive: true, Duration: 100},
		{Name: "n2", Type: "Vmess", Delay: 0, Alive: false, Duration: 5000},
	}
	var buf bytes.Buffer
	if err := RenderTable(&buf, results, false, true); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Errorf("output should be ANSI-free, got:\n%s", out)
	}
}

func TestRenderTable_OutputIsAlwaysANSI_free(t *testing.T) {
	// Regression for the tablewriter-v1.1.4 layout bug: we used to
	// inject ANSI codes into the STATUS cell, which made every
	// column after STATUS shift right by 9 bytes (the ANSI escape
	// length). The fix is to never put ANSI in cell content; this
	// test guards against regressing back to that.
	results := []latency.RunResult{
		{Name: "n1", Type: "Vmess", Delay: 50, Alive: true, Duration: 100},
		{Name: "n2", Type: "Vmess", Delay: 0, Alive: false, Duration: 5000},
	}
	for _, noColor := range []bool{true, false} {
		var buf bytes.Buffer
		if err := RenderTable(&buf, results, false, noColor); err != nil {
			t.Fatalf("RenderTable (noColor=%v): %v", noColor, err)
		}
		out := buf.String()
		if strings.Contains(out, "\x1b[") {
			t.Errorf("noColor=%v: output should be ANSI-free, got:\n%s", noColor, out)
		}
	}
}

func TestRenderTable_StatusUsesVisualMarkers(t *testing.T) {
	// The STATUS cell should contain a visible marker (✓ or ✗)
	// so users can scan the column at a glance.
	results := []latency.RunResult{
		{Name: "n1", Type: "Vmess", Delay: 50, Alive: true, Duration: 100},
		{Name: "n2", Type: "Vmess", Delay: 0, Alive: false, Duration: 5000},
	}
	var buf bytes.Buffer
	if err := RenderTable(&buf, results, false, false); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "✓ALIVE") {
		t.Errorf("missing ✓ALIVE marker, got:\n%s", out)
	}
	if !strings.Contains(out, "✗DEAD") {
		t.Errorf("missing ✗DEAD marker, got:\n%s", out)
	}
}

func TestRenderTable_DebugTimingAddsColumns(t *testing.T) {
	results := []latency.RunResult{
		{Name: "n1", Type: "Vmess", Delay: 50, DialMs: 30, FirstReqMs: 20, SecondReqMs: 15, Duration: 100, Alive: true},
	}
	var buf bytes.Buffer
	if err := RenderTable(&buf, results, true, true); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	out := buf.String()
	// debug-timing header has DIAL/FIRST/SECOND columns.
	for _, want := range []string{"DIAL", "FIRST", "SECOND"} {
		if !strings.Contains(out, want) {
			t.Errorf("debug-timing missing column %q in:\n%s", want, out)
		}
	}
	// Sanity: the standard header (ms) suffix isn't present in
	// debug-timing mode (per the implementation's two branches).
	if strings.Contains(out, "DELAY (ms)") {
		t.Errorf("debug-timing mode should not include 'DELAY (ms)' header")
	}
}

func TestRenderTable_LongErrorTruncatedByRune(t *testing.T) {
	// 100-char Chinese error message. Should be truncated to 60 runes + "...".
	longErr := strings.Repeat("错", 100)
	results := []latency.RunResult{
		{Name: "n1", Type: "Vmess", Delay: 0, Alive: false, Duration: 5000, Error: longErr},
	}
	var buf bytes.Buffer
	if err := RenderTable(&buf, results, false, true); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	out := buf.String()
	// Look for the truncated version. tablewriter pads columns so we
	// check for substring presence rather than exact match.
	want := strings.Repeat("错", 57) + "..."
	if !strings.Contains(out, want) {
		t.Errorf("expected truncated error %q in output, got:\n%s", want, out)
	}
	// And the untruncated version should NOT be there.
	if strings.Contains(out, longErr) {
		t.Errorf("full 100-char error should not appear in output")
	}
}

func TestRenderTable_EmptyResults(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderTable(&buf, nil, false, true); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	out := buf.String()
	// Header still renders, footer says 0/0.
	if !strings.Contains(out, "STATUS") {
		t.Errorf("empty results: missing header")
	}
	if !strings.Contains(out, "0 alive / 0 total") {
		t.Errorf("empty results: missing 0/0 footer, got:\n%s", out)
	}
}

func TestRenderTable_ChineseNameInErrorColumn(t *testing.T) {
	// Regression: CJK characters in the ERROR column should not throw
	// off column alignment. The exact alignment is hard to assert
	// from a string match, but we can verify the strings appear in
	// the right relative position.
	results := []latency.RunResult{
		{Name: "a", Type: "Vmess", Delay: 50, Alive: true, Duration: 100},
		{Name: "bb", Type: "Vmess", Delay: 0, Alive: false, Duration: 5000,
			Error: "测试地址不可达 · 节点通了,但 -test-url 不可达"},
		{Name: "ccc", Type: "Vmess", Delay: 0, Alive: false, Duration: 5000,
			Error: "节点拒绝了连接 · 密码 / UUID 配错"},
	}
	var buf bytes.Buffer
	if err := RenderTable(&buf, results, false, true); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "测试地址不可达") {
		t.Errorf("CJK error not rendered")
	}
	if !strings.Contains(out, "节点拒绝了连接") {
		t.Errorf("second CJK error not rendered")
	}
	// All three rows should be present.
	if !strings.Contains(out, "1 alive / 3 total") {
		t.Errorf("footer wrong")
	}
}

func TestTruncateRunes(t *testing.T) {
	tests := []struct {
		name  string
		input string
		max   int
		want  string
	}{
		{"shorter than max", "hello", 10, "hello"},
		{"exact max", "hello", 5, "hello"},
		{"truncate ASCII", "hello world", 8, "hello..."},
		{"CJK fits", "你好世界", 10, "你好世界"},
		{"CJK truncates by rune", "你好世界这是一个测试", 6, "你好世..."},
		{"empty", "", 10, ""},
		{"max less than 3", "abcdef", 2, "ab"}, // can't fit "..." in 2 chars
		{"max 3 yields just ...", "abcdef", 3, "..."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateRunes(tc.input, tc.max)
			if got != tc.want {
				t.Errorf("truncateRunes(%q, %d) = %q, want %q", tc.input, tc.max, got, tc.want)
			}
		})
	}
}

func TestFormatStatus(t *testing.T) {
	tests := []struct {
		name  string
		alive bool
		want  string
	}{
		{"alive", true, "✓ALIVE"},
		{"dead", false, "✗DEAD"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := formatStatus(tc.alive)
			if got != tc.want {
				t.Errorf("formatStatus(%v) = %q, want %q", tc.alive, got, tc.want)
			}
		})
	}
}
