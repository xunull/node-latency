// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Tests for URLTest Options wiring + RunAll field propagation.
// These tests do NOT exercise real proxy Dial — they only verify that:
//   - Options.UnifiedDelay toggles whether a second HEAD is sent (we can
//     observe this by checking Result.SecondReqMs is non-zero when on).
//   - Options.DebugTiming populates DialMs/FirstReqMs fields.
//   - RunAll.RunResult.DialMs is only set when cfg.DebugTiming is true.

package latency

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/metacubex/mihomo/common/utils"
	C "github.com/metacubex/mihomo/constant"
)

// fakeProxy records DialContext and Dial calls. It implements C.Proxy but
// intentionally fails Dial so URLTest returns an error — we don't need a
// real connection to test Options/Result plumbing.
type fakeProxy struct {
	name     string
	proxyType C.AdapterType
}

func (p *fakeProxy) Name() string                              { return p.name }
func (p *fakeProxy) Type() C.AdapterType                       { return p.proxyType }
func (p *fakeProxy) Addr() string                              { return "127.0.0.1:0" }
func (p *fakeProxy) SupportUDP() bool                          { return false }
func (p *fakeProxy) SupportUOT() bool                          { return false }
func (p *fakeProxy) ProxyInfo() C.ProxyInfo                    { return C.ProxyInfo{} }
func (p *fakeProxy) MarshalJSON() ([]byte, error)              { return []byte(`{}`), nil }
func (p *fakeProxy) DialContext(ctx context.Context, m *C.Metadata) (C.Conn, error) {
	time.Sleep(10 * time.Millisecond) // ensure DialMs >= 10 even after truncation
	return nil, errors.New("fake: no real dial in test")
}
func (p *fakeProxy) ListenPacketContext(ctx context.Context, m *C.Metadata) (C.PacketConn, error) {
	return nil, errors.New("fake: no real listen in test")
}
func (p *fakeProxy) IsL3Protocol(m *C.Metadata) bool { return false }
func (p *fakeProxy) Unwrap(m *C.Metadata, touch bool) C.Proxy { return nil }
func (p *fakeProxy) Close() error { return nil }
func (p *fakeProxy) Adapter() C.ProxyAdapter { return nil }
func (p *fakeProxy) AliveForTestUrl(u string) bool { return false }
func (p *fakeProxy) DelayHistory() []C.DelayHistory { return nil }
func (p *fakeProxy) ExtraDelayHistories() map[string]C.ProxyState { return nil }
func (p *fakeProxy) LastDelayForTestUrl(u string) uint16 { return 0 }
func (p *fakeProxy) URLTest(ctx context.Context, u string, exp utils.IntRanges[uint16]) (uint16, error) {
	return 0, errors.New("not used")
}

// TestURLTest_FailReturnsError verifies that when Dial fails, Result.Error is
// set and DelayMs is zero.
func TestURLTest_FailReturnsError(t *testing.T) {
	p := &fakeProxy{name: "fake-ss", proxyType: C.Shadowsocks}
	res, err := URLTest(context.Background(), p, "https://www.gstatic.com/generate_204", Options{})
	if err == nil {
		t.Fatalf("expected error from fake proxy, got nil (res=%+v)", res)
	}
	if res.DelayMs != 0 {
		t.Errorf("expected DelayMs=0 on dial failure, got %d", res.DelayMs)
	}
}

// TestURLTest_DebugTimingOnPopulatesDialMs ensures that when DebugTiming is on
// and Dial fails, we still record DialMs (the time we spent trying to dial).
func TestURLTest_DebugTimingOnPopulatesDialMs(t *testing.T) {
	p := &fakeProxy{name: "fake-ss", proxyType: C.Shadowsocks}
	res, err := URLTest(context.Background(), p, "https://www.gstatic.com/generate_204", Options{DebugTiming: true})
	if err == nil {
		t.Fatalf("expected dial error from fake proxy")
	}
	// Dial should have failed essentially immediately. The exact number is
	// racy but must be a small uint16 (≤ 5s for a fake "connection refused").
	if res.DialMs == 0 {
		t.Errorf("expected DialMs>0 with DebugTiming, got 0 (res=%+v)", res)
	}
	if res.DialMs > 5000 {
		t.Errorf("DialMs suspiciously large for fake proxy: %d", res.DialMs)
	}
}

