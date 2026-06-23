// node-latency: minimal CLI to measure proxy latency from a subscription or
// mihomo-style config file. Reuses mihomo's protocol implementations and URLTest
// pipeline; does NOT start mihomo's tunnel/inbound/DNS subsystems.
//
//	Usage:
//	  node-latency -url https://airport.example.com/sub
//	  node-latency -file ./proxies.yaml
//	  node-latency -url ... -api :8888          # also start HTTP API
//	  node-latency -url ... -filter '香港|HK' -type ss,vmess
//	  node-latency -subname all                  # batch: every config sub
//	  node-latency -subname home,work,backup     # batch: subset
//
// All flags are optional except at least one of -url, -subname, or -file.
// -subname "all" and comma-separated -subname trigger batch mode; -watch,
// -api, and -output json are incompatible with batch (v1).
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

	"github.com/xunull/node-latency/clashapi"
	"github.com/xunull/node-latency/internal/api"
	"github.com/xunull/node-latency/internal/config"
	"github.com/xunull/node-latency/internal/latency"
	"github.com/xunull/node-latency/internal/output"
	"github.com/xunull/node-latency/internal/source"
	"github.com/xunull/node-latency/nodelatency"

	"golang.org/x/sync/errgroup"

	C "github.com/metacubex/mihomo/constant"
)

// defaultTestURL is defined once in the public library package so the CLI flag
// default and the library default never drift.
const defaultTestURL = nodelatency.DefaultTestURL

