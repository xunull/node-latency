# node-latency

Minimal Go CLI + HTTP API that measures proxy-node latency from a 机场 subscription URL or a mihomo-style config file. Imports mihomo's protocol code as a library; does **not** start mihomo's tunnel / DNS / TUN.

Module: `github.com/xunull/node-latency` · Go 1.20 · License: GPL-3.0 (inherited from mihomo — the project name intentionally does **not** contain "mihomo" per mihomo's LICENSE clause).

## Build & run

```bash
go build -o node-latency .          # produces a ~40 MB binary
go test ./...                        # fast — tests use a fakeProxy, no real dial
```

- First build is **slow (1–2 min)** — `go.sum` pulls the full mihomo protocol graph (sing-*, quic-go, mieru, wireguard-go, ...). Subsequent builds are fast.
- The built `node-latency` binary is gitignored (`e26af18` added it). `git status` does not show it; you can leave it in the working tree between builds.
- No `Dockerfile`, no linter/formatter config, no CI workflows (`.github/` does not exist), no pre-commit hooks, no `go.work`. The repo is intentionally bare-bones. A `Makefile` was added in `761bc0b` with `build`, `test`, `verify`, `run` targets.

## Quick usage

```bash
./node-latency -url https://airport.example.com/sub
./node-latency -file ./proxies.yaml
./node-latency -url ... -filter '香港|HK' -type ss,vmess
./node-latency -url ... -output json
./node-latency -url ... -api :8888    # also start HTTP API (Ctrl-C to stop)
./node-latency -url ... -watch 30s    # long-running monitor, prints only diffs (Ctrl-C to stop)
./node-latency -subname home    # use a named subscription from ~/.config/node-latency/config.yaml
./node-latency -subname all     # batch: every sub in config (one section per sub)
./node-latency -subname home,work,backup  # batch: subset
./node-latency -subname all -batch-concurrency 100  # global cap on in-flight probes
./node-latency -url ... -watch 30s -watch-heartbeat 5    # monitor + 5-tick heartbeat
./node-latency -subname home -watch 1m -desktop-notify  # OS-level alert on state change
```

Default test URL is `https://www.gstatic.com/generate_204`. Per-proxy timeout 5s, concurrency 50.

## Architecture (one screen)

```
main.go                                 CLI entry, flag.Parse, signal handling, batch/watch/single dispatch
internal/source/source.go               HTTP/file loaders, SniffFormat, BuildProxies
internal/convert/{base64,converter,util,v}.go
                                        VENDORED from mihomo common/convert (mihomo/log → stdlib log)
internal/latency/urltest.go             VENDORED mihomo adapter URLTest, stripped of (*Proxy) state
internal/latency/runner.go              RunOne (single-proxy) + RunAll (errgroup.SetLimit(N) wrapper, sorted output)
internal/latency/batch.go               OPT-IN (-subname all or comma-separated): RunBatch with FIFO global semaphore
internal/latency/filter.go              name regex + type allowlist (short-name aliases: ss/hy2/wg/...)
internal/latency/watch.go               OPT-IN (-watch flag): ticker loop, diff events, 1s clean shutdown
internal/config/config.go               OPT-IN (-subname flag): XDG-aware config file load + first-match resolution (-url > -subname > -file); ResolveSources for batch
internal/output/table.go                hand-rolled renderer with uniseg CJK column sizing
internal/output/batch.go                RenderBatch: per-sub section + summary + table; failed-sub placeholder + 0-probes case
internal/notify/notify.go               OPT-IN (-desktop-notify): cross-platform desktop notifications on watch state change (macOS osascript / Linux notify-send / Windows msg). 5-min per-name cooldown.
internal/api/server.go                  net/http: POST /test, GET /health (no state)
```

`adapter.ParseProxy` and protocol implementations (`adapter/outbound/*`) are pulled in via remote mihomo imports — never fork them locally.

## Two non-obvious product decisions

1. **Default `--unified-delay=true` (2-HEAD warm latency).** This matches what ClashX / Clash Verge / metacubexd display by default. Cold-connection latency is 5–10× higher than what users actually experience when their proxy is already connected. Use `--unified-delay=false` (or `"unifiedDelay": false` in the API) to recover the legacy single-HEAD measurement. The API uses `*bool` for this field so `null` ≠ `false`.
2. **No subsystem init.** The whole point of the project is to skip mihomo's main loop (DNS, TUN, inbound listeners, geodata, rules). Do not add `import` lines that pull in `mihomo/hub`, `mihomo/tunnel`, `mihomo/dns`, or `mihomo/component/geodata` — that defeats the design.
3. **Watch mode is CLI-only.** `-watch` is incompatible with `-output json`, `-api`, and batch mode (`-subname all` / comma-separated). If you want JSON continuously, wrap the one-shot mode in cron + `>> log.jsonl`. The watch loop reuses `internal/latency.RunAll`; it does not know about `output.RenderTable` (avoids an import cycle). The first-tick render is delegated to `main.go` via `WatchOptions.OnFirstTick`.
4. **Batch mode concurrency is FIFO.** `-batch-concurrency` is a global cap; the semaphore is FIFO, so a sub with many proxies can monopolize it. With 2-3 subs the user doesn't notice; if a real workload has 10+ subs we'd want per-sub min quotas, but that's a v2. The semaphore is intentionally simple (a buffered channel, not a weighted fair queue) to keep the implementation under 100 LoC.
5. **Desktop notifications are opt-in (default off).** Surprise desktop pings are rude. The flag is meaningless without `-watch`; main.go dies if you set it alone. Cooldown is 5 minutes per proxy name so a flapping node doesn't spam — death and recovery share the slot; degradation events do not cool (they need a different rate-limit strategy, deferred to v2).

## Vendored mihomo files (modify with care)

These files are copied from mihomo with surgical edits; if upstream changes, you'll need to re-sync:

| File | Upstream | Local change |
|------|----------|--------------|
| `internal/convert/*.go` | `metacubex/mihomo/common/convert/*` | `mihomo/log` replaced with stdlib `log`; `mihomo/common/utils` kept as remote import |
| `internal/latency/urltest.go` | `metacubex/mihomo/adapter/adapter.go` (URLTest method) | stripped `(*Proxy)` wrapper state, `UnifiedDelay` made opt-in |

Each file's header comment links the upstream source path. Re-vendoring is a manual diff — no automation in repo.

## HTTP API

When `-api :PORT` is passed, the binary stays alive serving:
- `GET  /health` → `{"status":"ok"}`
- `POST /test`   → body + JSON response (see README for full schema)

Hard cap on a single `/test` call is `DefaultMaxWaitSeconds = 180` (override per-request with `maxWaitSeconds`). The handler is stateless — every request is independent.

## Testing notes

- `internal/latency/urltest_test.go` uses a `fakeProxy` (defined in-file) whose `DialContext` deliberately fails. Tests verify Options/Result plumbing, not real dial behavior. Pattern: pass the fake to `URLTest` and assert which fields are populated.
- `internal/convert/converter_test.go` round-trips ss:// and vmess:// URIs through `ConvertsV2Ray`.
- `internal/latency/watch_diff_test.go`, `watch_state_test.go`, `watch_loop_test.go`, `watch_integration_test.go` test the watch loop with the same `fakeProxy`. **Test timing gotcha**: `fakeProxy.DialContext` does `time.Sleep(10ms)` then returns error. Watch tests use `Interval=20ms` (2× probe latency) for stable headroom — interval=5ms trips fail-fast on scheduler variance.
- `internal/latency/batch_test.go` covers `RunBatch` (9 tests) + the post-extraction `RunOne` (1 test). Uses a `fakeProxyBatch` wrapper that increments a shared atomic counter on Dial so the FIFO-semaphore test can assert peak in-flight ≤ `BatchConcurrency`.
- `internal/latency/watch_notify_test.go` covers `notifyEvents` (6 tests): each event kind dispatches, heartbeats are filtered out, dispatcher errors go to the errWriter. Uses `notify.SetDispatcher(sink)` to inject a recording fake (R6).
- `internal/notify/notify_test.go` covers cooldown behavior (5 tests): 5-min cooldown skips repeat, different names do not cooldown, dispatcher errors return, `ResetState` clears the map.
- `internal/output/batch_test.go` covers `RenderBatch` + `summaryLine` (4 tests). The 0-probes special case (R7) is tested explicitly.
- `main_test.go` smoke-tests the binary for batch flag interactions (help text, -output json / -watch / -api rejection, mixed-form rejection, three-section render, comma-list with unknown). Heavy tests live in `internal/config/config_test.go` against the pure functions.
- No integration tests, no fuzz tests, no benchmarks. The runner and API handler are not unit-tested — they require either real proxies or extensive mocking.
- Subscription fetch uses `source.HTTPClient` (a package-level `*http.Client`); tests can swap it.

## Operational gotchas

- The HTTP server's `ReadHeaderTimeout` is 10s. There's no per-request body-size cap on `/test` (the body is small JSON).
- `MaxBodyBytes` in `internal/source/source.go` caps subscription/file reads at 32 MiB to avoid OOM.
- Subscription fetch sets `User-Agent: clash.meta/node-latency` (mimics clash-meta clients).
- Results are sorted: alive ascending by delay, then dead (delay=0) at the end, ties broken by name.
- `ms()` saturates delay fields at `uint16` max (65535) so very slow probes don't wrap.
- The CLI accepts comma-separated `-test-url` but only uses the first one (multi-URL is a v2; the runner API is single-URL).

## What NOT to do

- Don't rename the project to anything containing "mihomo" — LICENSE violation.
- Don't add a linter/formatter/CI without checking with the maintainer — the repo is intentionally minimal.
- Don't add `vendor/` (it is commented out in `.gitignore`); rely on `go.sum` instead.
- Don't refactor `internal/convert/*` casually — it's vendored upstream code.
