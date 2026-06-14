// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Batch probe mode (-subname all or comma-separated): probe N
// subscriptions in one invocation, with a global semaphore so total
// in-flight probes is bounded regardless of how many subs the user
// passes.

package latency

import (
	"context"
	"sync"

	"golang.org/x/sync/errgroup"

	C "github.com/metacubex/mihomo/constant"
)

// BatchSource is one subscription's resolved proxies, or an error if the
// fetch / parse failed. Err non-nil means RunBatch will skip the source
// entirely (no probes attempted, returned as-is in BatchResult).
type BatchSource struct {
	Name    string
	Proxies []C.Proxy
	Err     error
}

// BatchResult is one source's probe outcome. Err non-nil = source-level
// failure (no Results). Otherwise Results is populated and sorted.
type BatchResult struct {
	Source  string
	Results []RunResult
	Err     error
}

// BatchOptions controls RunBatch. PerSub is the Config each RunOne call
// sees (Timeout, Filter, UnifiedDelay, ...). BatchConcurrency is the
// global cap; it is FIFO (the goroutine that arrives at the semaphore
// first gets the next token — large subs can monopolize).
type BatchOptions struct {
	PerSub            Config
	BatchConcurrency  int
}

// RunBatch probes each source in parallel. Failed sources (Err != nil)
// are passed through unchanged. On ctx cancel, returns whatever was
// completed; the caller (main.go) prints a single "interrupted" line
// and exits — no per-sub placeholders on cancel.
func RunBatch(ctx context.Context, sources []BatchSource, opts BatchOptions) []BatchResult {
	results := make([]BatchResult, len(sources))
	if len(sources) == 0 {
		return results
	}
	cap := opts.BatchConcurrency
	if cap < 1 {
		cap = 1
	}
	sem := make(chan struct{}, cap)
	var mu sync.Mutex
	g, _ := errgroup.WithContext(ctx)
	for i, src := range sources {
		i, src := i, src
		g.Go(func() error {
			if src.Err != nil {
				mu.Lock()
				results[i] = BatchResult{Source: src.Name, Err: src.Err}
				mu.Unlock()
				return nil
			}
			mu.Lock()
			results[i] = BatchResult{Source: src.Name, Results: make([]RunResult, len(src.Proxies))}
			mu.Unlock()
			for j := range src.Proxies {
				sem <- struct{}{}
				j := j
				g.Go(func() error {
					defer func() { <-sem }()
					r := RunOne(ctx, src.Proxies[j], opts.PerSub)
					mu.Lock()
					results[i].Results[j] = r
					mu.Unlock()
					return nil
				})
			}
			return nil
		})
	}
	_ = g.Wait()
	for i := range results {
		if results[i].Err == nil {
			sortRunResults(results[i].Results)
		}
	}
	return results
}
