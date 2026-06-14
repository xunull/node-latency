// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package latency

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"github.com/xunull/node-latency/internal/notify"
)

// notifyTestSink captures notify.Dispatch calls via the package's
// active Dispatcher swap. Reused by every watch-notify test.
type notifyTestSink struct {
	mu    sync.Mutex
	calls []notifyTestCall
}

type notifyTestCall struct {
	title string
	body  string
}

func (s *notifyTestSink) Dispatch(title, body string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, notifyTestCall{title: title, body: body})
	return nil
}

func (s *notifyTestSink) snapshot() []notifyTestCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]notifyTestCall, len(s.calls))
	copy(out, s.calls)
	return out
}

func installNotifySink(t *testing.T) *notifyTestSink {
	t.Helper()
	sink := &notifyTestSink{}
	notify.SetDispatcher(sink)
	notify.ResetState()
	t.Cleanup(func() {
		notify.SetDispatcher(notify.Real())
		notify.ResetState()
	})
	return sink
}

func TestNotifyEvents_DiedDispatches(t *testing.T) {
	sink := installNotifySink(t)
	var ebuf bytes.Buffer
	events := []WatchEvent{
		eventDied{Name: "alpha", Err: "dial: timeout", At: time.Now()},
	}
	notifyEvents(events, &ebuf)
	calls := sink.snapshot()
	if len(calls) != 1 {
		t.Fatalf("got %d dispatches, want 1", len(calls))
	}
	if calls[0].title != "node-latency: alpha died" {
		t.Errorf("title = %q, want %q", calls[0].title, "node-latency: alpha died")
	}
	if calls[0].body == "" {
		t.Errorf("body empty, want 'dial: timeout\\nlast delay: -'")
	}
}

func TestNotifyEvents_RecoveredDispatches(t *testing.T) {
	sink := installNotifySink(t)
	var ebuf bytes.Buffer
	events := []WatchEvent{
		eventRecovered{Name: "beta", At: time.Now()},
	}
	notifyEvents(events, &ebuf)
	calls := sink.snapshot()
	if len(calls) != 1 {
		t.Fatalf("got %d dispatches, want 1", len(calls))
	}
	if calls[0].title != "node-latency: beta recovered" {
		t.Errorf("title = %q, want %q", calls[0].title, "node-latency: beta recovered")
	}
}

func TestNotifyEvents_DegradedDispatches(t *testing.T) {
	sink := installNotifySink(t)
	var ebuf bytes.Buffer
	events := []WatchEvent{
		eventDegraded{Name: "gamma", Old: 50, New: 100, Pct: 100, At: time.Now()},
	}
	notifyEvents(events, &ebuf)
	calls := sink.snapshot()
	if len(calls) != 1 {
		t.Fatalf("got %d dispatches, want 1", len(calls))
	}
	if calls[0].title != "node-latency: gamma degraded" {
		t.Errorf("title = %q, want %q", calls[0].title, "node-latency: gamma degraded")
	}
	if calls[0].body != "50ms → 100ms (+100%)" {
		t.Errorf("body = %q, want %q", calls[0].body, "50ms → 100ms (+100%)")
	}
}

func TestNotifyEvents_HeartbeatNotDispatched(t *testing.T) {
	sink := installNotifySink(t)
	var ebuf bytes.Buffer
	events := []WatchEvent{
		eventHeartbeat{At: time.Now(), Alive: 5, Total: 5, QuietTicks: 5},
	}
	notifyEvents(events, &ebuf)
	if got := len(sink.snapshot()); got != 0 {
		t.Errorf("heartbeat dispatched %d notifications, want 0 (D1: heartbeats are silent)", got)
	}
}

func TestNotifyEvents_MixedBatchDispatchesAllNonHeartbeat(t *testing.T) {
	sink := installNotifySink(t)
	var ebuf bytes.Buffer
	events := []WatchEvent{
		eventDied{Name: "a", Err: "e1", At: time.Now()},
		eventRecovered{Name: "b", At: time.Now()},
		eventHeartbeat{At: time.Now(), Alive: 2, Total: 3, QuietTicks: 4},
		eventDegraded{Name: "c", Old: 50, New: 80, Pct: 60, At: time.Now()},
	}
	notifyEvents(events, &ebuf)
	calls := sink.snapshot()
	if len(calls) != 3 {
		t.Errorf("got %d dispatches, want 3 (heartbeat filtered)", len(calls))
	}
	wantTitles := map[string]bool{
		"node-latency: a died":       false,
		"node-latency: b recovered": false,
		"node-latency: c degraded":   false,
	}
	for _, c := range calls {
		if _, ok := wantTitles[c.title]; ok {
			wantTitles[c.title] = true
		}
	}
	for title, seen := range wantTitles {
		if !seen {
			t.Errorf("missing dispatch for %q", title)
		}
	}
}

func TestNotifyEvents_DispatcherErrorGoesToErrWriter(t *testing.T) {
	original := notify.Real()
	t.Cleanup(func() { notify.SetDispatcher(original) })
	// Failing dispatcher that always errors.
	notify.SetDispatcher(failingDispatcher{err: errNotifyTest})
	notify.ResetState()
	var ebuf bytes.Buffer
	notifyEvents([]WatchEvent{
		eventDied{Name: "x", Err: "e", At: time.Now()},
	}, &ebuf)
	if ebuf.Len() == 0 {
		t.Error("expected error written to errWriter on dispatcher failure")
	}
}

type failingDispatcher struct{ err error }

func (f failingDispatcher) Dispatch(title, body string) error { return f.err }

var errNotifyTest = &notifyTestError{msg: "boom"}

type notifyTestError struct{ msg string }

func (e *notifyTestError) Error() string { return e.msg }
