// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package notify

import (
	"errors"
	"sync"
	"testing"
)

// recordingDispatcher captures Dispatch calls for tests. Thread-safe
// because Notify may be called from a goroutine in production paths.
type recordingDispatcher struct {
	mu    sync.Mutex
	calls []recordedCall
	err   error
}

type recordedCall struct {
	title string
	body  string
}

func (r *recordingDispatcher) Dispatch(title, body string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, recordedCall{title: title, body: body})
	return r.err
}

func (r *recordingDispatcher) snapshot() []recordedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedCall, len(r.calls))
	copy(out, r.calls)
	return out
}

func withRecorder(t *testing.T) *recordingDispatcher {
	t.Helper()
	rec := &recordingDispatcher{}
	SetDispatcher(rec)
	ResetState()
	t.Cleanup(func() {
		SetDispatcher(realDispatcher{})
		ResetState()
	})
	return rec
}

func TestNotify_CooldownSkipsSecondEvent(t *testing.T) {
	rec := withRecorder(t)
	if err := Notify("HK-01", "title1", "body1"); err != nil {
		t.Fatalf("first Notify: %v", err)
	}
	if err := Notify("HK-01", "title2", "body2"); err != nil {
		t.Fatalf("second Notify: %v", err)
	}
	calls := rec.snapshot()
	if len(calls) != 1 {
		t.Errorf("got %d dispatches, want 1 (cooldown should suppress 2nd)", len(calls))
	}
	if len(calls) > 0 && calls[0].title != "title1" {
		t.Errorf("first dispatch title = %q, want %q (cooldown should keep first)", calls[0].title, "title1")
	}
}

func TestNotify_DifferentNamesDoNotCooldown(t *testing.T) {
	rec := withRecorder(t)
	_ = Notify("HK-01", "t1", "b1")
	_ = Notify("US-02", "t2", "b2")
	_ = Notify("JP-03", "t3", "b3")
	calls := rec.snapshot()
	if len(calls) != 3 {
		t.Errorf("got %d dispatches, want 3 (different names should not cooldown)", len(calls))
	}
}

func TestNotify_DispatcherErrorReturns(t *testing.T) {
	rec := withRecorder(t)
	rec.err = errors.New("dispatcher failed")
	err := Notify("HK-01", "t", "b")
	if err == nil {
		t.Fatal("expected error from failed dispatcher")
	}
}

func TestNotify_RealReturnsNonNil(t *testing.T) {
	if Real() == nil {
		t.Error("Real() returned nil")
	}
}

func TestResetState_ClearsCooldown(t *testing.T) {
	rec := withRecorder(t)
	_ = Notify("HK-01", "t1", "b1")
	ResetState()
	_ = Notify("HK-01", "t2", "b2")
	if got := len(rec.snapshot()); got != 2 {
		t.Errorf("after ResetState, got %d dispatches for same name, want 2", got)
	}
}
