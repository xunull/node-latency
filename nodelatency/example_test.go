// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

// Runnable examples rendered on pkg.go.dev. They live in the external
// nodelatency_test package so the calls read exactly as a consumer would
// write them (nodelatency.Measure, not Measure). None carry an `// Output:`
// comment: they probe the live network, so `go test` compiles and renders
// them but does not execute them as output-checked tests.
package nodelatency_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/xunull/node-latency/nodelatency"
)

// Measure with the zero Options value: default test URL, concurrency 50,
// 5s timeout, warm (unified-delay) latency.
func ExampleMeasure() {
	ctx := context.Background()

	results, err := nodelatency.Measure(ctx, "https://airport.example.com/sub", nodelatency.Options{})
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range results {
		fmt.Printf("%s\t%dms\talive=%v\n", r.Name, r.Delay, r.Alive)
	}
}

// Measure with filtering, a custom concurrency/timeout, and the
// cold-connection measurement (UnifiedDelay opted out via a *bool).
func ExampleMeasure_options() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cold := false
	results, err := nodelatency.Measure(ctx, "https://airport.example.com/sub", nodelatency.Options{
		Filter:       "香港|HK", // only probe matching proxy names
		Exclude:      "官网|过期", // skip these
		Types:        "ss,vmess",
		Concurrency:  30,
		Timeout:      8 * time.Second,
		UnifiedDelay: &cold, // false = cold-connection latency (handshake included)
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range results {
		fmt.Printf("%s\t%dms\talive=%v\n", r.Name, r.Delay, r.Alive)
	}
}

// MeasureBytes probes proxies from bytes you already have (here a local file),
// skipping the HTTP fetch. The bytes may be a base64 URI list, YAML, or JSON —
// the format is auto-detected.
func ExampleMeasureBytes() {
	buf := []byte("ss://YWVzLTI1Ni1nY206cGFzcw==@example.com:8388#my-node")

	results, err := nodelatency.MeasureBytes(context.Background(), buf, nodelatency.Options{})
	if err != nil {
		log.Fatal(err)
	}
	for _, r := range results {
		fmt.Printf("%s\t%dms\talive=%v\n", r.Name, r.Delay, r.Alive)
	}
}
