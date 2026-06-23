// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Minimal JSON shapes for the mihomo (Clash.Meta) RESTful API that Clash Verge
// Rev embeds. We only decode the fields we need; mihomo returns much more.

package clashapi

// proxiesResp is GET /proxies. The map is keyed by proxy/group name.
type proxiesResp struct {
	Proxies map[string]proxyNode `json:"proxies"`
}

// proxyNode is one entry in /proxies. A group (Selector/URLTest/Fallback/...)
// has a non-empty Now (its current pick) and a populated All. A leaf proxy
// (Hysteria2/Shadowsocks/Direct/...) has Now == "" (mihomo sends null).
type proxyNode struct {
	Type string   `json:"type"`
	Now  string   `json:"now"`
	All  []string `json:"all"`
}

// connectionsResp is GET /connections.
type connectionsResp struct {
	Connections []connection `json:"connections"`
}

// connection is one active connection. Chains is the proxy chain in reverse
// order: Chains[0] is the actual exit node, later entries are the groups it
// passed through. Calibrated against live Clash Verge data:
//
//	"chains": ["DIRECT", "🎯 全球直连"]   → exit = DIRECT, via group 全球直连
//	"chains": ["🇺🇸美国HY2-03", "🚀 节点选择"] → exit = 🇺🇸美国HY2-03
type connection struct {
	Chains []string `json:"chains"`
}

// Result is what CurrentNode returns. Node is the resolved leaf proxy name.
// Source records how it was determined: "connections" (aggregated from live
// traffic) or "proxies" (resolved from a selector group's current pick).
type Result struct {
	Node   string `json:"node"`
	Source string `json:"source"`
	Group  string `json:"group,omitempty"`
}
