// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// HTTP API: synchronous, request-scoped latency test.
//   POST /test   {subscription?|file?|testUrl?,concurrency?,timeout?,filter?,excludeFilter?,type?}
//                → {format, count, alive, results:[{name,type,delay,alive,error}]}
//   GET  /health → {status:"ok"}

// Package api exposes a minimal HTTP frontend so the same logic can be driven
// from a shell one-liner, a script, or a dashboard. The handler is stateless —
// every request is independent and returns when its dial+HEAD pipeline finishes.

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/xunull/node-latency/internal/latency"
	"github.com/xunull/node-latency/internal/source"

	C "github.com/metacubex/mihomo/constant"
)

// Request is the JSON body of POST /test. All fields optional except the source
// (subscription or file). At least one of Subscription / File must be non-empty.
type Request struct {
	Subscription   string `json:"subscription,omitempty"`
	File           string `json:"file,omitempty"`
	TestURL        string `json:"testUrl,omitempty"`
	Concurrency    int    `json:"concurrency,omitempty"`
	TimeoutMS      int    `json:"timeoutMs,omitempty"`
	Filter         string `json:"filter,omitempty"`
	ExcludeFilter  string `json:"excludeFilter,omitempty"`
	Type           string `json:"type,omitempty"`
	MaxWaitSeconds int    `json:"maxWaitSeconds,omitempty"` // hard cap on handler time
	// UnifiedDelay: nil = use DefaultConfig (warm latency, 2-HEAD, matches
	// GUI clients); *true = explicitly enable; *false = explicitly disable
	// (cold latency, 1-HEAD). *bool distinguishes "not set" from "set false".
	UnifiedDelay   *bool  `json:"unifiedDelay,omitempty"`
	DebugTiming    bool   `json:"debugTiming,omitempty"`
}

// Response is the JSON body returned by POST /test.
type Response struct {
	Format   string           `json:"format"`
	Count    int              `json:"count"`
	Alive    int              `json:"alive"`
	Duration int64            `json:"durationMs"`
	Results  []latency.RunResult `json:"results"`
}

// DefaultMaxWaitSeconds is the hard cap on how long one /test call may run.
const DefaultMaxWaitSeconds = 180

// DefaultTestURL mirrors mihomo's constant.DefaultTestURL.
const DefaultTestURL = "https://www.gstatic.com/generate_204"

// Handler is the http.Handler that serves /test and /health. Construct via New.
type Handler struct{}

// New constructs a new Handler. The handler holds no state.
func New() *Handler {
	return &Handler{}
}

// Register attaches the handler's routes to a mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("/test", h.handleTest)
	mux.HandleFunc("/health", h.handleHealth)
}

func (h *Handler) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) handleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req Request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Subscription == "" && req.File == "" {
		http.Error(w, "must provide 'subscription' or 'file'", http.StatusBadRequest)
		return
	}

	maxWait := DefaultMaxWaitSeconds
	if req.MaxWaitSeconds > 0 {
		maxWait = req.MaxWaitSeconds
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(maxWait)*time.Second)
	defer cancel()

	t0 := time.Now()
	buf, format, err := fetch(ctx, req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	mappings, realFormat, err := source.ParseUniversal(buf)
	if err != nil {
		http.Error(w, "parse: "+err.Error(), http.StatusBadRequest)
		return
	}
	if realFormat != "" {
		format = realFormat
	}

	flt, err := latency.CompileFilter(req.Filter, req.ExcludeFilter, req.Type)
	if err != nil {
		http.Error(w, "filter: "+err.Error(), http.StatusBadRequest)
		return
	}

	proxiesAny, err := source.BuildProxies(mappings)
	if err != nil {
		http.Error(w, "build: "+err.Error(), http.StatusBadRequest)
		return
	}
	proxies := make([]C.Proxy, 0, len(proxiesAny))
	for _, p := range proxiesAny {
		proxies = append(proxies, p.(C.Proxy))
	}

	cfg := latency.DefaultConfig(orDefault(req.TestURL, DefaultTestURL))
	if req.Concurrency > 0 {
		cfg.Concurrency = req.Concurrency
	}
	if req.TimeoutMS > 0 {
		cfg.Timeout = time.Duration(req.TimeoutMS) * time.Millisecond
	}
	cfg.Filter = flt
	if req.UnifiedDelay != nil {
		cfg.UnifiedDelay = *req.UnifiedDelay
	}
	cfg.DebugTiming = req.DebugTiming

	results := latency.RunAll(ctx, proxies, cfg)
	alive := 0
	for _, r := range results {
		if r.Alive {
			alive++
		}
	}
	writeJSON(w, http.StatusOK, Response{
		Format:   format,
		Count:    len(results),
		Alive:    alive,
		Duration: time.Since(t0).Milliseconds(),
		Results:  results,
	})
}

func fetch(ctx context.Context, req Request) ([]byte, string, error) {
	if req.Subscription != "" {
		buf, err := source.LoadHTTP(ctx, req.Subscription)
		return buf, "subscription", err
	}
	buf, err := source.LoadFile(req.File)
	return buf, "file", err
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(body); err != nil {
		fmt.Fprintf(w, "encode error: %v", err)
	}
}
