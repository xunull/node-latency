// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Batch renderer for `-subname all` / comma-separated runs. One section
// per subscription: header, summary line, table, blank line. Failed
// sources (BatchResult.Err != nil) get a placeholder line in place of
// the table. Reuses the existing per-source RenderTable — zero new
// formatting code for the table itself.

package output

import (
	"fmt"
	"io"

	"github.com/xunull/node-latency/internal/latency"
)

// RenderBatch writes one section per BatchResult, in input order.
// Each section: "━━ <name> ━━" header, then either a per-sub table
// (success) or a "✗ <name> (error: ...)" placeholder (failure), then a
// blank line. Reuses RenderTable for the table — no new cell-format
// code.
func RenderBatch(w io.Writer, results []latency.BatchResult, debugTiming, noColor bool) error {
	_ = noColor
	for _, r := range results {
		if _, err := fmt.Fprintf(w, "━━ %s ━━\n", r.Source); err != nil {
			return err
		}
		if r.Err != nil {
			if _, err := fmt.Fprintf(w, "✗ %s (error: %v)\n\n", r.Source, r.Err); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintln(w, summaryLine(r.Source, r.Results)); err != nil {
			return err
		}
		if err := RenderTable(w, r.Results, debugTiming, noColor); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
	}
	return nil
}

// summaryLine produces "<name>: N probes, A alive, D dead" for normal
// results, or "<name>: 0 probes (no proxies matched filter/type)" when
// the source resolved successfully but the filter / type stripped every
// proxy. The 0-probes case is special-cased (R7) because "0/0/0" reads
// like the source is dead when really the user just over-filtered.
func summaryLine(name string, results []latency.RunResult) string {
	if len(results) == 0 {
		return fmt.Sprintf("%s: 0 probes (no proxies matched filter/type)", name)
	}
	alive := 0
	for _, r := range results {
		if r.Alive {
			alive++
		}
	}
	dead := len(results) - alive
	return fmt.Sprintf("%s: %d probes, %d alive, %d dead", name, len(results), alive, dead)
}
