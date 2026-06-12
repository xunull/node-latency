# node-latency

Minimal Go CLI + HTTP API that measures proxy-node latency from a 机场 subscription URL or a mihomo-style config file. Imports mihomo's protocol code as a library; does **not** start mihomo's tunnel / DNS / TUN.

Module: `github.com/xunull/node-latency` · Go 1.20 · License: GPL-3.0 (inherited from mihomo — the project name intentionally does **not** contain "mihomo" per mihomo's LICENSE clause).

## Build & run

```bash
go build -o node-latency .          # produces a ~40 MB binary
go test ./...                        # fast — tests use a fakeProxy, no real dial
```

- First build is **slow (1–2 min)** — `go.sum` pulls the full mihomo protocol graph (sing-*, quic-go, mieru, wireguard-go, ...). Subsequent builds are fast.
- A pre-built `node-latency` binary is currently sitting untracked in the working tree (~38 MB). It is **not** in `.gitignore` and not part of the v0.1 commit — do not `git add` it. Add `/node-latency` to `.gitignore` if you do another build.
- No `Makefile`, no `Dockerfile`, no linter/formatter config, no CI workflows (`.github/` does not exist), no pre-commit hooks, no `go.work`. The repo is intentionally bare-bones.

## Quick usage

```bash
./node-latency -url https://airport.example.com/sub
./node-latency -file ./proxies.yaml
./node-latency -url ... -filter '香港|HK' -type ss,vmess
./node-latency -url ... -output json
./node-latency -url ... -api :8888    # also start HTTP API (Ctrl-C to stop)
```

Default test URL is `https://www.gstatic.com/generate_204`. Per-proxy timeout 5s, concurrency 50.

## Architecture (one screen)

```
main.go                                 CLI entry, flag.Parse, signal handling, table/JSON emit
internal/source/source.go               HTTP/file loaders, SniffFormat, BuildProxies
internal/convert/{base64,converter,util,v}.go
                                        VENDORED from mihomo common/convert (mihomo/log → stdlib log)
internal/latency/urltest.go             VENDORED mihomo adapter URLTest, stripped of (*Proxy) state
internal/latency/runner.go              errgroup.SetLimit(N) concurrent probe, sorted output
internal/latency/filter.go              name regex + type allowlist (short-name aliases: ss/hy2/wg/...)
internal/api/server.go                  net/http: POST /test, GET /health (no state)
```

`adapter.ParseProxy` and protocol implementations (`adapter/outbound/*`) are pulled in via remote mihomo imports — never fork them locally.

## Two non-obvious product decisions

1. **Default `--unified-delay=true` (2-HEAD warm latency).** This matches what ClashX / Clash Verge / metacubexd display by default. Cold-connection latency is 5–10× higher than what users actually experience when their proxy is already connected. Use `--unified-delay=false` (or `"unifiedDelay": false` in the API) to recover the legacy single-HEAD measurement. The API uses `*bool` for this field so `null` ≠ `false`.
2. **No subsystem init.** The whole point of the project is to skip mihomo's main loop (DNS, TUN, inbound listeners, geodata, rules). Do not add `import` lines that pull in `mihomo/hub`, `mihomo/tunnel`, `mihomo/dns`, or `mihomo/component/geodata` — that defeats the design.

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
- Don't `git add` the `node-latency` binary (38 MB, currently untracked).
- Don't add a linter/formatter/CI without checking with the maintainer — the repo is intentionally minimal.
- Don't add `vendor/` (it is commented out in `.gitignore`); rely on `go.sum` instead.
- Don't refactor `internal/convert/*` casually — it's vendored upstream code.
