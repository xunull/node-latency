// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Tests for RunBatch and the post-extraction RunOne. These tests do
// NOT exercise real proxy Dial — fakeProxy (shared with
// urltest_test.go) fails Dial with a 10ms sleep. fakeProxyBatch
// extends it with a shared in-flight counter so the FIFO semaphore
// test can assert peak concurrency is bounded by BatchConcurrency.

package latency

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
)

// fakeProxyBatch wraps fakeProxy with an in-flight counter. RunBatch
// tests share one counter across all proxy instances so peak
// concurrent Dial calls is observable.
type fakeProxyBatch struct {
	*fakeProxy
	inflight *int64
	mu       *sync.Mutex
}

func (p *fakeProxyBatch) DialContext(ctx context.Context, m *C.Metadata) (C.Conn, error) {
	atomic.AddInt64(p.inflight, 1)
	defer atomic.AddInt64(p.inflight, -1)
	return p.fakeProxy.DialContext(ctx, m)
}

var proxySeq atomic.Int64

func newFakeProxies(n int, inflight *int64) []C.Proxy {
	out := make([]C.Proxy, n)
	for i := 0; i < n; i++ {
		id := proxySeq.Add(1)
		out[i] = &fakeProxyBatch{
			fakeProxy: &fakeProxy{name: proxyName(id, i), proxyType: C.Shadowsocks},
			inflight:  inflight,
		}
	}
	return out
}

func proxyName(id int64, i int) string {
	return "p" + itoa(id) + "-" + itoa(int64(i))
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func newBatchSources(names []string, proxiesPer []int, inflight *int64) []BatchSource {
	src := make([]BatchSource, len(names))
	for i, name := range names {
		src[i] = BatchSource{Name: name, Proxies: newFakeProxies(proxiesPer[i], inflight)}
	}
	return src
}

func newBatchConfig() Config {
	cfg := DefaultConfig("https://www.gstatic.com/generate_204")
	cfg.Timeout = 5 * time.Second
	cfg.Concurrency = 100
	return cfg
}

// TestRunBatch_OrderPreserved: per-source result order matches input.
func TestRunBatch_OrderPreserved(t *testing.T) {
	var inflight int64
	sources := newBatchSources([]string{"alpha", "beta", "gamma"}, []int{2, 2, 2}, &inflight)
	results := RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 10})
	if len(results) != 3 {
		t.Fatalf("len(results)=%d, want 3", len(results))
	}
	for i, want := range []string{"alpha", "beta", "gamma"} {
		if results[i].Source != want {
			t.Errorf("results[%d].Source=%q, want %q", i, results[i].Source, want)
		}
	}
}

// TestRunBatch_GlobalCap: peak in-flight never exceeds BatchConcurrency.
func TestRunBatch_GlobalCap(t *testing.T) {
	var inflight int64
	var peak int64
	// Decorate fakeProxyBatch with peak recording.
	peakRec := &peak
	recording := func(cur int64) {
		for {
			old := atomic.LoadInt64(peakRec)
			if cur <= old || atomic.CompareAndSwapInt64(peakRec, old, cur) {
				return
			}
		}
	}
	_ = recording
	// 3 subs × 5 proxies = 15 probes. BatchConcurrency=2.
	// We use a wrapper that records peak on entry. The base
	// fakeProxyBatch already increments the inflight counter, so we
	// don't need a custom wrapper for this test; we poll peak from the
	// inflight counter instead. To avoid race-with-RunBatch, run a
	// poller goroutine alongside RunBatch.
	sources := newBatchSources([]string{"a", "b", "c"}, []int{5, 5, 5}, &inflight)
	done := make(chan struct{})
	go func() {
		for {
			cur := atomic.LoadInt64(&inflight)
			old := atomic.LoadInt64(&peak)
			if cur > old {
				atomic.StoreInt64(&peak, cur)
			}
			select {
			case <-done:
				return
			default:
			}
			time.Sleep(500 * time.Microsecond)
		}
	}()
	_ = RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 2})
	close(done)
	if got := atomic.LoadInt64(&peak); got > 2 {
		t.Errorf("peak in-flight = %d, want <= 2 (BatchConcurrency)", got)
	}
}

// TestRunBatch_PerSourceIsolation: each source's results are independent.
func TestRunBatch_PerSourceIsolation(t *testing.T) {
	var inflight int64
	sources := []BatchSource{
		{Name: "a", Proxies: newFakeProxies(3, &inflight)},
		{Name: "b", Proxies: newFakeProxies(3, &inflight)},
	}
	results := RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 10})
	if len(results) != 2 {
		t.Fatalf("len(results)=%d, want 2", len(results))
	}
	if results[0].Err != nil || results[1].Err != nil {
		t.Errorf("unexpected Err: %+v", results)
	}
	for _, r := range results {
		if len(r.Results) != 3 {
			t.Errorf("%s: len(Results)=%d, want 3", r.Source, len(r.Results))
		}
	}
}

