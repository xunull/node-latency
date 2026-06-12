// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Alignment regression tests. The original output package used
// olekukonko/tablewriter v1.1.4, whose width function (clipperhouse/
// displaywidth) does not coalesce regional indicator pairs. That made
// every pipe after a flag-emoji row land 2 cells left of where the
// non-flag rows put it. We confirmed this in production with the
// user's real subscription data. The hand-rolled renderer measures
// cell width with rivo/uniseg which DOES handle RI pair coalescing.
//
// These tests guard against regressing visual alignment by feeding
// in realistic mixed-content data (flag emojis + CJK + ASCII + CJK
// with fullwidth punctuation) and asserting every body row's column
// separator lands at the same VISUAL (not byte) position.

package output

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"github.com/xunull/node-latency/internal/latency"
)

const boxVert = '│'

func visualPipeIndices(s string) []int {
	// Walk grapheme clusters, not runes. A regional indicator pair
	// (e.g. "🇺🇸") is two runes but one grapheme, and uniseg.StringWidth
	// on the whole pair returns 2 (terminal renders 2 cells). Summing
	// uniseg.StringWidth per-rune would give 4 (2 + 2) — wrong. The
	// renderer's column-width math is grapheme-aware (it calls
	// uniseg.StringWidth on whole cell content) so the test must also
	// be grapheme-aware, or it would always falsely report misalignment.
	g := uniseg.NewGraphemes(s)
	var out []int
	vis := 0
	for g.Next() {
		cluster := g.Str()
		if len(cluster) > 0 {
			firstR, _ := utf8.DecodeRuneInString(cluster)
			if firstR == boxVert {
				out = append(out, vis)
			}
		}
		vis += uniseg.StringWidth(cluster)
	}
	return out
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func realWorldResults() []latency.RunResult {
	return []latency.RunResult{
		{Name: "🇺🇸美国AnyTLS-01|1.0x", Type: "AnyTLS", Delay: 218, Alive: true, Duration: 1453},
		{Name: "🇲🇾马来西亚AnyTLS-01|2.0x", Type: "AnyTLS", Delay: 406, Alive: true, Duration: 2462},
		{Name: "套餐到期：2027-06-11", Type: "Hysteria2", Delay: 377, Alive: true, Duration: 2956},
		{Name: "官网地址：云鸟.com", Type: "Vmess", Delay: 0, Alive: false, Duration: 1197,
			Error: "节点返回了非预期状态码 520"},
		{Name: "🇭🇰香港VLESS-XX|家宽测试", Type: "Vless", Delay: 388, Alive: true, Duration: 2451},
		{Name: "ascii-only-name", Type: "Vmess", Delay: 50, Alive: true, Duration: 100},
	}
}

func assertBodyRowsAlign(t *testing.T, output string) {
	t.Helper()
	lines := strings.Split(output, "\n")
	// Layout: [border, header, header-sep, body..., footer, "", summary, ""]
	bodyStart := 3
	bodyEnd := bodyStart
	for bodyEnd < len(lines) {
		l := lines[bodyEnd]
		first, _ := utf8.DecodeRuneInString(l)
		if l == "" || first != boxVert {
			break
		}
		bodyEnd++
	}
	if bodyEnd-bodyStart < 2 {
		t.Fatalf("need at least 2 body rows to compare alignment, got %d (lines=%d)",
			bodyEnd-bodyStart, len(lines))
	}
	ref := visualPipeIndices(lines[bodyStart])
	for i := bodyStart + 1; i < bodyEnd; i++ {
		pos := visualPipeIndices(lines[i])
		if !equalInts(ref, pos) {
			t.Errorf("row %d pipe positions %v differ from row %d %v\n  line %d: %q\n  line %d: %q",
				i, pos, bodyStart, ref, bodyStart, lines[bodyStart], i, lines[i])
		}
	}
}

func TestRenderTable_PipesAlignVisuallyWithFlagsAndCJK(t *testing.T) {
	for _, noColor := range []bool{true, false} {
		t.Run("noColor="+boolStr(noColor), func(t *testing.T) {
			var buf bytes.Buffer
			if err := RenderTable(&buf, realWorldResults(), false, noColor); err != nil {
				t.Fatalf("RenderTable: %v", err)
			}
			assertBodyRowsAlign(t, buf.String())
		})
	}
}

func TestRenderTable_PipesAlignVisuallyDebugTiming(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderTable(&buf, realWorldResults(), true, false); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	assertBodyRowsAlign(t, buf.String())
}

func TestRenderTable_PipesAlignVisuallyEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := RenderTable(&buf, nil, false, false); err != nil {
		t.Fatalf("RenderTable: %v", err)
	}
	if !strings.Contains(buf.String(), "0 alive / 0 total") {
		t.Errorf("empty results should still print the header and footer; got:\n%s", buf.String())
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
