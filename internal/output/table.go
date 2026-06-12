// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// CLI table output for latency results. Hand-rolled renderer with borders,
// status markers, and East-Asian-width-aware column sizing.
//
// Why hand-rolled: the obvious library, olekukonko/tablewriter v1.1.4,
// measures cell width via clipperhouse/displaywidth which does NOT
// coalesce regional indicator pairs ("🇺🇸" = two Regional_Indicator runes).
// displaywidth counts each RI as 2 cells, so a US-flag emoji comes out
// as 4 cells in column-width math while the terminal renders the flag
// as a single 2-cell glyph. That makes every pipe after a flag-emoji
// row land 2 cells left of where the non-flag rows put it. We hit
// this in production data and confirmed: the only safe fix is to
// measure width with a library that handles grapheme clusters.
// github.com/rivo/uniseg does.
//
// Why a separate package: this is non-trivial logic (CJK width, header
// toggling for debug timing, truncate-then-format) and main.go lives
// in package main which Go's `go test` cannot import. Pulling the
// formatter out is the only way to give it unit tests.

package output

import (
	"fmt"
	"io"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/xunull/node-latency/internal/latency"
)

const maxErrorRunes = 60

const (
	statusAlive = "✓ALIVE" // U+2713 check mark
	statusDead  = "✗DEAD"  // U+2717 ballot x
)

// RenderTable writes a human-readable table of probe results to w.
// debugTiming adds the DIAL/FIRST/SECOND columns. noColor is currently
// a no-op (kept for forward-compat — if a future color path is added
// via post-process, this flag will suppress it).
func RenderTable(w io.Writer, results []latency.RunResult, debugTiming bool, noColor bool) error {
	_ = noColor
	cols := buildColumns(results, debugTiming)
	if len(cols) == 0 {
		return nil
	}
	for i := range cols {
		cols[i].width = measureColumnWidth(cols[i])
	}
	writeBorder(w, "┌", "┬", "┐", "─", cols)
	writeRow(w, cols, func(i int) string { return cols[i].header })
	writeBorder(w, "├", "┼", "┤", "─", cols)
	for row := 0; row < len(results); row++ {
		writeRow(w, cols, func(i int) string { return cols[i].cells[row] })
	}
	writeBorder(w, "└", "┴", "┘", "─", cols)
	_, err := fmt.Fprintf(w, "\n%d alive / %d total\n", countAlive(results), len(results))
	return err
}

// formatStatus returns the visual marker for the given alive state.
// We deliberately do NOT use ANSI color codes in the STATUS cell
// because the renderer is plain text and any escape sequence would
// add byte length without adding visual width, throwing off the
// column-width math. The marker is a single rune-prefixed string so
// users can scan a column of statuses at a glance (✓ vs ✗).
func formatStatus(alive bool) string {
	if alive {
		return statusAlive
	}
	return statusDead
}

// truncateRunes returns s shortened to at most maxRunes runes,
// appending "..." if it was truncated. Counts by rune (not byte) so
// CJK and emoji stay whole. Used to bound the ERROR column width
// without slicing Chinese characters in half.
func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes < 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

type column struct {
	header string
	cells  []string
	width  int
}

func buildColumns(results []latency.RunResult, debugTiming bool) []column {
	var headers []string
	if debugTiming {
		headers = []string{"STATUS", "NAME", "TYPE", "DELAY", "DIAL", "FIRST", "SECOND", "DURATION", "ERROR"}
	} else {
		headers = []string{"STATUS", "NAME", "TYPE", "DELAY (ms)", "DURATION (ms)", "ERROR"}
	}
	cols := make([]column, len(headers))
	for i, h := range headers {
		cols[i] = column{header: h, cells: make([]string, 0, len(results))}
	}
	for _, r := range results {
		cells := make([]string, len(headers))
		cells[0] = formatStatus(r.Alive)
		cells[1] = r.Name
		cells[2] = r.Type
		errStr := truncateRunes(r.Error, maxErrorRunes)
		if debugTiming {
			cells[3] = fmt.Sprintf("%d", r.Delay)
			cells[4] = fmt.Sprintf("%d", r.DialMs)
			cells[5] = fmt.Sprintf("%d", r.FirstReqMs)
			cells[6] = fmt.Sprintf("%d", r.SecondReqMs)
			cells[7] = fmt.Sprintf("%d", r.Duration)
			cells[8] = errStr
		} else {
			cells[3] = fmt.Sprintf("%d", r.Delay)
			cells[4] = fmt.Sprintf("%d", r.Duration)
			cells[5] = errStr
		}
		for i, c := range cells {
			cols[i].cells = append(cols[i].cells, c)
		}
	}
	return cols
}

func measureColumnWidth(c column) int {
	w := uniseg.StringWidth(c.header)
	for _, cell := range c.cells {
		if cw := uniseg.StringWidth(cell); cw > w {
			w = cw
		}
	}
	return w
}

func writeBorder(w io.Writer, left, mid, right, fill string, cols []column) {
	var sb strings.Builder
	sb.WriteString(left)
	for i, c := range cols {
		sb.WriteString(strings.Repeat(fill, c.width+2))
		if i < len(cols)-1 {
			sb.WriteString(mid)
		}
	}
	sb.WriteString(right)
	fmt.Fprintln(w, sb.String())
}

func writeRow(w io.Writer, cols []column, get func(int) string) {
	var sb strings.Builder
	sb.WriteString("│")
	for i, c := range cols {
		sb.WriteString(" ")
		content := get(i)
		sb.WriteString(content)
		pad := c.width - uniseg.StringWidth(content)
		if pad > 0 {
			sb.WriteString(strings.Repeat(" ", pad))
		}
		sb.WriteString(" │")
	}
	fmt.Fprintln(w, sb.String())
}

func countAlive(results []latency.RunResult) int {
	n := 0
	for _, r := range results {
		if r.Alive {
			n++
		}
	}
	return n
}