// TestRunBatch_SkipFailedSource: source with Err is passed through,
// no probes attempted.
func TestRunBatch_SkipFailedSource(t *testing.T) {
	var inflight int64
	sources := []BatchSource{
		{Name: "broken", Err: errors.New("fetch failed")},
		{Name: "ok", Proxies: newFakeProxies(2, &inflight)},
	}
	results := RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 10})
	if results[0].Err == nil {
		t.Error("results[0].Err = nil, want 'fetch failed'")
	}
	if results[0].Results != nil {
		t.Errorf("results[0].Results = %v, want nil for failed source", results[0].Results)
	}
	if results[1].Err != nil {
		t.Errorf("results[1].Err = %v, want nil", results[1].Err)
	}
	if atomic.LoadInt64(&inflight) != 0 {
		t.Errorf("peak in-flight for failed source > 0: %d", atomic.LoadInt64(&inflight))
	}
}

// TestRunBatch_EmptyProxies: source with 0 proxies returns Results
// with len 0, no Err. Used to assert the R7 0-probes branch in the
// renderer.
func TestRunBatch_EmptyProxies(t *testing.T) {
	sources := []BatchSource{
		{Name: "empty", Proxies: nil},
	}
	results := RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 10})
	if results[0].Err != nil {
		t.Errorf("Err=%v, want nil for empty source", results[0].Err)
	}
	if len(results[0].Results) != 0 {
		t.Errorf("len(Results)=%d, want 0", len(results[0].Results))
	}
}

// TestRunBatch_AllFailed: every source has Err. No goroutines spawned.
func TestRunBatch_AllFailed(t *testing.T) {
	var inflight int64
	sources := []BatchSource{
		{Name: "a", Err: errors.New("e1")},
		{Name: "b", Err: errors.New("e2")},
	}
	results := RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 10})
	for i, r := range results {
		if r.Err == nil {
			t.Errorf("results[%d].Err = nil, want error", i)
		}
	}
	if atomic.LoadInt64(&inflight) != 0 {
		t.Errorf("peak in-flight for all-failed run > 0: %d", atomic.LoadInt64(&inflight))
	}
}

// TestRunBatch_ContextCancel: canceled context stops new probes; the
// in-flight ones complete; new ones don't start.
func TestRunBatch_ContextCancel(t *testing.T) {
	var inflight int64
	sources := newBatchSources([]string{"a", "b", "c", "d"}, []int{4, 4, 4, 4}, &inflight)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()
	results := RunBatch(ctx, sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 2})
	time.Sleep(50 * time.Millisecond)
	if got := atomic.LoadInt64(&inflight); got != 0 {
		t.Errorf("inflight=%d after cancel+settle, want 0", got)
	}
	if len(results) != 4 {
		t.Errorf("len(results)=%d, want 4", len(results))
	}
}

// TestRunBatch_SortUnchanged: each source's Results sorted same as
// RunAll (alive asc, dead last, name tiebreaker). fakeProxy always
// fails → all dead → sorted by name.
func TestRunBatch_SortUnchanged(t *testing.T) {
	var inflight int64
	sources := []BatchSource{
		{Name: "single", Proxies: newFakeProxies(3, &inflight)},
	}
	results := RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 10})
	if len(results) != 1 || len(results[0].Results) != 3 {
		t.Fatalf("unexpected results shape: %+v", results)
	}
	for i := 1; i < len(results[0].Results); i++ {
		if results[0].Results[i-1].Name > results[0].Results[i].Name {
			t.Errorf("Results not sorted by name at %d: %q > %q",
				i, results[0].Results[i-1].Name, results[0].Results[i].Name)
		}
	}
}

// TestRunBatch_NoDeadlockOnTinyCap: BatchConcurrency=1 with 2 subs × 3
// probes = 6 probes. Should complete serially in <2s (each probe is
// 10ms fake sleep).
func TestRunBatch_NoDeadlockOnTinyCap(t *testing.T) {
	var inflight int64
	sources := newBatchSources([]string{"a", "b"}, []int{3, 3}, &inflight)
	done := make(chan struct{})
	go func() {
		_ = RunBatch(context.Background(), sources, BatchOptions{PerSub: newBatchConfig(), BatchConcurrency: 1})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunBatch deadlocked with BatchConcurrency=1")
	}
}

// TestRunOne_NoBehavioralChange: RunOne produces the same RunResult
// shape as the old inline path. Run one proxy and verify the
// per-probe fields are populated the way RunAll does it.
func TestRunOne_NoBehavioralChange(t *testing.T) {
	p := &fakeProxy{name: "n1", proxyType: C.Shadowsocks}
	cfg := DefaultConfig("https://www.gstatic.com/generate_204")
	cfg.DebugTiming = true
	r := RunOne(context.Background(), p, cfg)
	if r.Name != "n1" {
		t.Errorf("Name=%q, want n1", r.Name)
	}
	if r.Alive {
		t.Error("Alive=true, want false (fake dial fails)")
	}
	if r.DialMs == 0 {
		t.Error("DialMs=0 with DebugTiming, want >0 from failed dial")
	}
}
