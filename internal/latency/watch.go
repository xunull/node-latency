// Copyright (c) 2024 mihomo contributors / node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Watch mode: re-run latency probes on a fixed interval and print only
// state changes (alive↔dead, latency drift > threshold) so the user gets
// long-running monitoring without scrolling through 30 rows of "still 218ms"
// every 5 minutes. State of the watch is local to this package; the first
// tick is rendered by the caller (main.go) via WatchOptions.OnFirstTick so
// this file does not have to import the output package — and, more
// importantly, so the user can pipe watch output to a file and only the
// diffs land there, not the 30-row initial table.
//
// The loop respects ctx: ctrl-c cancels the in-flight RunAll (each probe
// already carries context.WithTimeout in runner.go) and exits within ~1s.
// Probe duration is measured and reported — if a single tick takes longer
// than the interval, ticks start to slip; if it takes longer than 2× the
// interval we fail-fast with a usage hint instead of silently running at
// ½ the configured cadence.

package latency

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/xunull/node-latency/internal/notify"

	C "github.com/metacubex/mihomo/constant"
)

// Watch symbols are named constants instead of string literals scattered
// through the file. Anyone changing the arrow glyph or time format touches
// one place. See /plan-eng-review issue 2.2.
const (
	watchArrowDown     = "↓"
	watchArrowUp       = "↑"
	watchArrowDownRight = "↘"
	watchHeartbeatOpen  = "—"
	watchHeartbeatClose = "—"

	watchTimeFormat      = "15:04:05"
	watchHeartbeatFormat = "15:04"
)

// defaultDegradationPct matches the decision locked in D1: a latency change
// of more than 30% of the previous tick is reported. Set
// WatchOptions.DegradationPct to override.
const defaultDegradationPct = 30

// WatchOptions bundles the knobs a caller can tweak. Writer / ErrWriter /
// OnFirstTick all default to nil and are normalized in Watch(): nil Writer
// becomes os.Stdout, nil ErrWriter becomes os.Stderr, nil OnFirstTick
// means the first tick prints no banner (the caller's responsibility to
// render whatever baseline they want).
type WatchOptions struct {
	Config         Config
	Proxies        []C.Proxy
	Interval       time.Duration
	DegradationPct int
	HeartbeatTicks int

	// DesktopNotify: when true, fire OS-level notifications on
	// died/recovered/degraded. Heartbeats are silent. Cooldown is
	// 5 min per name and lives in the notify package.
	DesktopNotify bool

	Writer      io.Writer
	ErrWriter   io.Writer
	OnFirstTick func(results []RunResult)
}

// WatchEvent is the diff output. R4 (eng review): one interface so the
// emission loop is a single `for ev := range events { fmt.Fprintln(w, ev) }`,
// not an if-else chain over four FPrintf calls. Adding a new event kind
// is a new struct + new constructor, no change to the loop.
type WatchEvent interface {
	Kind() string
	String() string
}

type eventDied struct {
	Name string
	Err  string
	At   time.Time
}

func (e eventDied) Kind() string { return "died" }
func (e eventDied) String() string {
	return fmt.Sprintf("%s %s died @ %s — %s",
		watchArrowDown, e.Name, e.At.Format(watchTimeFormat), e.Err)
}

type eventRecovered struct {
	Name string
	At   time.Time
}

func (e eventRecovered) Kind() string { return "recovered" }
func (e eventRecovered) String() string {
	return fmt.Sprintf("%s %s recovered @ %s",
		watchArrowUp, e.Name, e.At.Format(watchTimeFormat))
}

type eventDegraded struct {
	Name    string
	Old     uint16
	New     uint16
	Pct     int
	At      time.Time
}

func (e eventDegraded) Kind() string { return "degraded" }
func (e eventDegraded) String() string {
	return fmt.Sprintf("%s %s latency %d→%d ms (%+d%%) @ %s",
		watchArrowDownRight, e.Name, e.Old, e.New, e.Pct, e.At.Format(watchTimeFormat))
}

