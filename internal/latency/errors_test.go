// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package latency

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestClassifyDialError_HandshakeTimeout(t *testing.T) {
	err := errors.New("dial: failed to create session: context deadline exceeded")
	de := classifyDialError(err)
	if de.Code != "handshake_timeout" {
		t.Errorf("Code = %q, want handshake_timeout", de.Code)
	}
	if !strings.Contains(de.Message, "握手超时") {
		t.Errorf("Message = %q, want contains 握手超时", de.Message)
	}
	if de.Hint == "" {
		t.Error("Hint should be non-empty for handshake_timeout (high-frequency error)")
	}
	if !strings.Contains(de.Display(), "·") {
		t.Errorf("Display() should join message + hint with ·, got %q", de.Display())
	}
}

func TestClassifyDialError_HandshakeRejected(t *testing.T) {
	err := errors.New("dial: failed to create session: EOF")
	de := classifyDialError(err)
	if de.Code != "handshake_rejected" {
		t.Errorf("Code = %q, want handshake_rejected", de.Code)
	}
	if !strings.Contains(de.Message, "拒绝") {
		t.Errorf("Message = %q, want contains 拒绝", de.Message)
	}
	if de.Hint == "" {
		t.Error("Hint should be non-empty for handshake_rejected (high-frequency error)")
	}
}

func TestClassifyDialError_HandshakeFailedOther(t *testing.T) {
	// "failed to create session: <other>" → handshake_failed, no hint (rare)
	err := errors.New("dial: failed to create session: tls: oversized record received")
	de := classifyDialError(err)
	if de.Code != "handshake_failed" {
		t.Errorf("Code = %q, want handshake_failed", de.Code)
	}
	if de.Hint != "" {
		t.Errorf("Hint should be empty for handshake_failed (rare error), got %q", de.Hint)
	}
}

func TestClassifyDialError_Unreachable(t *testing.T) {
	err := errors.New("dial: context deadline exceeded")
	de := classifyDialError(err)
	if de.Code != "unreachable" {
		t.Errorf("Code = %q, want unreachable", de.Code)
	}
	if !strings.Contains(de.Message, "无法连通") {
		t.Errorf("Message = %q, want contains 无法连通", de.Message)
	}
	if de.Hint == "" {
		t.Error("Hint should be non-empty for unreachable")
	}
}

func TestClassifyDialError_DialFailedOther(t *testing.T) {
	// Bare "dial: <other>" (not context deadline) → dial_failed, no hint (rare)
	err := errors.New("dial: no such host")
	de := classifyDialError(err)
	if de.Code != "dial_failed" {
		t.Errorf("Code = %q, want dial_failed", de.Code)
	}
	if de.Hint != "" {
		t.Errorf("Hint should be empty for dial_failed (rare error), got %q", de.Hint)
	}
}

func TestClassifyDialError_TestURLUnreachable(t *testing.T) {
	// "first HEAD: ..." is the prefix node-latency adds in urltest.go.
	// The hint covers BOTH "test URL bad" and "proxy IP unreachable"
	// because mihomo's dial is sometimes lazy and we can't tell from
	// the error string which side failed.
	err := errors.New(`first HEAD: Get "https://blocked.example/": context deadline exceeded`)
	de := classifyDialError(err)
	if de.Code != "test_url_unreachable" {
		t.Errorf("Code = %q, want test_url_unreachable", de.Code)
	}
	if !strings.Contains(de.Message, "测试地址") {
		t.Errorf("Message = %q, want contains 测试地址", de.Message)
	}
	if de.Hint == "" {
		t.Error("Hint should be non-empty for test_url_unreachable")
	}
	// The hint should mention BOTH the test URL and the proxy IP
	// because the user needs to know which one to check.
	if !strings.Contains(de.Hint, "test-url") || !strings.Contains(de.Hint, "代理") {
		t.Errorf("Hint should mention both -test-url and 代理, got %q", de.Hint)
	}
}

func TestClassifyDialError_UnexpectedStatus(t *testing.T) {
	err := errors.New("unexpected status: 502")
	de := classifyDialError(err)
	if de.Code != "unexpected_status" {
		t.Errorf("Code = %q, want unexpected_status", de.Code)
	}
	// Status code should be in the message so the user sees "502"
	if !strings.Contains(de.Message, "502") {
		t.Errorf("Message = %q, want contains the status code 502", de.Message)
	}
}