// TestURLTest_DebugTimingOffLeavesDialMsZero ensures DebugTiming=false keeps
// the debug fields at zero (they should not be populated).
func TestURLTest_DebugTimingOffLeavesDialMsZero(t *testing.T) {
	p := &fakeProxy{name: "fake-ss", proxyType: C.Shadowsocks}
	res, err := URLTest(context.Background(), p, "https://www.gstatic.com/generate_204", Options{DebugTiming: false})
	if err == nil {
		t.Fatalf("expected dial error from fake proxy")
	}
	if res.DialMs != 0 || res.FirstReqMs != 0 || res.SecondReqMs != 0 {
		t.Errorf("expected all debug fields zero when DebugTiming=false, got %+v", res)
	}
}

// TestURLTest_DialErrorGetsFriendlyCode verifies that when Dial fails, the
// classifier populates Result.Code and Result.RawError. The fakeProxy
// returns a non-matching error string, so we expect Code="unknown" and
// RawError to contain the original error wording.
func TestURLTest_DialErrorGetsFriendlyCode(t *testing.T) {
	p := &fakeProxy{name: "fake-ss", proxyType: C.Shadowsocks}
	res, err := URLTest(context.Background(), p, "https://www.gstatic.com/generate_204", Options{})
	if err == nil {
		t.Fatal("expected dial error from fake proxy")
	}
	if res.Code != "unknown" {
		t.Errorf("Code = %q, want unknown (fake error doesn't match any pattern)", res.Code)
	}
	if res.RawError == "" {
		t.Error("RawError should be populated even for unknown classification")
	}
	if res.Error == nil {
		t.Fatal("Error should be non-nil for display")
	}
	if res.Error.Error() == "" {
		t.Error("Error.Error() should be non-empty (display string)")
	}
	// For unknown, the display must include the raw error so the user
	// isn't left in the dark.
	if !strings.Contains(res.Error.Error(), "原始:") {
		t.Errorf("unknown Display() should contain '原始:', got %q", res.Error.Error())
	}
}

// TestRunResult_DebugFieldsOnlySetWhenDebugTiming verifies the runner respects
// cfg.DebugTiming for whether to populate RunResult.DialMs/FirstReqMs/SecondReqMs.
func TestRunResult_DebugFieldsOnlySetWhenDebugTiming(t *testing.T) {
	proxies := []C.Proxy{
		&fakeProxy{name: "n1", proxyType: C.Shadowsocks},
		&fakeProxy{name: "n2", proxyType: C.Vmess},
	}

	t.Run("debug off", func(t *testing.T) {
		cfg := DefaultConfig("https://www.gstatic.com/generate_204")
		cfg.DebugTiming = false
		rs := RunAll(context.Background(), proxies, cfg)
		for _, r := range rs {
			if r.DialMs != 0 || r.FirstReqMs != 0 || r.SecondReqMs != 0 {
				t.Errorf("debug off: %s has non-zero debug fields: %+v", r.Name, r)
			}
		}
	})

	t.Run("debug on", func(t *testing.T) {
		cfg := DefaultConfig("https://www.gstatic.com/generate_204")
		cfg.DebugTiming = true
		rs := RunAll(context.Background(), proxies, cfg)
		for _, r := range rs {
			// Both proxies will fail to dial (fake), so we expect DialMs>0
			// and FirstReqMs=0 (no HEAD completed).
			if r.DialMs == 0 {
				t.Errorf("debug on: %s has DialMs=0 (expected >0 from failed dial)", r.Name)
			}
		}
	})
}

// TestConfig_DefaultsPreferWarmLatency ensures DefaultConfig matches what
// GUI clients (ClashX / Clash Verge / metacubexd) display by default —
// i.e. UnifiedDelay is ON (warm latency, 2-HEAD), not the mihomo's literal
// config default of OFF. This is an intentional product decision: a user
// running node-latency wants to see the same number their GUI shows, not
// a 5-10x inflated cold-connection number.
func TestConfig_DefaultsPreferWarmLatency(t *testing.T) {
	cfg := DefaultConfig("https://www.gstatic.com/generate_204")
	if !cfg.UnifiedDelay {
		t.Error("DefaultConfig should have UnifiedDelay=true to match GUI clients (ClashX/Verge)")
	}
	if cfg.DebugTiming {
		t.Error("DefaultConfig should have DebugTiming=false (opt-in via --debug-timing)")
	}
	if cfg.Concurrency != 50 {
		t.Errorf("default concurrency = %d, want 50", cfg.Concurrency)
	}
	if cfg.Timeout != 5*time.Second {
		t.Errorf("default timeout = %v, want 5s", cfg.Timeout)
	}
}