type eventHeartbeat struct {
	At      time.Time
	Alive   int
	Total   int
	QuietTicks int
}

func (e eventHeartbeat) Kind() string { return "heartbeat" }
func (e eventHeartbeat) String() string {
	return fmt.Sprintf("%s %s %d/%d alive, no changes for %d ticks %s",
		watchHeartbeatOpen, e.At.Format(watchHeartbeatFormat),
		e.Alive, e.Total, e.QuietTicks, watchHeartbeatClose)
}

// prevState is the diff tracker. R2: ticksSinceLastEvent resets every time
// an event is emitted, so the heartbeat cadence is "N ticks of quiet after
// the last event", not "N ticks from start".
type prevState struct {
	rows                map[string]RunResult
	ticksSinceLastEvent int
	ticksTotal          int
	eventsEmitted       int
}

func newPrevState() prevState {
	return prevState{rows: make(map[string]RunResult)}
}

// snapshot replaces the prev rows with the current results. Replacing (not
// merging) is the key invariant that prevents stale entries from leaking
// across subscription refreshes — a proxy that disappeared from the feed
// is gone from prev.rows on the next tick. See watch_state_test.go.
func (p *prevState) snapshot(results []RunResult) {
	p.rows = make(map[string]RunResult, len(results))
	for _, r := range results {
		p.rows[r.Name] = r
	}
}

// Watch runs the probe in a loop. It returns nil on clean shutdown (context
// cancel, including ctrl-c) and a non-nil error only on the fail-fast path
// (probe took > 2× interval, R1).
func Watch(ctx context.Context, opts WatchOptions) error {
	if opts.Interval <= 0 {
		return fmt.Errorf("watch interval must be > 0, got %v", opts.Interval)
	}
	if opts.DegradationPct == 0 {
		opts.DegradationPct = defaultDegradationPct
	}
	w := opts.Writer
	if w == nil {
		w = os.Stdout
	}
	ew := opts.ErrWriter
	if ew == nil {
		ew = os.Stderr
	}

	prev := newPrevState()
	firstTick := true
	// R7: time.NewTicker avoids the per-tick Timer allocation that
	// time.After leaks on Go 1.20 (we pin to 1.20 per go.mod).
	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	for {
		// R3: ctx is checked both at the top of the loop and in the
		// select below so ctrl-c during a probe exits within ~1s.
		if err := ctx.Err(); err != nil {
			printSummary(ew, &prev)
			return nil
		}

		probeStart := time.Now()
		results := RunAll(ctx, opts.Proxies, opts.Config)
		probeDur := time.Since(probeStart)

		// R1: probe-slip detection. If we can't keep up with the
		// interval, the watch falls behind silently; tell the user.
		if probeDur > 2*opts.Interval {
			printSummary(ew, &prev)
			return fmt.Errorf("probe took %s, exceeds 2x interval %s; reduce -concurrency or extend -watch interval",
				probeDur, opts.Interval)
		}
		if probeDur > opts.Interval {
			fmt.Fprintf(ew, "warn: probe took %s, exceeds interval %s; ticks are slipping\n",
				probeDur, opts.Interval)
		}

		if firstTick {
			if opts.OnFirstTick != nil {
				opts.OnFirstTick(results)
			}
			firstTick = false
		} else {
			events := diffEvents(prev.rows, results, opts.DegradationPct)
			emitEvents(w, events)
			if opts.DesktopNotify {
				notifyEvents(events, ew)
			}
			prev.eventsEmitted += len(events)
			if len(events) > 0 {
				// R2: reset on event, not on every tick.
				prev.ticksSinceLastEvent = 0
			} else {
				prev.ticksSinceLastEvent++
			}
			if opts.HeartbeatTicks > 0 && prev.ticksSinceLastEvent == opts.HeartbeatTicks {
				alive, total := countAlive(results)
				emitEvents(w, []WatchEvent{eventHeartbeat{
					At:        time.Now(),
					Alive:     alive,
					Total:     total,
					QuietTicks: opts.HeartbeatTicks,
				}})
				prev.eventsEmitted++
				prev.ticksSinceLastEvent = 0
			}
		}

		prev.snapshot(results)
		prev.ticksTotal++

		select {
		case <-ctx.Done():
			printSummary(ew, &prev)
			return nil
		case <-ticker.C:
		}
	}
}

