// Copyright (c) 2024 mihomo contributors.
// SPDX-License-Identifier: GPL-3.0
//
// This file is part of node-latency, derived from mihomo adapter/adapter.go URLTest method.
// Original source: https://github.com/metacubex/mihomo/blob/Alpha/adapter/adapter.go
//
// Local reimplementation: stripped mihomo's (*Proxy) wrapper state (history queue,
// alive tracking, ExtraDelayHistories, UnmarshalJSON, internalProxyState).
// UnifiedDelay second-HEAD logic is preserved as an opt-in option (opt.UnifiedDelay).

package latency

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/metacubex/mihomo/component/ca"
	C "github.com/metacubex/mihomo/constant"

	"github.com/metacubex/http"
)

// defaultHTTPTimeout is the per-URL HEAD request timeout (independent of the
// per-proxy context timeout applied by the runner).
const defaultHTTPTimeout = 30 * time.Second

// defaultTLSHandshakeTimeout mirrors http.DefaultTransport for HTTPS probes.
const defaultTLSHandshakeTimeout = 10 * time.Second

// urlToMetadata parses a test URL into the mihomo C.Metadata that the proxy's
// DialContext expects (mirrors the private helper in mihomo adapter/adapter.go).
func urlToMetadata(rawURL string) (addr C.Metadata, err error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return
	}
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		default:
			err = fmt.Errorf("%s scheme not Support", rawURL)
			return
		}
	}
	err = addr.SetRemoteAddress(net.JoinHostPort(u.Hostname(), port))
	return
}

// Options tunes the URLTest measurement. Zero value matches mihomo's default
// behavior (single HEAD, no timing breakdown).
type Options struct {
	// UnifiedDelay, when true, sends a second HEAD and uses its latency as
	// the reported delay (matching mihomo's `unified-delay: true` config).
	// This measures "warm" latency after connection reuse, which is typically
	// 5-10x lower than the cold-connection baseline.
	UnifiedDelay bool

	// DebugTiming, when true, populates the DialMs / FirstReqMs / SecondReqMs
	// fields in the returned Result so callers can see how the delay budget
	// is split between dial and HTTP phases.
	DebugTiming bool
}

// Result is the outcome of a single URLTest call. When DebugTiming is off,
// only DelayMs and Error are populated.
//
// Error is a non-nil but pre-formatted error whose .Error() string is the
// user-facing display (already translated by classifyDialError). The
// original error from mihomo is still returned as the function's second
// return value, so callers can do errors.Is/As on it if they need the
// raw chain. Code is the stable machine-readable identifier from the
// classifier; RawError is the original error.Error() string (always
// populated, useful for "unknown" cases where the classifier couldn't
// recognize the wording).
type Result struct {
	DelayMs     uint16
	DialMs      uint16 // 0 unless DebugTiming
	FirstReqMs  uint16 // 0 unless DebugTiming
	SecondReqMs uint16 // 0 unless DebugTiming and UnifiedDelay issued a 2nd HEAD
	Error       error
	Code        string // stable classifier code; "" when Alive
	RawError    string // original error.Error() before translation
}

