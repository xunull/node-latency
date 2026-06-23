# node-latency

[English](README.md) | [简体中文](README.zh-CN.md)

A minimal CLI + HTTP API to measure latency of proxy nodes from a 机场 (proxy
service provider) subscription URL or a mihomo-style config file.

Reuses mihomo's protocol implementations and URLTest pipeline. Does **not**
start mihomo's tunnel / inbound / DNS / TUN subsystems — pure one-shot
latency probe.

## What it does

1. Loads proxies from one of:
   - HTTP(S) subscription URL (`-url`, returns base64 URI list or mihomo config)
   - Local YAML file (`-file`, mihomo `proxies:` format)
   - Local JSON file (`-file`, mihomo JSON config)
2. Builds proxy objects via mihomo's `adapter.ParseProxy` (SS / VMess / VLESS /
   Trojan / Hysteria / SOCKS5 / HTTP / Snell / WireGuard / TUIC / ...).
3. For each proxy, dials through it to a test URL (default
   `https://www.gstatic.com/generate_204`) and measures the HEAD round-trip
   time. Default concurrency 50, per-proxy timeout 5s.
4. Outputs a table sorted by delay ascending (alive first, dead last), or
   JSON if `-output json`.

By default, node-latency uses **two-HEAD warm latency** (the same number
ClashX / Clash Verge / metacubexd display). This matches what users
actually experience when their proxy is already connected, not the 5-10x
inflated cold-connection number. To get the cold latency instead, pass
`--unified-delay=false` or `{"unifiedDelay": false}` to the API.

## Install / build

```bash
cd node-latency
go build -o node-latency .
```

The binary is ~40 MB because it transitively links the full mihomo
protocol implementation graph (sing-*, quic-go, mieru, ...). Build time
is 1-2 minutes due to dependency downloads.

## Usage

```bash
# Probe a subscription URL
./node-latency -url https://airport.example.com/sub

# Probe a local mihomo config
./node-latency -file ./proxies.yaml

# Filter by name regex
./node-latency -url ... -filter '香港|HK|🇭🇰'

# Filter by proxy type
./node-latency -url ... -type ss,vmess,trojan

# JSON output
./node-latency -url ... -output json

# Probe a non-default URL
./node-latency -url ... -test-url https://www.cloudflare.com/cdn-cgi/trace

# Tune concurrency / timeout
./node-latency -url ... -concurrency 100 -timeout 3s
```

## Watch mode

By default node-latency runs once and exits. With `-watch <duration>` it
loops and prints only the diffs — so you can leave it running in a tmux
pane and see *what changed*, not the same table every N seconds.

```bash
# Probe every 30s, print the full table once, then only state changes
./node-latency -url ... -watch 30s

# Tighter latency drift detection: report if delay moves > 20%
./node-latency -url ... -watch 1m -watch-degradation-threshold 20

# Print a heartbeat every 5 ticks of quiet (0 = never, default)
./node-latency -url ... -watch 1m -watch-heartbeat 5
```

Sample steady-state output:

```
14:32:01  HK-01  died — dial tcp 1.2.3.4:443: i/o timeout
14:32:31  HK-01  recovered @ 42ms
14:32:31  US-03  degraded 200ms → 280ms (+40%)
14:32:31  — heartbeat: 38 alive / 40 total (ticks since last change: 5) —
```

### Watch-mode restrictions

- `-watch` is incompatible with `-output json`, `-api`, and batch mode
  (`-subname all` or comma-separated). If you want JSON continuously,
  wrap the one-shot mode in a shell loop or cron:
  `while true; do ./node-latency -url ... -output json >> log.jsonl; sleep 30; done`.
- The first tick always prints the full table (so you have a baseline).
  Subsequent ticks are silent unless something changes.
- A "change" is: alive → dead, dead → alive, or latency drift **upward**
  past threshold (default 30%, configurable). Latency getting faster
  is silent — "degraded" by definition means slower. A separate
  "improved" event may land in a v2.
- A `— summary —` line is printed on clean shutdown (Ctrl-C or `SIGTERM`).
  Watch exits within 1s of the signal.

### Desktop notifications

Pair `-desktop-notify` with `-watch` to fire a native OS notification
when a state change happens (alive → dead, dead → alive, latency drift
> threshold). Heartbeat ticks are silent. The same proxy won't be
re-notified within 5 minutes (cooldown).