func main() {
	var (
		subscription              = flag.String("url", "", "subscription URL (base64 URI list or mihomo config)")
		filePath                  = flag.String("file", "", "local config file (YAML or JSON)")
		testURL                   = flag.String("test-url", defaultTestURL, "URL to HEAD through each proxy (comma-separated for multiple)")
		concurrency               = flag.Int("concurrency", 50, "max parallel probes per subscription")
		batchConcurrency          = flag.Int("batch-concurrency", 0, "global cap on in-flight probes across all subscriptions in batch mode (-subname all or comma-separated). 0 = use -concurrency. ignored in single-sub mode.")
		timeout                   = flag.Duration("timeout", 5*time.Second, "per-proxy dial+HEAD timeout")
		filter                    = flag.String("filter", "", "name regex: only test matching proxies")
		exclude                   = flag.String("exclude-filter", "", "name regex: skip matching proxies")
		types                     = flag.String("type", "", "comma-separated proxy type allowlist (e.g. ss,vmess,trojan)")
		apiAddr                   = flag.String("api", "", "if set, also start HTTP API on this address (e.g. :8888)")
		maxWait                   = flag.Duration("max-wait", 3*time.Minute, "overall wall clock cap for the test run")
		format                    = flag.String("output", "table", "output format: table or json")
		unifiedDelay              = flag.Bool("unified-delay", true, "send a second HEAD and report warm latency, matching mihomo's unified-delay: true and what ClashX/Clash Verge display by default. Pass --unified-delay=false to get the cold-connection measurement instead (includes TCP+TLS+protocol handshake + first request).")
		debugTiming               = flag.Bool("debug-timing", false, "include dial/first/second ms in the output (table adds 3 columns, JSON adds 3 fields)")
		noColor                   = flag.Bool("no-color", false, "suppress ANSI color codes in the table (useful when piping to files or non-TTY)")
		watch                     = flag.Duration("watch", 0, "if > 0, re-run probe every interval (e.g. -watch 5m). prints only state changes. incompatible with -output json, -api, and batch mode (-subname all).")
		watchHeartbeat            = flag.Int("watch-heartbeat", 0, "print heartbeat line every N ticks of quiet (0 = never, default). 0 is the steady-state; users opt in to a periodic alive/total summary.")
		watchDegradationThreshold = flag.Int("watch-degradation-threshold", 30, "report latency change if delta > N%% of previous (default 30, D1).")
		desktopNotify             = flag.Bool("desktop-notify", false, "if set, watch mode sends native OS desktop notifications (macOS / Linux / Windows) on state change. opt-in: surprise desktop pings are rude. 5-minute per-node cooldown. requires -watch.")
		subname                   = flag.String("subname", "", "named subscription from ~/.config/node-latency/config.yaml. \"all\" or comma-separated (a,b,c) enables batch mode probing multiple subs in one run. If -url is also set, -url wins and a warning is printed.")
		clashCurrent              = flag.Bool("clash-current", false, "query the node Clash Verge is currently using (via its embedded mihomo API) and print it, then exit. Ignores -url/-subname/-file. Honors -output json.")
		clashGroup                = flag.String("clash-group", "GLOBAL", "selector group to resolve on the idle fallback path of -clash-current (when there are no active proxied connections). Set to your main selector group, e.g. '🚀 节点选择'.")
		clashSecret               = flag.String("clash-secret", "", "secret for Clash Verge's TCP external-controller, used only on the TCP fallback of -clash-current (the unix socket needs none). Overrides CLASH_SECRET.")
	)
	flag.Parse()

	if *batchConcurrency < 0 {
		die("-batch-concurrency must be >= 0 (0 = use -concurrency)")
	}
	effectiveBatch := *batchConcurrency
	if effectiveBatch == 0 {
		effectiveBatch = *concurrency
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	runCtx, runCancel := context.WithTimeout(ctx, *maxWait)
	defer runCancel()

	// -clash-current is a standalone query: it talks to Clash Verge's embedded
	// mihomo API, not a subscription, so it runs before source resolution and
	// exits.
	if *clashCurrent {
		runClashCurrent(runCtx, *clashGroup, *clashSecret, *format)
		return
	}

	batchMode := isBatchSubname(*subname)
	if batchMode {
		if strings.Contains(*subname, ",") && strings.Contains(*subname, "all") {
			die("-subname cannot mix 'all' with comma-separated names; use either -subname all or -subname a,b,c")
		}
		if *watch > 0 {
			die("batch mode (-subname all / comma-separated) is incompatible with -watch (defer to v2)")
		}
		if *apiAddr != "" {
			die("batch mode is incompatible with -api (defer to v2)")
		}
		if *format == "json" {
			die("batch mode is incompatible with -output json (defer to v2)")
		}
	}

	sources := config.ResolveSources(config.ResolveOpts{
		URL:           *subscription,
		Subname:       *subname,
		FilePath:      *filePath,
		Filter:        *filter,
		ExcludeFilter: *exclude,
		Type:          *types,
		Writer:        os.Stderr,
	})

	if len(sources) == 1 && sources[0].Err != nil {
		die("source: %v", sources[0].Err)
	}

	if *apiAddr != "" {
		startAPIServer(*apiAddr)
	}

	testURLs := strings.Split(*testURL, ",")
	firstURL := strings.TrimSpace(testURLs[0])

	if *watch > 0 {
		if *apiAddr != "" {
			die("watch mode is incompatible with -api (defer to v2)")
		}
		runWatch(runCtx, sources[0], firstURL, *concurrency, *timeout, *unifiedDelay, *debugTiming, *noColor, *watch, *watchHeartbeat, *watchDegradationThreshold, *desktopNotify)
	} else {
		if *desktopNotify {
			die("-desktop-notify requires -watch (no probe loop in single-shot mode)")
		}
		if batchMode {
			runBatch(runCtx, ctx, sources, firstURL, *concurrency, effectiveBatch, *timeout, *unifiedDelay, *debugTiming, *noColor)
		} else {
			runOne(runCtx, sources[0], firstURL, *format, *concurrency, *timeout, *unifiedDelay, *debugTiming, *noColor)
		}
	}

	if *apiAddr != "" {
		fmt.Fprintln(os.Stderr, "API mode: waiting for Ctrl-C to stop")
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		_ = apiSrv.Shutdown(shutdownCtx)
	}
}

// isBatchSubname reports whether -subname is in a batch form ("all" or
// contains a comma). Single names like "home" return false.
func isBatchSubname(s string) bool {
	return s == "all" || strings.Contains(s, ",")
}

// loadedSource is the result of loading + parsing + building one
// source's proxies. Err is non-nil when load / parse / build failed.
type loadedSource struct {
	Proxies []C.Proxy
	Err     error
}

// loadSource does the fetch / parse / build pipeline for one source.
// Shared between single-sub and batch paths to keep the error path
// identical ("fatal: load: ...") regardless of mode.
func loadSource(ctx context.Context, src config.ResolveResult) loadedSource {
	var (
		buf []byte
		err error
	)
	if src.IsFile {
		buf, err = source.LoadFile(src.Source)
	} else {
		buf, err = source.LoadHTTP(ctx, src.Source)
	}
	if err != nil {
		return loadedSource{Err: fmt.Errorf("load: %w", err)}
	}
	mappings, _, err := source.ParseUniversal(buf)
	if err != nil {
		return loadedSource{Err: fmt.Errorf("parse: %w", err)}
	}
	proxiesAny, err := source.BuildProxies(mappings)
	if err != nil {
		return loadedSource{Err: fmt.Errorf("build: %w", err)}
	}
	proxies := make([]C.Proxy, 0, len(proxiesAny))
	for _, p := range proxiesAny {
		proxies = append(proxies, p.(C.Proxy))
	}
	return loadedSource{Proxies: proxies}
}

func runOne(runCtx context.Context, src config.ResolveResult, testURL, format string, concurrency int, timeout time.Duration, unifiedDelay, debugTiming, noColor bool) {
	sourceLabel := sourceLabelFor(src)
	loaded := loadSource(runCtx, src)
	if loaded.Err != nil {
		die("%v", loaded.Err)
	}
	proxies := loaded.Proxies

	flt, err := latency.CompileFilter(src.Filter, src.ExcludeFilter, src.Type)
	if err != nil {
		die("filter: %v", err)
	}

	cfg := latency.DefaultConfig(testURL)
	cfg.Concurrency = concurrency
	cfg.Timeout = timeout
	cfg.Filter = flt
	cfg.UnifiedDelay = unifiedDelay
	cfg.DebugTiming = debugTiming

	results := latency.RunAll(runCtx, proxies, cfg)
	if err := emit(format, sourceLabel, results, debugTiming, noColor); err != nil {
		die("emit: %v", err)
	}
}

func runWatch(runCtx context.Context, src config.ResolveResult, testURL string, concurrency int, timeout time.Duration, unifiedDelay, debugTiming, noColor bool, watch time.Duration, heartbeat, degradationPct int, desktopNotify bool) {
	sourceLabel := sourceLabelFor(src)
	loaded := loadSource(runCtx, src)
	if loaded.Err != nil {
		die("%v", loaded.Err)
	}
	proxies := loaded.Proxies

	flt, err := latency.CompileFilter(src.Filter, src.ExcludeFilter, src.Type)
	if err != nil {
		die("filter: %v", err)
	}

	cfg := latency.DefaultConfig(testURL)
	cfg.Concurrency = concurrency
	cfg.Timeout = timeout
	cfg.Filter = flt
	cfg.UnifiedDelay = unifiedDelay
	cfg.DebugTiming = debugTiming

	err = latency.Watch(runCtx, latency.WatchOptions{
		Config:         cfg,
		Proxies:        proxies,
		Interval:       watch,
		DegradationPct: degradationPct,
		HeartbeatTicks: heartbeat,
		DesktopNotify:  desktopNotify,
		Writer:         os.Stdout,
		ErrWriter:      os.Stderr,
		OnFirstTick: func(results []latency.RunResult) {
			if e := emit("table", sourceLabel, results, debugTiming, noColor); e != nil {
				die("emit: %v", e)
			}
		},
	})
	if err != nil {
		die("watch: %v", err)
	}
}

func runBatch(runCtx, ctx context.Context, sources []config.ResolveResult, testURL string, concurrency, batchConcurrency int, timeout time.Duration, unifiedDelay, debugTiming, noColor bool) {
	loaded := make([]loadedSource, len(sources))
	g, _ := errgroup.WithContext(runCtx)
	for i, src := range sources {
		i, src := i, src
		g.Go(func() error {
			loaded[i] = loadSource(runCtx, src)
			return nil
		})
	}
	_ = g.Wait()

	batchSources := make([]latency.BatchSource, len(sources))
	for i, src := range sources {
		name := sourceLabelFor(src)
		if loaded[i].Err != nil {
			batchSources[i] = latency.BatchSource{Name: name, Err: loaded[i].Err}
			continue
		}
		flt, err := latency.CompileFilter(src.Filter, src.ExcludeFilter, src.Type)
		if err != nil {
			batchSources[i] = latency.BatchSource{Name: name, Err: fmt.Errorf("filter: %w", err)}
			continue
		}
		batchSources[i] = latency.BatchSource{
			Name:    name,
			Proxies: flt.Apply(loaded[i].Proxies),
		}
	}

	cfg := latency.DefaultConfig(testURL)
	cfg.Concurrency = concurrency
	cfg.Timeout = timeout
	cfg.UnifiedDelay = unifiedDelay
	cfg.DebugTiming = debugTiming

	results := latency.RunBatch(runCtx, batchSources, latency.BatchOptions{
		PerSub:           cfg,
		BatchConcurrency: batchConcurrency,
	})

	if err := output.RenderBatch(os.Stdout, results, debugTiming, noColor); err != nil {
		die("emit: %v", err)
	}

	if ctx.Err() != nil {
		fmt.Fprintln(os.Stderr, "✗ interrupted")
		os.Exit(130)
	}
}

// runClashCurrent queries Clash Verge's embedded mihomo API for the node it is
// currently using and prints it. group is the selector group consulted only on
// the idle fallback path (no active proxied connections).
func runClashCurrent(ctx context.Context, group, secret, format string) {
	client, err := clashapi.NewClient(clashapi.Options{Secret: secret})
	if err != nil {
		die("clash: %v", err)
	}
	res, err := client.CurrentNode(ctx, group)
	if err != nil {
		die("clash: %v", err)
	}
	switch format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if e := enc.Encode(res); e != nil {
			die("emit: %v", e)
		}
	default:
		fmt.Println(res.Node)
		// Rule-mode + idle: GLOBAL often resolves to DIRECT, which is not the
		// node the user means. Point them at -clash-group instead of silently
		// returning a misleading value.
		if res.Source == "proxies" && (res.Node == "DIRECT" || res.Node == "REJECT") {
			fmt.Fprintf(os.Stderr,
				"提示: 无活跃代理连接,组 %q 解析为 %s。请用 -clash-group <组名> 指定你的主选择器组。\n",
				group, res.Node)
		}
	}
}

func sourceLabelFor(src config.ResolveResult) string {
	if src.Name != "" {
		return src.Name
	}
	if src.IsFile {
		return "file"
	}
	return "subscription"
}

var apiSrv *http.Server

func emit(format, sourceLabel string, results []latency.RunResult, debugTiming, noColor bool) error {
	switch format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Source  string              `json:"source"`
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
