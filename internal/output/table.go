// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// CLI table output for latency results. Wraps olekukonko/tablewriter so
// main.go stays focused on flag parsing + dispatch.
//
// Why a separate package: emitTable is non-trivial (CJK width, header
// toggling for debug timing) and main.go is in package main which Go
// test can't import. Pulling the formatter out is the only way to
// give it unit tests.

package output

import (
	"fmt"
	"io"

	"github.com/olekukonko/tablewriter"

	"github.com/xunull/node-latency/internal/latency"
)

// maxErrorRunes bounds the ERROR column so a long hint + message
// doesn't blow up the table. 60 runes is about half a typical 120-col
// terminal width with room for STATUS / NAME / TYPE / DELAY / DURATION.
const maxErrorRunes = 60

// Unicode markers used in the STATUS cell to differentiate ALIVE / DEAD
// at a glance. We deliberately do NOT use ANSI escape codes here:
// tablewriter v1.1.4 has a layout bug where ANSI bytes inside cell
// content are NOT stripped when computing the byte offset for the next
// column separator, so "│ [31mDEAD[0m │" lands 9 bytes to the right
// of "│ STATUS │" and every column after STATUS shifts. Visual
// markers sidestep the bug entirely; we can re-add color via a
// post-process pass on the rendered output later if desired.
const (
	statusAlive = "✓ALIVE" // U+2713 check mark
	statusDead  = "✗DEAD"  // U+2717 ballot x
)

// RenderTable writes a human-readable table of probe results to w.
// debugTiming adds the DIAL/FIRST/SECOND columns. noColor is
// currently a no-op (kept for forward-compat — if a future color path
// is added via post-process, this flag will suppress it).
func RenderTable(w io.Writer, results []latency.RunResult, debugTiming bool, noColor bool) error {
	tw := tablewriter.NewWriter(w)

	if debugTiming {
		tw.Header("STATUS", "NAME", "TYPE", "DELAY", "DIAL", "FIRST", "SECOND", "DURATION", "ERROR")
	} else {
		tw.Header("STATUS", "NAME", "TYPE", "DELAY (ms)", "DURATION (ms)", "ERROR")
	}

	for _, r := range results {
		status := formatStatus(r.Alive)
		errStr := truncateRunes(r.Error, maxErrorRunes)

		if debugTiming {
			tw.Append(
				status,
				r.Name,
				r.Type,
				fmt.Sprintf("%d", r.Delay),
				fmt.Sprintf("%d", r.DialMs),
				fmt.Sprintf("%d", r.FirstReqMs),
				fmt.Sprintf("%d", r.SecondReqMs),
				fmt.Sprintf("%d", r.Duration),
				errStr,
			)
		} else {
			tw.Append(
				status,
				r.Name,
				r.Type,
				fmt.Sprintf("%d", r.Delay),
				fmt.Sprintf("%d", r.Duration),
				errStr,
			)
		}
	}

	if err := tw.Render(); err != nil {
		return err
	}

	alive := 0
	for _, r := range results {
		if r.Alive {
			alive++
		}
	}
	_, err := fmt.Fprintf(w, "\n%d alive / %d total\n", alive, len(results))
	return err
}

// formatStatus returns the visual marker for the given alive state.
// See the tablewriter-v1.1.4-layout-bug note above for why we don't
// use ANSI codes here. The marker is a single rune-prefixed string so
// users can scan a column of statuses at a glance (✓ vs ✗).
func formatStatus(alive bool) string {
	if alive {
		return statusAlive
	}
	return statusDead
}

// truncateRunes returns s shortened to at most maxRunes runes,
// appending "..." if it was truncated. Counts by rune (not byte) so
// CJK and emoji stay whole. Used by RenderTable to bound the
// ERROR column width without slicing Chinese characters in half.
func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	// Reserve 3 runes for the "..." suffix.
	if maxRunes < 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}