```bash
./node-latency -subname home -watch 1m -desktop-notify
```

Supported platforms:
- **macOS** — `osascript` (AppleScript `display notification`).
- **Linux** — `notify-send` (libnotify). If not installed, the
  notification text falls back to stderr with a `[notify]` prefix.
- **Windows 10+** — `msg.exe`.

Notifications are opt-in (default off) because surprise desktop
pings are rude. The flag has no effect on single-shot, batch, or
API mode — only `-watch` triggers them.

## CLI flags

| Flag | Default | Meaning |
|------|---------|---------|
| `-url` | (empty) | Subscription URL |
| `-file` | (empty) | Local config file (YAML/JSON) |
| `-test-url` | `https://www.gstatic.com/generate_204` | URL to HEAD through each proxy |
| `-concurrency` | 50 | Max parallel probes |
| `-timeout` | 5s | Per-proxy dial+HEAD timeout |
| `-filter` | (empty) | Name regex (Go RE2) — keep only matching |
| `-exclude-filter` | (empty) | Name regex — skip matching |
| `-type` | (empty) | Comma-separated type allowlist (e.g. `ss,vmess,trojan`); short names work (`ss`, `hy2`, `wg`, ...) |
| `-unified-delay` | `true` | Send 2 HEADs and report warm latency (matches ClashX/Verge). Pass `--unified-delay=false` to get the cold-connection measurement. |
| `-debug-timing` | `false` | Include dial / first-HEAD / second-HEAD ms in the output. |
| `-output` | `table` | `table` or `json` |
| `-max-wait` | 3m | Overall wall clock cap |
| `-api` | (empty) | If set, also start HTTP API on this address (e.g. `:8888`) |
| `-subname` | (empty) | Use a named subscription from `~/.config/node-latency/config.yaml` (XDG-aware: `$XDG_CONFIG_HOME` wins). If `-url` is also set, `-url` wins and a warning is printed. `"all"` or comma-separated names (`a,b,c`) enable [batch mode](#batch-mode). See [Configuration file](#configuration-file) below for the schema. |
| `-batch-concurrency` | `0` | Global cap on in-flight probes across all subscriptions in batch mode. `0` (default) = use `-concurrency`. Ignored in single-sub mode. |
| `-watch` | `0` | If > 0, re-run probe every interval and print only state changes. Examples: `-watch 30s`, `-watch 5m`. Incompatible with batch mode and `-output json` / `-api`. |
| `-watch-heartbeat` | `0` | If > 0, print a heartbeat line every N ticks of quiet (alive/total + ticks since last change). `0` (default) = never. |
| `-watch-degradation-threshold` | `30` | Report a "degraded" event when latency drifts up by more than N% of the previous value. |
| `-desktop-notify` | `false` | If set, watch mode fires native OS notifications (macOS / Linux / Windows) on state change. 5-minute per-node cooldown. Requires `-watch`. |

## Configuration file

If you have 2-3 subscriptions you cycle through, save them in `~/.config/node-latency/config.yaml` and pick one with `-subname <name>` instead of typing the URL each time.

Path is XDG-aware: `$XDG_CONFIG_HOME/node-latency/config.yaml` (Linux) or `$HOME/.config/node-latency/config.yaml` (macOS / unset XDG). One file. YAML only.

```yaml
subscription:
  - name: home
    url: https://airport-a.example.com/sub
    filter: '香港|HK'          # optional, same semantics as -filter
    excludeFilter: '测试|过期'  # optional, same as -exclude-filter
    type: ss,vmess             # optional, same as -type

  - name: work
    url: https://airport-b.example.com/sub

  - name: backup
    url: https://airport-c.example.com/sub
```

**Usage:**

```bash
# Use the named "home" sub (filter + type come from the config)
./node-latency -subname home

# CLI filter overrides the sub's filter
./node-latency -subname home -filter '日本|JP'

# -url still works directly (config is ignored)
./node-latency -url https://...

# -file still works directly (config is ignored)
./node-latency -file ./proxies.yaml
```

**Precedence (first match wins):**

1. `-url` (config ignored; if `-subname` also set, a warning is printed)
2. `-subname <name>` (looks up in config)
3. `-file` (config ignored)
4. error: `must provide -url, -subname, or -file`

**Per-sub filter resolution:** within a chosen source, CLI `-filter` / `-exclude-filter` / `-type` win when set (non-empty); otherwise the matching field from the config sub applies. If you want to clear a config filter explicitly, edit the config or set the value to `.*` (no-op regex).

**Limitations:** API mode (`-api`) and config don't interact — the request body still requires explicit `url` or `file`. Watch mode reads the config once at startup; restart the binary if you edit the config.

## Batch mode

Probe multiple subscriptions in one invocation. `-subname all` runs every sub in the config; `-subname home,work,backup` runs a comma-separated subset. Each sub gets its own section (header, summary line, table).

```bash
# Probe every subscription in the config
./node-latency -subname all

# Probe a specific subset
./node-latency -subname home,work

# Cap total in-flight probes across all subs (default = -concurrency)
./node-latency -subname all -batch-concurrency 100
```

Sample output:

```
━━ home ━━
home: 87 probes, 84 alive, 3 dead
┌─... table for home ...─┘

━━ work ━━
work: 23 probes, 18 alive, 5 dead
┌─... table for work ...─┘

━━ backup ━━
✗ backup (error: load: Get "https://airport-c.example.com/sub": dial tcp: lookup airport-c.example.com: no such host)
```

A sub whose fetch / parse fails prints `✗ <name> (error: <reason>)` instead of a table; the rest of the run continues and the binary exits 0 (this is a status report, not a CI gate).

A sub that resolves successfully but whose filter / type strips every proxy prints `<name>: 0 probes (no proxies matched filter/type)` instead of `0/0/0`, so you can tell "filter too strict" apart from "source is dead".

**FIFO concurrency:** `-batch-concurrency` caps total in-flight probes across all subscriptions. With 3 subs and `-concurrency=10` `-batch-concurrency=10`, only 10 probes run at once across all three. The semaphore is FIFO — a sub with many proxies can monopolize the cap, but with 2-3 subs the user won't notice.

**Restrictions:** batch mode is incompatible with `-watch`, `-api`, and `-output json` in v1. If you want JSON for each sub, run them separately and concat:

```bash
for s in home work backup; do
  ./node-latency -subname $s -output json
done
```

## Clash Verge current node

Query the node Clash Verge is currently using (via its embedded mihomo API) and print it:

```bash
node-latency -clash-current
# 🇺🇸美国HY2-03|1.0X

node-latency -clash-current -output json
# {"node":"🇺🇸美国HY2-03|1.0X","source":"connections"}
```

How it resolves the "current" node:

1. **Live traffic first** — reads `/connections` and returns the proxy node carrying the most active connections (skipping `DIRECT`/`REJECT`).
2. **Idle fallback** — with no active proxied connections, resolves a selector group's current pick down to a leaf node. The group defaults to `GLOBAL`; in rule mode `GLOBAL` is usually `DIRECT`, so pass your main selector group:

```bash
node-latency -clash-current -clash-group '🚀 节点选择'
```

Connection: prefers Clash Verge's unix socket on macOS/Linux (`/tmp/verge/verge-mihomo.sock`, no secret needed), falling back to the TCP external-controller (`http://127.0.0.1:9090`, needs the "External Controller" switch enabled + a secret). Override with env `CLASH_SOCK` / `CLASH_API` / `CLASH_SECRET`, or `-clash-secret`.

> The socket path is an undocumented Clash Verge implementation detail and may change across versions; the TCP fallback is the stable path.

Also importable as a library:

```go
import "github.com/xunull/node-latency/clashapi"

c, _ := clashapi.NewClient(clashapi.Options{})
res, err := c.CurrentNode(ctx, "GLOBAL") // res.Node, res.Source
```

## Use as a library

Other Go projects can import the measurement pipeline directly via the
`nodelatency` package — given a subscription URL, get latency results. The
`internal/*` packages stay private; this is the only public surface.

```go
import (
	"context"

	"github.com/xunull/node-latency/nodelatency"
)

results, err := nodelatency.Measure(ctx, "https://airport.example.com/sub", nodelatency.Options{
	// All fields optional. Zero value = DefaultTestURL, concurrency 50,
	// 5s timeout, warm unified-delay latency.
	Filter: "香港|HK",
	Types:  "ss,vmess",
})
if err != nil {
	// ...
}
for _, r := range results {
	// r.Name, r.Type, r.Delay (ms), r.Alive, r.Error, r.ErrorCode ...
}
```

- `Measure(ctx, url, opts)` fetches the subscription over HTTP, then probes.
- `MeasureBytes(ctx, buf, opts)` skips the fetch — pass subscription/config
  bytes (base64 URI list, YAML, or JSON) you already have.
- `Options.UnifiedDelay` is a `*bool`: `nil` keeps the default (`true`, warm
  latency). Pass a `*bool` of `false` to get the cold-connection measurement.
- Cancellation and an overall deadline are yours via `ctx`.

> **License note:** importing `nodelatency` transitively pulls in mihomo's
> protocol code, so it inherits **GPL-3.0**. Any project importing it must be
> GPL-3.0 compatible.

## HTTP API

When `-api :PORT` is passed, the binary stays alive and serves:

```
GET  /health     → {"status":"ok"}
POST /test       → body + JSON response
```

### POST /test request

```json
{
  "subscription": "https://...",   // OR
  "file": "./proxies.yaml",
  "testUrl": "https://...",        // optional, defaults to generate_204
  "concurrency": 50,               // optional
  "timeoutMs": 5000,               // optional
  "filter": "香港|HK",              // optional
  "excludeFilter": "test",          // optional
  "type": "ss,vmess,trojan",        // optional
  "unifiedDelay": true,            // optional; omit = use default (true), false = cold latency
  "debugTiming": false,            // optional
  "maxWaitSeconds": 180            // optional, hard cap on handler
}
```

### POST /test response

```json
{
  "format": "subscription",
  "count": 87,
  "alive": 84,
  "durationMs": 6421,
  "results": [
    { "name": "HK-01", "type": "Vmess",    "delay": 42,  "alive": true,  "testUrl": "...", "durationMs": 65 },
    { "name": "US-02", "type": "Trojan",   "delay": 158, "alive": true,  "testUrl": "...", "durationMs": 201 },
    { "name": "JP-03", "type": "Shadowsocks", "delay": 0, "alive": false, "error": "...", "testUrl": "...", "durationMs": 5001 }
  ]
}
```

## Architecture

```
main.go                         (CLI entry + signal handling; batch / watch / single dispatch)
internal/
  convert/   (vendored)         copies mihomo common/convert/{base64,converter,util,v}.go
                                with mihomo/log dep replaced by stdlib log
  source/source.go              HTTP/file loaders, format auto-detect, BuildProxies
  config/config.go              XDG config file + named subscriptions (Path, Load, Find,
                                ResolveSources)
  latency/urltest.go            mihomo adapter/adapter.go URLTest logic, stripped of
                                (*Proxy) wrapper state and UnifiedDelay second-HEAD
  latency/runner.go             errgroup.SetLimit(N) concurrent probe via RunOne, sorted
                                results in RunAll
  latency/batch.go              RunBatch: probe N sources in parallel with a FIFO global
                                semaphore; per-source errors are skipped, not fatal
  latency/filter.go             name regex + type allowlist (with short-name aliases)
   latency/watch.go              OPT-IN (-watch flag): ticker loop, diff events, 1s clean
                                 shutdown
  output/table.go               hand-rolled renderer with uniseg-aware CJK column sizing
  output/batch.go               RenderBatch: per-sub section header + summary + table;
                                 failed-sub placeholder + 0-probes special case
  notify/notify.go               OPT-IN (-desktop-notify): cross-platform desktop
                                 notifications on watch state change (macOS osascript /
                                 Linux notify-send / Windows msg). 5-min per-name
                                 cooldown.
  api/server.go                 net/http server, /test + /health

mihomo remote import:
  github.com/metacubex/mihomo/adapter          (ParseProxy)
  github.com/metacubex/mihomo/adapter/outbound (all protocol implementations)
  github.com/metacubex/mihomo/component/ca     (CA pool for HTTPS probes)
  github.com/metacubex/mihomo/constant         (ProxyAdapter interface, DefaultTestURL)
  github.com/metacubex/mihomo/common/utils     (IntRanges, etc.)
```
