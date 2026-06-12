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
	"text/tabwriter"
	"time"

	"github.com/xunull/node-latency/internal/api"
	"github.com/xunull/node-latency/internal/latency"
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
	)
	flag.Parse()

	if *subscription == "" && *filePath == "" {
		fmt.Fprintln(os.Stderr, "must provide -url or -file")
		flag.Usage()
		os.Exit(2)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	runCtx, runCancel := context.WithTimeout(ctx, *maxWait)
	defer runCancel()

	// Load bytes
	var (
		buf    []byte
		source_ string
		err    error
	)
	if *subscription != "" {
		buf, err = source.LoadHTTP(runCtx, *subscription)
		source_ = "subscription"
	} else {
		buf, err = source.LoadFile(*filePath)
		source_ = "file"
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

	// Build filter
	flt, err := latency.CompileFilter(*filter, *exclude, *types)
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

	results := latency.RunAll(runCtx, proxies, cfg)

	if err := emit(*format, source_, results, *debugTiming); err != nil {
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

func emit(format, sourceLabel string, results []latency.RunResult, debugTiming bool) error {
	switch format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Source  string             `json:"source"`
			Results []latency.RunResult `json:"results"`
		}{Source: sourceLabel, Results: results})
	case "table":
		return emitTable(os.Stdout, results, debugTiming)
	default:
		return fmt.Errorf("unknown output format: %s", format)
	}
}

func emitTable(w *os.File, results []latency.RunResult, debugTiming bool) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	header := "STATUS\tNAME\tTYPE\tDELAY (ms)\tDURATION (ms)\tERROR"
	if debugTiming {
		header = "STATUS\tNAME\tTYPE\tDELAY\tDIAL\tFIRST\tSECOND\tDURATION\tERROR"
	}
	if _, err := fmt.Fprintln(tw, header); err != nil {
		return err
	}
	for _, r := range results {
		status := "ALIVE"
		if !r.Alive {
			status = "DEAD"
		}
		errStr := r.Error
		if len(errStr) > 60 {
			errStr = errStr[:57] + "..."
		}
		if debugTiming {
			if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%d\t%d\t%s\n",
				status, r.Name, r.Type, r.Delay, r.DialMs, r.FirstReqMs, r.SecondReqMs, r.Duration, errStr); err != nil {
				return err
			}
		} else {
			if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\n",
				status, r.Name, r.Type, r.Delay, r.Duration, errStr); err != nil {
				return err
			}
		}
	}
	alive := 0
	for _, r := range results {
		if r.Alive {
			alive++
		}
	}
	if _, err := fmt.Fprintf(tw, "\n%d alive / %d total\n", alive, len(results)); err != nil {
		return err
	}
	return tw.Flush()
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
