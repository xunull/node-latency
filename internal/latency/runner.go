// Copyright (c) 2024 mihomo contributors / node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Concurrent latency runner: dial+HEAD through N proxies in parallel and collect results.

package latency

import (
	"context"
	"sort"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/metacubex/mihomo/common/utils"
	C "github.com/metacubex/mihomo/constant"
)

// RunResult is a probe outcome plus the proxy it belongs to. It is the
// "row" returned by RunAll. The Result (delay + error) is computed by URLTest.
//
// JSON tags are lowercase by API convention; debug fields are emitted only
// when DebugTiming is true (else they are zero and may be omitted by clients).
//
// Error is the user-facing display string already translated by
// classifyDialError (Chinese message + optional hint). ErrorCode is the
// stable machine-readable classifier code (e.g. "handshake_rejected",
// "unreachable"). RawError is the original error.Error() string before
// translation — populated for all failed probes, omitempty in JSON so
// alive rows don't carry dead-weight fields. Scripts should switch on
// ErrorCode; humans should read Error.
type RunResult struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Delay     uint16 `json:"delay"`
	Alive     bool   `json:"alive"`
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
	RawError  string `json:"rawError,omitempty"`
	TestURL   string `json:"testUrl,omitempty"`
	Duration  int64  `json:"durationMs,omitempty"`

	// Debug fields: only populated when cfg.DebugTiming is true. Zero otherwise.
	DialMs      uint16 `json:"dialMs,omitempty"`
	FirstReqMs  uint16 `json:"firstReqMs,omitempty"`
	SecondReqMs uint16 `json:"secondReqMs,omitempty"`
}

// Config is the runner's tunables.
type Config struct {
	TestURL      string
	Concurrency  int
	Timeout      time.Duration
	Filter       Filter
	UnifiedDelay bool // forwards to URLTest
	DebugTiming  bool // forwards to URLTest and tells RunAll to keep debug fields
}

// DefaultConfig returns a Config populated with sensible defaults.
// UnifiedDelay defaults to true to match what GUI clients (ClashX /
// Clash Verge / metacubexd) display by default. To recover the legacy
// cold-connection measurement, set Config.UnifiedDelay = false.
func DefaultConfig(testURL string) Config {
	return Config{
		TestURL:      testURL,
		Concurrency:  50,
		Timeout:      5 * time.Second,
		Filter:       Filter{},
		UnifiedDelay: true,
	}
}

// RunOne probes one proxy. cfg.Timeout is enforced on top of ctx.
func RunOne(ctx context.Context, p C.Proxy, cfg Config) RunResult {
	rctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	t0 := time.Now()
	res, _ := URLTest(rctx, p, cfg.TestURL, Options{
		UnifiedDelay: cfg.UnifiedDelay,
		DebugTiming:  cfg.DebugTiming,
	})
	t1 := time.Since(t0)

	rr := RunResult{
		Name:      p.Name(),
		Type:      p.Type().String(),
		Delay:     res.DelayMs,
		Alive:     res.Error == nil,
		ErrorCode: res.Code,
		RawError:  res.RawError,
		TestURL:   cfg.TestURL,
		Duration:  t1.Milliseconds(),
	}
	if res.Error != nil {
		rr.Error = res.Error.Error()
	}
	if cfg.DebugTiming {
		rr.DialMs = res.DialMs
		rr.FirstReqMs = res.FirstReqMs
		rr.SecondReqMs = res.SecondReqMs
	}
	return rr
}

// RunAll measures latency for every proxy that passes the filter.
// The returned slice is sorted by delay ascending; dead proxies go to the end
// (delay == 0). Thin wrapper around RunOne + errgroup.SetLimit.
func RunAll(ctx context.Context, proxies []C.Proxy, cfg Config) []RunResult {
	filtered := cfg.Filter.Apply(proxies)
	results := make([]RunResult, len(filtered))

	if len(filtered) == 0 {
		return results
	}

	eg, gctx := errgroup.WithContext(ctx)
	eg.SetLimit(cfg.Concurrency)

	var mu sync.Mutex
	for i, p := range filtered {
		i, p := i, p
		eg.Go(func() error {
			rr := RunOne(gctx, p, cfg)
			mu.Lock()
			results[i] = rr
			mu.Unlock()
			return nil
		})
	}

	_ = eg.Wait()
	sortRunResults(results)
	return results
}

func sortRunResults(rs []RunResult) {
	sort.SliceStable(rs, func(i, j int) bool {
		ri, rj := rs[i], rs[j]
		if ri.Alive != rj.Alive {
			return ri.Alive
		}
		if ri.Delay != rj.Delay {
			return ri.Delay < rj.Delay
		}
		return ri.Name < rj.Name
	})
}

// IntRanges is a re-export of mihomo's utility so the runner can be called with
// "expect any 2xx" without callers importing the mihomo common package.
type IntRanges = utils.IntRanges[uint16]
