// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Human-friendly classifier for dial / handshake errors. Translates raw
// mihomo / Go network error strings into:
//   - a stable code (program consumers: scripts, dashboards)
//   - a Chinese message (CLI display)
//   - an optional hint (CLI display, only for high-frequency errors)
//
// The classifier is the boundary between mihomo's technical error chain
// and what end users see in the terminal. It does NOT replace the raw
// error — `Raw` is preserved for unknown cases so debugging is never
// lost.

package latency

import (
	"errors"
	"strings"
)

// DialError is the classifier's output. All fields are plain values so
// the struct is safe to copy, compare, and pass through goroutines.
type DialError struct {
	// Code is a stable machine-readable identifier. Stable across
	// node-latency versions; safe for scripts to switch on.
	Code string

	// Message is a Chinese sentence describing what went wrong. The
	// terminal and JSON both display this.
	Message string

	// Hint is an optional troubleshooting tip. Empty for rare errors
	// where a tip would just be noise. When non-empty, displayed
	// after Message joined by " · ".
	Hint string

	// Raw is the original error.Error() string. Always populated.
	// For unknown errors it ends up in Hint ("原始: <raw>"); for
	// classified errors it stays in the struct for JSON consumers
	// (the `rawError` field in RunResult).
	Raw string
}

// Display formats the user-facing string: message + optional hint
// joined by " · ". This is what the table's ERROR column and the
// JSON `error` field both show.
func (d DialError) Display() string {
	if d.Hint == "" {
		return d.Message
	}
	return d.Message + " · " + d.Hint
}

// classification is one row of the matching table. The table is
// ordered: first match wins. Substring match is case-sensitive
// (mihomo error messages are ASCII).
type classification struct {
	pattern string // substring to look for in the unwrapped error chain
	code    string // stable code
	message string // Chinese message
	hint    string // troubleshooting tip; "" means no hint
}

// classifications is ordered most-specific first. "first HEAD: ..." and
// "failed to create session: ..." must precede "dial: ..." so the more
// specific pattern wins. Order is part of the contract — do not reorder
// without also updating the test in errors_test.go.
var classifications = []classification{
	{
		// The "first HEAD" prefix is added by node-latency itself in
		// urltest.go. mihomo's dial is sometimes lazy (returns a
		// conn that's only validated on first use), so this error
		// fires in TWO scenarios we can't reliably distinguish from
		// the string alone:
		//   (a) dial succeeded, test URL is unreachable → swap -test-url
		//   (b) dial itself is broken (e.g. wrong IP, RST) → check proxy
		// The hint covers both so the user picks the right next step.
		pattern: "first HEAD: ",
		code:    "test_url_unreachable",
		message: "测试地址不可达",
		hint:    "换 -test-url 试试;如果多次都这样,检查代理 IP / 端口是否可达",
	},
	{
		pattern: "failed to create session: context deadline exceeded",
		code:    "handshake_timeout",
		message: "协议握手超时",
		hint:    "服务器响应慢或 RTT 过高,可调大 -timeout",
	},
	{
		pattern: "failed to create session: EOF",
		code:    "handshake_rejected",
		message: "节点拒绝了连接",
		hint:    "密码 / UUID / SNI 配错,或节点端口被换协议",
	},
	{
		pattern: "failed to create session: ",
		code:    "handshake_failed",
		message: "协议握手失败",
		hint:    "",
	},
	{
		pattern: "dial: context deadline exceeded",
		code:    "unreachable",
		message: "节点无法连通",
		hint:    "网络不可达 / 防火墙丢包 / 服务器宕机",
	},
	{
		pattern: "dial: ",
		code:    "dial_failed",
		message: "拨号失败",
		hint:    "",
	},
	{
		// HTTP status check failures from urltest.go (e.g. when the
		// proxy returns 502). The status code is preserved in the
		// Message via extractStatusCodeFromErr below.
		pattern: "unexpected status: ",
		code:    "unexpected_status",
		message: "节点返回了非预期状态码",
		hint:    "",
	},
}

// classifyDialError translates a dial/handshake error into a DialError.
// It walks the entire %w wrap chain and matches the concatenation
// against the classifications table (first match wins). Falls back to
// "unknown" with the raw error string in Hint so debugging is never
// lost — even if mihomo adds a new error class in a future version.
//
// err == nil returns the zero DialError.
func classifyDialError(err error) DialError {
	if err == nil {
		return DialError{}
	}
	raw := err.Error()
	chain := errChain(err)

	for _, c := range classifications {
		if strings.Contains(chain, c.pattern) {
			msg := c.message
			// Special-case: for unexpected_status we want the actual
			// status code in the message ("节点返回了非预期状态码 502"),
			// not just a generic "节点返回了非预期状态码".
			if c.code == "unexpected_status" {
				if code := extractStatusCodeFromErr(err); code != "" {
					msg = c.message + " " + code
				}
			}
			return DialError{
				Code:    c.code,
				Message: msg,
				Hint:    c.hint,
				Raw:     raw,
			}
		}
	}
	return DialError{
		Code:    "unknown",
		Message: "节点无法连通",
		Hint:    "原始: " + raw,
		Raw:     raw,
	}
}

// errChain concatenates Error() of err and all its %w descendants,
// separated by spaces. This lets the matcher see any layer's wording,
// which matters because mihomo may wrap an error before we wrap it
// again in urltest.go.
func errChain(err error) string {
	var sb strings.Builder
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		if sb.Len() > 0 {
			sb.WriteString(" ")
		}
		sb.WriteString(cur.Error())
	}
	return sb.String()
}

// extractStatusCodeFromErr walks the wrap chain looking for a string
// of the form "unexpected status: <digits>" and returns the digits.
// Returns "" if no such pattern is found.
func extractStatusCodeFromErr(err error) string {
	const marker = "unexpected status: "
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		s := cur.Error()
		idx := strings.Index(s, marker)
		if idx < 0 {
			continue
		}
		rest := s[idx+len(marker):]
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		if end > 0 {
			return rest[:end]
		}
	}
	return ""
}