func TestClassifyDialError_Unknown(t *testing.T) {
	// Future mihomo version might introduce new error wording. We must
	// not lose the raw string — it goes in Hint as "原始: ..."
	err := errors.New("some brand-new error from a future mihomo version: xyz")
	de := classifyDialError(err)
	if de.Code != "unknown" {
		t.Errorf("Code = %q, want unknown", de.Code)
	}
	if !strings.Contains(de.Hint, "原始:") {
		t.Errorf("Hint = %q, want contains 原始:", de.Hint)
	}
	if !strings.Contains(de.Raw, "brand-new error") {
		t.Errorf("Raw = %q, want contains the original", de.Raw)
	}
}

func TestClassifyDialError_WalksWrapChain(t *testing.T) {
	// mihomo may wrap the error several times before we see it.
	// The classifier must follow the %w chain, not just look at the
	// topmost Error() string.
	inner := errors.New("dial: failed to create session: EOF")
	wrapped := fmt.Errorf("outbound1: %w", inner)
	wrapped = fmt.Errorf("outbound2: %w", wrapped)
	wrapped = fmt.Errorf("create session: %w", wrapped)
	de := classifyDialError(wrapped)
	if de.Code != "handshake_rejected" {
		t.Errorf("Code = %q, want handshake_rejected (chain walk)", de.Code)
	}
}

func TestClassifyDialError_OrderMatters(t *testing.T) {
	// Regression: "failed to create session: context deadline exceeded"
	// must be classified as handshake_timeout, NOT unreachable
	// (even though both are deadlines, the protocol context matters).
	err := errors.New("dial: failed to create session: context deadline exceeded")
	de := classifyDialError(err)
	if de.Code != "handshake_timeout" {
		t.Errorf("Code = %q, want handshake_timeout (order sensitivity)", de.Code)
	}

	// And: "first HEAD: ..." must beat "dial: ..." in classification
	// even though the chain contains both substrings.
	err2 := errors.New("first HEAD: dial: no such host")
	de2 := classifyDialError(err2)
	if de2.Code != "test_url_unreachable" {
		t.Errorf("Code = %q, want test_url_unreachable (first HEAD beats dial)", de2.Code)
	}
}

func TestClassifyDialError_NilError(t *testing.T) {
	de := classifyDialError(nil)
	if de.Code != "" || de.Message != "" || de.Hint != "" || de.Raw != "" {
		t.Errorf("nil error should give zero DialError, got %+v", de)
	}
}

func TestDialError_Display(t *testing.T) {
	// With hint
	de := DialError{Message: "msg", Hint: "hint"}
	if got := de.Display(); got != "msg · hint" {
		t.Errorf("Display() = %q, want 'msg · hint'", got)
	}
	// Without hint
	de2 := DialError{Message: "msg"}
	if got := de2.Display(); got != "msg" {
		t.Errorf("Display() = %q, want 'msg'", got)
	}
	// Empty
	de3 := DialError{}
	if got := de3.Display(); got != "" {
		t.Errorf("Display() of empty = %q, want ''", got)
	}
}

func TestExtractStatusCodeFromErr(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"plain", errors.New("unexpected status: 502"), "502"},
		{"3xx", errors.New("unexpected status: 301"), "301"},
		{"trailing text", errors.New("unexpected status: 404 not found"), "404"},
		{"wrapped", fmt.Errorf("outer: %w", errors.New("unexpected status: 503")), "503"},
		{"not present", errors.New("something else"), ""},
		{"no digits", errors.New("unexpected status: "), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := extractStatusCodeFromErr(tc.err)
			if got != tc.want {
				t.Errorf("extractStatusCodeFromErr(%q) = %q, want %q", tc.err.Error(), got, tc.want)
			}
		})
	}
}

func TestErrChain(t *testing.T) {
	inner := errors.New("innermost")
	outer := fmt.Errorf("middle: %w", inner)
	outermost := fmt.Errorf("outermost: %w", outer)
	chain := errChain(outermost)
	for _, want := range []string{"outermost", "middle", "innermost"} {
		if !strings.Contains(chain, want) {
			t.Errorf("errChain() = %q, want contains %q", chain, want)
		}
	}
}