// diffEvents computes state changes between prev and cur. Returns events in
// the order they appear in cur. New nodes in cur (no prev entry) and nodes
// that disappeared from cur (still in prev but not in cur) are silently
// ignored — see the design doc Open Questions #1 and #2.
func diffEvents(prev map[string]RunResult, cur []RunResult, thresholdPct int) []WatchEvent {
	var events []WatchEvent
	now := time.Now()
	for _, r := range cur {
		p, ok := prev[r.Name]
		if !ok {
			// new node, or appeared in cur while not in prev
			continue
		}
		if r.Alive != p.Alive {
			if r.Alive {
				events = append(events, eventRecovered{Name: r.Name, At: now})
			} else {
				events = append(events, eventDied{Name: r.Name, Err: r.Error, At: now})
			}
			continue
		}
		if r.Alive && p.Delay > 0 {
			delta := int(r.Delay) - int(p.Delay)
			if delta <= 0 {
				continue
			}
			// Avoid float math: compare (delta * 100) > (prev * thresholdPct).
			// This matches the spec: a 50ms → 65ms change is +30%, exactly
			// at threshold and must NOT fire; 50ms → 66ms is +32% and
			// must fire.
			if delta*100 > int(p.Delay)*thresholdPct {
				pct := delta * 100 / int(p.Delay)
				events = append(events, eventDegraded{
					Name: r.Name, Old: p.Delay, New: r.Delay, Pct: pct, At: now,
				})
			}
		}
	}
	return events
}

func emitEvents(w io.Writer, events []WatchEvent) {
	for _, ev := range events {
		fmt.Fprintln(w, ev.String())
	}
}

// notifyEvents dispatches a notification per state-change event. Called
// only when opts.DesktopNotify is true. Failure to dispatch is logged
// to errWriter but does not affect the watch loop. Heartbeat events
// are filtered out (D1).
func notifyEvents(events []WatchEvent, errWriter io.Writer) {
	for _, ev := range events {
		switch e := ev.(type) {
		case eventDied:
			if err := notify.Notify(e.Name,
				fmt.Sprintf("node-latency: %s died", e.Name),
				fmt.Sprintf("%s\nlast delay: -", e.Err)); err != nil {
				fmt.Fprintf(errWriter, "notify: %v\n", err)
			}
		case eventRecovered:
			if err := notify.Notify(e.Name,
				fmt.Sprintf("node-latency: %s recovered", e.Name),
				""); err != nil {
				fmt.Fprintf(errWriter, "notify: %v\n", err)
			}
		case eventDegraded:
			if err := notify.Notify(e.Name,
				fmt.Sprintf("node-latency: %s degraded", e.Name),
				fmt.Sprintf("%dms → %dms (+%d%%)", e.Old, e.New, e.Pct)); err != nil {
				fmt.Fprintf(errWriter, "notify: %v\n", err)
			}
		}
	}
}

func absDiffUint16(a, b uint16) uint16 {
	if a > b {
		return a - b
	}
	return b - a
}

func countAlive(results []RunResult) (alive, total int) {
	total = len(results)
	for _, r := range results {
		if r.Alive {
			alive++
		}
	}
	return
}

// printSummary is the exit footer for clean shutdown. The Success Criteria
// in the design doc specifies "watched N ticks, M changes seen" — that
// line is what we emit. Errors during a probe tick are not counted in
// "changes seen" (only diff events are); this matches what the user
// perceives as "things happened while I wasn't watching".
func printSummary(w io.Writer, p *prevState) {
	fmt.Fprintf(w, "— watched %d ticks, %d changes seen —\n",
		p.ticksTotal, p.eventsEmitted)
}
