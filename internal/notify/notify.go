// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Cross-platform desktop notification for watch mode state changes.
// Dispatcher is the seam (R6): real impl runs the platform's native
// command; test impl records calls. Notify applies a 5-minute
// per-name cooldown (D4) so a flapping node doesn't spam.

package notify

import (
	"sync"
	"time"
)

// cooldownPerName matches D4: 5 minutes between notifications for the
// same proxy name. Death/recovery share the slot; degradation events
// do not cool (documented in the design doc).
const cooldownPerName = 5 * time.Minute

var (
	mu       sync.Mutex
	lastSent = make(map[string]time.Time)
	active   Dispatcher = realDispatcher{}
)

// Dispatcher sends a notification. Real is os/exec. Tests inject a
// recorder via SetDispatcher.
type Dispatcher interface {
	Dispatch(title, body string) error
}

// SetDispatcher swaps the active dispatcher. Tests use this. Swap
// during a quiet period (test setup, watch startup), not during
// concurrent Notify calls.
func SetDispatcher(d Dispatcher) {
	mu.Lock()
	defer mu.Unlock()
	active = d
}

// ResetState clears the cooldown map. Tests use between cases to
// avoid carry-over.
func ResetState() {
	mu.Lock()
	defer mu.Unlock()
	lastSent = make(map[string]time.Time)
}

// Notify sends a desktop notification. The 5-minute per-name
// cooldown suppresses repeat alerts for the same proxy. Returns
// the dispatcher's error so callers can log; watch.go does not abort
// on it (notification failure is not a probe failure).
func Notify(name, title, body string) error {
	mu.Lock()
	last, ok := lastSent[name]
	now := time.Now()
	if ok && now.Sub(last) < cooldownPerName {
		mu.Unlock()
		return nil
	}
	lastSent[name] = now
	dispatcher := active
	mu.Unlock()
	return dispatcher.Dispatch(title, body)
}

// Real returns the platform's native dispatcher. Exposed for tests
// asserting the production wiring; not for normal callers.
func Real() Dispatcher { return realDispatcher{} }

type realDispatcher struct{}

func (realDispatcher) Dispatch(title, body string) error {
	return platformDispatch(title, body)
}
