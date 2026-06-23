// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package clashapi

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mihomoMux builds a fake mihomo API serving the given /proxies and
// /connections JSON bodies. A 401 body is served when authStatus is set.
func mihomoMux(proxiesJSON, connectionsJSON string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/proxies", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(proxiesJSON))
	})
	mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(connectionsJSON))
	})
	return mux
}

// tcpClientFor points a Client at an httptest server (TCP path).
func tcpClientFor(srv *httptest.Server) *Client {
	return &Client{httpClient: srv.Client(), baseURL: srv.URL, via: "tcp"}
}

const proxiesGlobalDirect = `{"proxies":{
  "GLOBAL":{"type":"Selector","now":"🎯 全球直连","all":["🎯 全球直连","🚀 节点选择"]},
  "🎯 全球直连":{"type":"Selector","now":"DIRECT","all":["DIRECT"]},
  "🚀 节点选择":{"type":"Selector","now":"🇺🇸美国HY2-03","all":["🇺🇸美国HY2-03"]},
  "DIRECT":{"type":"Direct","now":""},
  "🇺🇸美国HY2-03":{"type":"Hysteria2","now":""}
}}`

func TestCurrentNode_ConnectionsWins(t *testing.T) {
	conns := `{"connections":[
	  {"chains":["🇺🇸美国HY2-03","🚀 节点选择"]},
	  {"chains":["🇺🇸美国HY2-03","🚀 节点选择"]},
	  {"chains":["DIRECT","🎯 全球直连"]},
	  {"chains":["🇯🇵日本HY2-03","🚀 节点选择"]}
	]}`
	srv := httptest.NewServer(mihomoMux(proxiesGlobalDirect, conns))
	defer srv.Close()

	res, err := tcpClientFor(srv).CurrentNode(context.Background(), "GLOBAL")
	if err != nil {
		t.Fatalf("CurrentNode: %v", err)
	}
	if res.Source != "connections" {
		t.Errorf("source: want connections, got %q", res.Source)
	}
	// 🇺🇸美国HY2-03 appears twice, 🇯🇵日本 once, DIRECT skipped → US wins.
	if res.Node != "🇺🇸美国HY2-03" {
		t.Errorf("node: want 🇺🇸美国HY2-03, got %q", res.Node)
	}
}

func TestCurrentNode_AllDirectFallsBack(t *testing.T) {
	// Only DIRECT/REJECT traffic → no proxy node from connections → fall back.
	conns := `{"connections":[
	  {"chains":["DIRECT","🎯 全球直连"]},
	  {"chains":["REJECT","🛑 全球拦截"]}
	]}`
	srv := httptest.NewServer(mihomoMux(proxiesGlobalDirect, conns))
	defer srv.Close()

	res, err := tcpClientFor(srv).CurrentNode(context.Background(), "🚀 节点选择")
	if err != nil {
		t.Fatalf("CurrentNode: %v", err)
	}
	if res.Source != "proxies" {
		t.Errorf("source: want proxies, got %q", res.Source)
	}
	if res.Node != "🇺🇸美国HY2-03" {
		t.Errorf("node: want 🇺🇸美国HY2-03, got %q", res.Node)
	}
	if res.Group != "🚀 节点选择" {
		t.Errorf("group: want 🚀 节点选择, got %q", res.Group)
	}
}

func TestCurrentNode_EmptyConnectionsResolvesNestedGroup(t *testing.T) {
	srv := httptest.NewServer(mihomoMux(proxiesGlobalDirect, `{"connections":[]}`))
	defer srv.Close()

	// GLOBAL → 🎯 全球直连 → DIRECT (leaf). Tests group→group recursion.
	res, err := tcpClientFor(srv).CurrentNode(context.Background(), "GLOBAL")
	if err != nil {
		t.Fatalf("CurrentNode: %v", err)
	}
	if res.Node != "DIRECT" || res.Source != "proxies" {
		t.Errorf("want DIRECT via proxies, got node=%q source=%q", res.Node, res.Source)
	}
}

func TestCurrentNode_GroupNotFound(t *testing.T) {
	srv := httptest.NewServer(mihomoMux(proxiesGlobalDirect, `{"connections":[]}`))
	defer srv.Close()

	_, err := tcpClientFor(srv).CurrentNode(context.Background(), "不存在的组")
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("want not-found error, got %v", err)
	}
}

func TestResolveLeaf_CycleGuard(t *testing.T) {
	proxies := map[string]proxyNode{
		"A": {Type: "Selector", Now: "B"},
		"B": {Type: "Selector", Now: "A"},
	}
	_, err := resolveLeaf(proxies, "A")
	if err == nil || !strings.Contains(err.Error(), "成环") {
		t.Fatalf("want cycle error, got %v", err)
	}
}

func TestMostFrequent_TieBreaksByName(t *testing.T) {
	// b and a both 2; a sorts first.
	got := mostFrequent(map[string]int{"b": 2, "a": 2, "c": 1})
	if got != "a" {
		t.Errorf("tie-break: want a, got %q", got)
	}
}

func TestDoGET_Unauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	_, err := tcpClientFor(srv).CurrentNode(context.Background(), "GLOBAL")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want 401 error, got %v", err)
	}
}

// TestCurrentNode_OverUnixSocket exercises the real unix-socket transport that
// NewClient selects on macOS/Linux, end to end.
func TestCurrentNode_OverUnixSocket(t *testing.T) {
	// Unix socket paths are capped (~104 bytes on macOS), so t.TempDir()'s long
	// path under /var/folders overflows. Use a short /tmp path instead.
	dir, err := os.MkdirTemp("/tmp", "ndl")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "v.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	srv := &http.Server{Handler: mihomoMux(proxiesGlobalDirect, `{"connections":[]}`)}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	c, err := NewClient(Options{SocketPath: sock})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.via != "socket" {
		t.Fatalf("want socket transport, got %q", c.via)
	}
	res, err := c.CurrentNode(context.Background(), "🚀 节点选择")
	if err != nil {
		t.Fatalf("CurrentNode over socket: %v", err)
	}
	if res.Node != "🇺🇸美国HY2-03" {
		t.Errorf("node: want 🇺🇸美国HY2-03, got %q", res.Node)
	}
}

func TestNewClient_FallsBackToTCPWhenNoSocket(t *testing.T) {
	c, err := NewClient(Options{SocketPath: "/nonexistent/path/verge.sock", APIURL: "http://127.0.0.1:9090"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.via != "tcp" {
		t.Errorf("want tcp fallback, got %q", c.via)
	}
}
