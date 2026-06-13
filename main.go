// node-latency: minimal CLI to measure proxy latency from a subscription or
// mihomo-style config file. Reuses mihomo's protocol implementations and URLTest
// pipeline; does NOT start mihomo's tunnel/inbound/DNS subsystems.
//
//	Usage:
//	  node-latency -url https://airport.example.com/sub
//	  node-latency -file ./proxies.yaml
//	  node-latency -url ... -api :8888          # also start HTTP API
//	  node-latency -url ... -filter '香港|HK' -type ss,vmess
//
// All flags are optional except at least one of -url or -file.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/xunull/node-latency/internal/api"
	"github.com/xunull/node-latency/internal/config"
	"github.com/xunull/node-latency/internal/latency"
	"github.com/xunull/node-latency/internal/output"
	"github.com/xunull/node-latency/internal/source"

	C "github.com/metacubex/mihomo/constant"
)

const defaultTestURL = "https://www.gstatic.com/generate_204"

func main() {
	var (
		subscription = flag.String("url", "", "subscription URL (base64 URI list or mihomo config)")
		filePath     = flag.String("file", "", "local config file (YAML or JSON)")
		testURL      = flag.String("test-url", defaultTestURL, "URL to HEAD through each proxy (comma-separated for multiple)")
		concurrency  = flag.Int("concurrency", 50, "max parallel probes")
		timeout      = flag.Duration("timeout", 5*time.Second, "per-proxy dial+HEAD timeout")
		filter       = flag.String("filter", "", "name regex: only test matching proxies")
		exclude      = flag.String("exclude-filter", "", "name regex: skip matching proxies")
		types        = flag.String("type", "", "comma-separated proxy type allowlist (e.g. ss,vmess,trojan)")
		apiAddr       = flag.String("api", "", "if set, also start HTTP API on this address (e.g. :8888)")
		maxWait       = flag.Duration("max-wait", 3*time.Minute, "overall wall clock cap for the test run")
		format        = flag.String("output", "table", "output format: table or json")
		unifiedDelay  = flag.Bool("unified-delay", true, "send a second HEAD and report warm latency, matching mihomo's unified-delay: true and what ClashX/Clash Verge display by default. Pass --unified-delay=false to get the cold-connection measurement instead (includes TCP+TLS+protocol handshake + first request).")
		debugTiming   = flag.Bool("debug-timing", false, "include dial/first/second ms in the output (table adds 3 columns, JSON adds 3 fields)")
		noColor       = flag.Bool("no-color", false, "suppress ANSI color codes in the table (useful when piping to files or non-TTY)")
		watch         = flag.Duration("watch", 0, "if > 0, re-run probe every interval (e.g. -watch 5m). prints only state changes. incompatible with -output json and -api (D3).")
		watchHeartbeat = flag.Int("watch-heartbeat", 0, "print heartbeat line every N ticks of quiet (0 = never, default). 0 is the steady-state; users opt in to a periodic alive/total summary.")
		watchDegradationThreshold = flag.Int("watch-degradation-threshold", 30, "report latency change if delta > N%% of previous (default 30, D1).")
		subname = flag.String("subname", "", "use a named subscription from ~/.config/node-latency/config.yaml (XDG-aware). If -url is also set, -url wins and a warning is printed. See `internal/config` for the schema.")
	)
	flag.Parse()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	runCtx, runCancel := context.WithTimeout(ctx, *maxWait)
	defer runCancel()

	// Resolve source: -url > -subname(config) > -file > error. Inside
	// the config package so resolution is unit-tested (not process-spawned).
	resolved, err := config.ResolveSource(config.ResolveOpts{
		URL:           *subscription,
		Subname:       *subname,
		FilePath:      *filePath,
		Filter:        *filter,
		ExcludeFilter: *exclude,
		Type:          *types,
		Writer:        os.Stderr,
	})
	if err != nil {
		die("source: %v", err)
	}

	// Load bytes
	var (
		buf      []byte
		source_ string
	)
	if resolved.IsFile {
		buf, err = source.LoadFile(resolved.Source)
		source_ = "file"
	} else {
		buf, err = source.LoadHTTP(runCtx, resolved.Source)
		source_ = "subscription"
	}
	if err != nil {
		die("load: %v", err)
	}

	mappings, realFormat, err := source.ParseUniversal(buf)
	if err != nil {
		die("parse: %v", err)
	}
	if realFormat != "" {
		source_ = realFormat
	}

	proxiesAny, err := source.BuildProxies(mappings)
	if err != nil {
		die("build: %v", err)
	}
	proxies := make([]C.Proxy, 0, len(proxiesAny))
	for _, p := range proxiesAny {
		proxies = append(proxies, p.(C.Proxy))
	}

	// We support comma-separated test URLs by testing the first one (multi-URL
	// support in the CLI is a v2; the runner already accepts a single URL).
	testURLs := strings.Split(*testURL, ",")
	firstURL := strings.TrimSpace(testURLs[0])

	// Build filter using values resolved by config.ResolveSource: CLI flag
	// wins when set, otherwise the subscription's value applies.
	flt, err := latency.CompileFilter(resolved.Filter, resolved.ExcludeFilter, resolved.Type)
	if err != nil {
		die("filter: %v", err)
	}

	cfg := latency.DefaultConfig(firstURL)
	cfg.Concurrency = *concurrency
	cfg.Timeout = *timeout
	cfg.Filter = flt
	cfg.UnifiedDelay = *unifiedDelay
	cfg.DebugTiming = *debugTiming
	_ = cfg

	// If -api is set, start the API server in parallel; do not block on it.
	if *apiAddr != "" {
		startAPIServer(*apiAddr)
	}

	if *watch > 0 {
		if *format == "json" {
			die("watch mode is incompatible with -output json; use cron + curl for JSON")
		}
		if *apiAddr != "" {
			die("watch mode is incompatible with -api; use cron + curl for HTTP")
		}
		err := latency.Watch(runCtx, latency.WatchOptions{
			Config:         cfg,
			Proxies:        proxies,
			Interval:       *watch,
			DegradationPct: *watchDegradationThreshold,
			HeartbeatTicks: *watchHeartbeat,
			Writer:         os.Stdout,
			ErrWriter:      os.Stderr,
			OnFirstTick: func(results []latency.RunResult) {
				if err := emit("table", source_, results, *debugTiming, *noColor); err != nil {
					die("emit: %v", err)
				}
			},
		})
		if err != nil {
			die("watch: %v", err)
		}
		return
	}

	results := latency.RunAll(runCtx, proxies, cfg)

	if err := emit(*format, source_, results, *debugTiming, *noColor); err != nil {
		die("emit: %v", err)
	}

	// If API mode is enabled, keep the process alive serving requests.
	// Otherwise the API server goroutine would die with the main process
	// before any request lands.
	if *apiAddr != "" {
		fmt.Fprintln(os.Stderr, "API mode: waiting for Ctrl-C to stop")
		<-ctx.Done()
		// Give the API server a graceful shutdown window.
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = apiSrv.Shutdown(shutdownCtx)
	}
}

var apiSrv *http.Server

func emit(format, sourceLabel string, results []latency.RunResult, debugTiming, noColor bool) error {
	switch format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Source  string             `json:"source"`
			Results []latency.RunResult `json:"results"`
		}{Source: sourceLabel, Results: results})
	case "table":
		return output.RenderTable(os.Stdout, results, debugTiming, noColor)
	default:
		return fmt.Errorf("unknown output format: %s", format)
	}
}

func startAPIServer(addr string) {
	mux := http.NewServeMux()
	api.New().Register(mux)
	apiSrv = &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		fmt.Fprintf(os.Stderr, "HTTP API listening on %s\n", addr)
		if err := apiSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "API server error: %v\n", err)
		}
	}()
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "fatal: "+format+"\n", args...)
	os.Exit(1)
}