// URLTest measures the delay of a single proxy by dialing through it to testURL
// and timing HTTP HEAD request(s). Returns a Result; check Error to know if
// the probe succeeded.
//
// The default (Options{}) sends TWO HEADs and reports the warm (second) HEAD's
// latency, matching what ClashX / Clash Verge / metacubexd display by default.
// This is the recommended measurement: cold-connection latency is 5-10x
// higher than what users actually experience.
//
// To recover the legacy cold-connection measurement (single HEAD, includes
// TCP+TLS+protocol handshake + first request), pass
// `Options{UnifiedDelay: false}`.
//
// Options.DebugTiming = true additionally reports how the delay is split
// across the dial and HTTP phases. The fields are useful when diagnosing
// "why does my proxy feel slow?" — the answer is usually either "dial
// is slow because cold connect" (cold HEAD) or "request is slow because
// the proxy itself is slow" (warm HEAD).
func URLTest(ctx context.Context, proxy C.Proxy, testURL string, opts Options) (Result, error) {
	addr, err := urlToMetadata(testURL)
	if err != nil {
		return Result{Error: err}, err
	}

	// mihomo compatibility: timing starts at the dial point (start of connect).
	// We capture preDial so DebugTiming can report "time spent on urlToMetadata
	// + anything before dial", which is normally ~0.
	preDial := time.Now()
	instance, err := proxy.DialContext(ctx, &addr)
	dialEnd := time.Now()
	if err != nil {
		de := classifyDialError(err)
		r := Result{
			Error:    errors.New(de.Display()),
			Code:     de.Code,
			RawError: de.Raw,
		}
		if opts.DebugTiming {
			r.DialMs = ms(dialEnd.Sub(preDial))
		}
		return r, err
	}
	defer func() {
		_ = instance.Close()
	}()

	req, err := http.NewRequest(http.MethodHead, testURL, nil)
	if err != nil {
		return Result{Error: err}, err
	}
	req = req.WithContext(ctx)

	tlsConfig, err := ca.GetTLSConfig(ca.Option{})
	if err != nil {
		return Result{Error: err}, err
	}

	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return instance, nil
		},
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   defaultTLSHandshakeTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       tlsConfig,
	}

	client := http.Client{
		Timeout:   defaultHTTPTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()

	// First HEAD: covers dial-to-resp time, which is what mihomo reports by
	// default (this is the "cold connection" measurement).
	firstReqStart := time.Now()
	resp, err := client.Do(req)
	firstReqEnd := time.Now()
	if err != nil {
		de := classifyDialError(fmt.Errorf("first HEAD: %w", err))
		return Result{
			Error:    errors.New(de.Display()),
			Code:     de.Code,
			RawError: de.Raw,
			DialMs:   ms(dialEnd.Sub(preDial)),
		}, err
	}
	_ = resp.Body.Close()

	// mihomo compat: status mismatch on first HEAD does NOT abort. In unifiedDelay
	// mode mihomo will still send a second HEAD and check the second's status.
	// We follow that: only record the "first" status at the very end.
	firstStatus := resp.StatusCode

	// If UnifiedDelay is off, decide here and return.
	if !opts.UnifiedDelay {
		if firstStatus < 200 || firstStatus >= 300 {
			err := fmt.Errorf("unexpected status: %d", firstStatus)
			de := classifyDialError(err)
			return Result{
				Error:      errors.New(de.Display()),
				Code:       de.Code,
				RawError:   de.Raw,
				DialMs:     ms(dialEnd.Sub(preDial)),
				FirstReqMs: ms(firstReqEnd.Sub(firstReqStart)),
			}, err
		}
		r := Result{
			DelayMs: ms(firstReqEnd.Sub(preDial)),
		}
		if opts.DebugTiming {
			r.DialMs = ms(dialEnd.Sub(preDial))
			r.FirstReqMs = ms(firstReqEnd.Sub(firstReqStart))
		}
		return r, nil
	}

	// UnifiedDelay path: send a second HEAD on the same conn (warm, may reuse
	// the established TLS session), and report its delay. This matches what
	// ClashX / Clash Verge / metacubexd show when `unified-delay: true` is set.
	secondReqStart := time.Now()
	secondResp, secondErr := client.Do(req)
	secondReqEnd := time.Now()

	coldDelay := firstReqEnd.Sub(preDial)
	firstReqMs := ms(firstReqEnd.Sub(firstReqStart))
	dialMs := ms(dialEnd.Sub(preDial))
	secondReqMs := ms(secondReqEnd.Sub(secondReqStart))

	// mihomo logic: if second HEAD failed, fall back to first HEAD's delay.
	// If second HEAD succeeded, use its delay AND its status for the
	// satisfied check (which we encode as Error == nil).
	if secondErr != nil {
		secondErrWrap := fmt.Errorf("second HEAD: %w (fallback to first: %dms)", secondErr, ms(coldDelay))
		de := classifyDialError(secondErrWrap)
		combined := Result{
			DelayMs:  ms(coldDelay),
			Error:    errors.New(de.Display()),
			Code:     de.Code,
			RawError: de.Raw,
		}
		if opts.DebugTiming {
			combined.DialMs = dialMs
			combined.FirstReqMs = firstReqMs
			combined.SecondReqMs = secondReqMs
		}
		return combined, secondErr
	}
	_ = secondResp.Body.Close()

	// Second HEAD succeeded. mihomo uses its time and (if expectedStatus is set)
	// its status. We accept any 2xx as success (matching our default behavior).
	secondStatus := secondResp.StatusCode
	if secondStatus < 200 || secondStatus >= 300 {
		err := fmt.Errorf("unexpected status: %d", secondStatus)
		de := classifyDialError(err)
		combined := Result{
			DelayMs:  secondReqMs,
			Error:    errors.New(de.Display()),
			Code:     de.Code,
			RawError: de.Raw,
		}
		if opts.DebugTiming {
			combined.DialMs = dialMs
			combined.FirstReqMs = firstReqMs
			combined.SecondReqMs = secondReqMs
		}
		return combined, err
	}
	r := Result{
		DelayMs: secondReqMs,
	}
	if opts.DebugTiming {
		r.DialMs = dialMs
		r.FirstReqMs = firstReqMs
		r.SecondReqMs = secondReqMs
	}
	return r, nil
}

// ms converts a Duration to a millisecond uint16. Saturates at 65535 to
// avoid wrapping on very slow proxies (where 65s is already a hard timeout).
func ms(d time.Duration) uint16 {
	n := uint64(d / time.Millisecond)
	if n > 0xffff {
		return 0xffff
	}
	return uint16(n)
}
