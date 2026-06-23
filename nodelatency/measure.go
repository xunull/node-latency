// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

// Package nodelatency is the public library facade for node-latency.
//
// It wraps the load -> parse -> build -> run pipeline behind a single call so
// other Go projects can do "given a subscription URL, get latency results"
// without reaching into the internal/* packages (which the Go internal rule
// forbids external modules from importing anyway).
//
//	import "github.com/xunull/node-latency/nodelatency"
//
//	results, err := nodelatency.Measure(ctx, "https://airport.example.com/sub", nodelatency.Options{})
//
// The vendored mihomo protocol code (internal/convert) and the loaders /
// runner stay internal, so re-vendoring upstream never breaks this surface.
//
// NOTE on licensing: this package transitively pulls in mihomo's protocol
// implementations, so it inherits GPL-3.0. Any project importing nodelatency
// must be GPL-3.0 compatible.
package nodelatency

import (
	"context"
	"fmt"
	"time"

	"github.com/xunull/node-latency/internal/latency"
	"github.com/xunull/node-latency/internal/source"

	C "github.com/metacubex/mihomo/constant"
)

// DefaultTestURL is the URL HEAD-probed through each proxy when Options.TestURL
// is empty. It returns 204 with an empty body, so it measures pure round-trip
// latency without download time.
const DefaultTestURL = "https://www.gstatic.com/generate_204"

// Result is one proxy's probe outcome. It is a re-export of the runner's row
// type and carries no mihomo types, so external callers can read every field
// without importing internal packages.
type Result = latency.RunResult

// Options tunes a Measure / MeasureBytes call. The zero value is valid and
// uses sensible defaults (DefaultTestURL, concurrency 50, timeout 5s, warm
// unified-delay latency).
type Options struct {
	// TestURL is HEAD-probed through each proxy. Empty means DefaultTestURL.
	TestURL string
	// Concurrency is the max parallel probes. <= 0 means 50.
	Concurrency int
	// Timeout is the per-proxy dial+HEAD timeout. <= 0 means 5s.
	Timeout time.Duration
	// Filter is a name regex: only matching proxies are probed. Empty = all.
	Filter string
	// Exclude is a name regex: matching proxies are skipped. Empty = none.
	Exclude string
	// Types is a comma-separated type allowlist (e.g. "ss,vmess,trojan").
	// Empty = all types. Short-name aliases (ss/hy2/wg/...) are accepted.
	Types string
	// UnifiedDelay controls the 2-HEAD warm-latency measurement. It is a
	// pointer on purpose: nil keeps the default (true), matching what
	// ClashX / Clash Verge / metacubexd display. A plain bool would make the
	// zero value silently mean cold-connection latency, which contradicts the
	// project's headline default. Set to a *bool of false to opt into the
	// cold measurement.
	UnifiedDelay *bool
	// DebugTiming, when true, populates the per-stage timing fields on Result
	// (DialMs / FirstReqMs / SecondReqMs).
	DebugTiming bool
}

// Measure fetches a subscription URL and probes every proxy it contains.
// Cancellation and an overall deadline are the caller's responsibility via ctx.
func Measure(ctx context.Context, url string, opts Options) ([]Result, error) {
	buf, err := source.LoadHTTP(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("load: %w", err)
	}
	return measure(ctx, buf, opts)
}

// MeasureBytes probes proxies from already-fetched subscription/config bytes
// (base64 URI list, YAML, or JSON — auto-detected). Use this when you already
// have the bytes, or to avoid the network fetch (e.g. in tests).
func MeasureBytes(ctx context.Context, buf []byte, opts Options) ([]Result, error) {
	return measure(ctx, buf, opts)
}

// measure is the shared parse -> build -> filter -> run tail. The error
// prefixes (parse:/build:/filter:) match main.go's pipeline so the two paths
// report failures identically.
func measure(ctx context.Context, buf []byte, opts Options) ([]Result, error) {
	mappings, _, err := source.ParseUniversal(buf)
	if err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	proxiesAny, err := source.BuildProxies(mappings)
	if err != nil {
		return nil, fmt.Errorf("build: %w", err)
	}
	proxies := make([]C.Proxy, 0, len(proxiesAny))
	for _, p := range proxiesAny {
		proxies = append(proxies, p.(C.Proxy))
	}

	flt, err := latency.CompileFilter(opts.Filter, opts.Exclude, opts.Types)
	if err != nil {
		return nil, fmt.Errorf("filter: %w", err)
	}

	cfg := configFromOptions(opts)
	cfg.Filter = flt
	return latency.RunAll(ctx, proxies, cfg), nil
}

// configFromOptions builds a latency.Config from DefaultConfig, then applies
// only the non-zero overrides so the zero Options value keeps every default.
func configFromOptions(opts Options) latency.Config {
	testURL := opts.TestURL
	if testURL == "" {
		testURL = DefaultTestURL
	}
	cfg := latency.DefaultConfig(testURL) // Concurrency 50, Timeout 5s, UnifiedDelay true
	if opts.Concurrency > 0 {
		cfg.Concurrency = opts.Concurrency
	}
	if opts.Timeout > 0 {
		cfg.Timeout = opts.Timeout
	}
	if opts.UnifiedDelay != nil {
		cfg.UnifiedDelay = *opts.UnifiedDelay
	}
	cfg.DebugTiming = opts.DebugTiming
	return cfg
}
