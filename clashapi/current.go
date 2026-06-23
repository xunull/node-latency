// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// CurrentNode determines which proxy node Clash Verge is currently using.
//
// Semantics (D1): connections-first, group-now fallback.
//
//	┌─ GET /connections ─────────────────────────────────────────────┐
//	│  tally Chains[0] across active connections, skipping            │
//	│  DIRECT / REJECT (not real proxy nodes).                        │
//	│  any proxy node? → return the most frequent one.                │
//	└────────────────────────────────────────────────────────────────┘
//	            │ no active proxied connections (idle)
//	            ▼
//	┌─ GET /proxies ─────────────────────────────────────────────────┐
//	│  resolve <group>.now, following group→group until a leaf        │
//	│  proxy (now == ""). Guards against cycles and runaway depth.    │
//	└────────────────────────────────────────────────────────────────┘

package clashapi

import (
	"context"
	"fmt"
	"sort"
)

// maxResolveDepth bounds the group→group recursion in case of a malformed
// config that nests groups absurdly deep (the cycle guard catches loops; this
// catches pathological-but-acyclic depth).
const maxResolveDepth = 32

// isSpecial reports whether name is a pseudo-outbound, not a real proxy node.
func isSpecial(name string) bool { return name == "DIRECT" || name == "REJECT" }

// CurrentNode returns the proxy node Clash Verge is currently using. group is
// the selector group consulted only on the idle fallback path (e.g. "GLOBAL"
// or "🚀 节点选择").
func (c *Client) CurrentNode(ctx context.Context, group string) (Result, error) {
	// 1) Live traffic: the most truthful answer when connections exist.
	var conns connectionsResp
	if err := c.doGET(ctx, "/connections", &conns); err != nil {
		return Result{}, err
	}
	tally := map[string]int{}
	for _, cn := range conns.Connections {
		if len(cn.Chains) == 0 {
			continue
		}
		node := cn.Chains[0] // calibrated: index 0 is the exit/leaf node
		if isSpecial(node) {
			continue // direct/blocked traffic is not a proxy node
		}
		tally[node]++
	}
	if len(tally) > 0 {
		return Result{Node: mostFrequent(tally), Source: "connections"}, nil
	}

	// 2) Idle fallback: resolve the selector group's current pick to a leaf.
	var px proxiesResp
	if err := c.doGET(ctx, "/proxies", &px); err != nil {
		return Result{}, err
	}
	leaf, err := resolveLeaf(px.Proxies, group)
	if err != nil {
		return Result{}, err
	}
	return Result{Node: leaf, Source: "proxies", Group: group}, nil
}

// mostFrequent returns the key with the highest count; ties break by name
// ascending so the result is deterministic.
func mostFrequent(tally map[string]int) string {
	type kv struct {
		k string
		n int
	}
	arr := make([]kv, 0, len(tally))
	for k, n := range tally {
		arr = append(arr, kv{k, n})
	}
	sort.Slice(arr, func(i, j int) bool {
		if arr[i].n != arr[j].n {
			return arr[i].n > arr[j].n
		}
		return arr[i].k < arr[j].k
	})
	return arr[0].k
}

// resolveLeaf walks start's .now chain until it reaches a leaf proxy (now == "").
// A group whose now points at another group is followed; DIRECT/REJECT and real
// protocol nodes have an empty now and terminate the walk.
func resolveLeaf(proxies map[string]proxyNode, start string) (string, error) {
	cur := start
	visited := map[string]bool{}
	for depth := 0; depth < maxResolveDepth; depth++ {
		p, ok := proxies[cur]
		if !ok {
			return "", fmt.Errorf("代理/组 %q 不存在 (用 -clash-group 指定正确的组名)", cur)
		}
		if p.Now == "" {
			return cur, nil // leaf reached
		}
		if visited[cur] {
			return "", fmt.Errorf("代理组解析成环,停在 %q", cur)
		}
		visited[cur] = true
		cur = p.Now
	}
	return "", fmt.Errorf("代理组嵌套超过 %d 层,疑似异常配置", maxResolveDepth)
}
