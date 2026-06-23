// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

package clashapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDelay_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/delay") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"delay":123}`))
	}))
	defer srv.Close()

	// A name with CJK + a pipe exercises url.PathEscape on the path segment.
	ms, alive, err := tcpClientFor(srv).Delay(context.Background(), "🇺🇸美国HY2-03|1.0X", "", 0)
	if err != nil {
		t.Fatalf("Delay: %v", err)
	}
	if !alive || ms != 123 {
		t.Errorf("want (123, alive), got (%d, %v)", ms, alive)
	}
}

func TestDelay_NodeDownIsNotAnError(t *testing.T) {
	// mihomo answers 408 + {"message":...} when the proxy fails its probe.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestTimeout)
		_, _ = w.Write([]byte(`{"message":"An error occurred in the delay test"}`))
	}))
	defer srv.Close()

	ms, alive, err := tcpClientFor(srv).Delay(context.Background(), "deadnode", "", 0)
	if err != nil {
		t.Fatalf("a down node must not be an error, got %v", err)
	}
	if alive || ms != 0 {
		t.Errorf("want (0, dead), got (%d, %v)", ms, alive)
	}
}

func TestDelay_Unauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	_, _, err := tcpClientFor(srv).Delay(context.Background(), "node", "", 0)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want 401 error, got %v", err)
	}
}

func TestDelay_NotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, _, err := tcpClientFor(srv).Delay(context.Background(), "ghost", "", 0)
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("want not-found error, got %v", err)
	}
}

func TestCurrentNodeDelay_ResolvesThenProbes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connections":
			_, _ = w.Write([]byte(`{"connections":[{"chains":["🇺🇸美国HY2-03","🚀 节点选择"]}]}`))
		case strings.HasSuffix(r.URL.Path, "/delay"):
			_, _ = w.Write([]byte(`{"delay":88}`))
		default:
			_, _ = w.Write([]byte(proxiesGlobalDirect))
		}
	}))
	defer srv.Close()

	nd, err := tcpClientFor(srv).CurrentNodeDelay(context.Background(), "GLOBAL", "", 0)
	if err != nil {
		t.Fatalf("CurrentNodeDelay: %v", err)
	}
	if nd.Node != "🇺🇸美国HY2-03" {
		t.Errorf("node: want 🇺🇸美国HY2-03, got %q", nd.Node)
	}
	if nd.Source != "connections" {
		t.Errorf("source: want connections, got %q", nd.Source)
	}
	if !nd.Alive || nd.DelayMS != 88 {
		t.Errorf("want (88, alive), got (%d, %v)", nd.DelayMS, nd.Alive)
	}
}
