// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Regression tests for the tablewriter v1.1.4 ANSI-in-cell layout bug.
// Symptom: when a cell contains ANSI escape codes, every column
// separator after that cell lands at the wrong BYTE position
// (tablewriter uses visual width for column sizing but raw byte
// length for separator placement). Fix: never put ANSI in cell
// content. These tests guard against regressing that decision.

package output

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xunull/node-latency/internal/latency"
)

// pipeIndices returns the byte offsets of every '│' rune in s.
// This is what the user's eye tracks when scanning a table — if
// the offsets aren't consistent across rows, the columns are
// misaligned and the table is broken.
func pipeIndices(s string) []int {
	var out []int
	for i, r := range s {
		if r == '│' {
			out = append(out, i)
		}
	}
	return out
}

// TestRenderTable_PipePositionsAlignAcrossRows asserts that the
// column-separator pipes (│) land at the same byte offsets in every
// body row. The right border (last pipe) is allowed to vary because
// it sits flush against the widest ERROR cell. If the tablewriter
// v1.1.4 ANSI-in-cell bug ever comes back, the inner pipes will
// drift and this test will fail.
func TestRenderTable_PipePositionsAlignAcrossRows(t *testing.T) {
	results := []latency.RunResult{
		{Name: "hk-alive-01", Type: "Vmess", Delay: 50, Alive: true, Duration: 100},
		{Name: "us-dead-02", Type: "Trojan", Delay: 0, Alive: false, Duration: 5000,
			Error: "节点拒绝了连接 · 密码 / UUID / SNI 配错"},
		{Name: "jp-very-long-name-03", Type: "Hysteria2", Delay: 0, Alive: false, Duration: 5000,
			Error: "测试地址不可达 · 换 -test-url 试试;如果多次都这样,检查代理 IP / 端口是否可达"},
	}
	for _, noColor := range []bool{true, false} {
		t.Run("noColor="+boolStr(noColor), func(t *testing.T) {
			var buf bytes.Buffer
			if err := RenderTable(&buf, results, false, noColor); err != nil {
				t.Fatalf("RenderTable: %v", err)
			}
			lines := strings.Split(buf.String(), "\n")
			// Lines: [border, header, header-sep, body..., footer, blank, summary, ""]
			// We only check the body rows (lines[3..3+len(results)]).
			bodyStart := 3
			bodyEnd := bodyStart + len(results)
			if bodyEnd > len(lines) {
				t.Fatalf("not enough lines: got %d, want body through %d", len(lines), bodyEnd)
			}
			var refInner []int
			for i := bodyStart; i < bodyEnd; i++ {
				pos := pipeIndices(lines[i])
				inner := pos[:len(pos)-1] // exclude right border
				if refInner == nil {
					refInner = inner
					continue
				}
				if !equalInts(refInner, inner) {
					t.Errorf("row %d inner pipe positions %v differ from row %d %v\n  line %d: %q\n  line %d: %q",
						i, inner, bodyStart, refInner, bodyStart, lines[bodyStart], i, lines[i])
				}
			}
		})
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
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
