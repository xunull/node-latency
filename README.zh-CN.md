# node-latency

[English](README.md) | [简体中文](README.zh-CN.md)

极简的 CLI + HTTP API,用于从 机场 订阅链接或 mihomo 风格的配置文件测量代理节点的延迟。

复用 mihomo 的协议实现和 URLTest 流水线,但 **不启动** mihomo 的 tunnel / inbound / DNS / TUN 子系统 —— 纯一次性延迟探测。

## 功能

1. 从以下来源之一加载代理:
   - HTTP(S) 订阅链接(`-url`,返回 base64 URI 列表或 mihomo 配置)
   - 本地 YAML 文件(`-file`,mihomo `proxies:` 格式)
   - 本地 JSON 文件(`-file`,mihomo JSON 配置)
2. 通过 mihomo 的 `adapter.ParseProxy` 构建代理对象(SS / VMess / VLESS / Trojan / Hysteria / SOCKS5 / HTTP / Snell / WireGuard / TUIC / ...)。
3. 对每个代理,先拨号再向测试 URL(默认 `https://www.gstatic.com/generate_204`)发送 HEAD 请求,测量往返时延。默认并发 50,每代理超时 5s。
4. 输出按延迟升序排列的表格(存活优先,失败排后),或通过 `-output json` 输出 JSON。

默认情况下,node-latency 使用 **两次 HEAD 测量的"热"延迟**(与 ClashX / Clash Verge / metacubexd 默认显示的数值一致)。这反映的是代理已经连上之后的真实体验,而非冷连接下虚高 5-10 倍的数字。如需冷连接测量,加 `--unified-delay=false`,或调用 API 时传 `{"unifiedDelay": false}`。

## 安装 / 编译

```bash
cd node-latency
go build -o node-latency .
```

产物约 40 MB,因为它间接链接了完整的 mihomo 协议实现图(sing-*、quic-go、mieru 等)。首次编译需要 1-2 分钟来下载依赖。

## 用法

```bash
# 测试订阅链接
./node-latency -url https://airport.example.com/sub

# 测试本地 mihomo 配置
./node-latency -file ./proxies.yaml

# 按名称正则过滤
./node-latency -url ... -filter '香港|HK|🇭🇰'

# 按代理类型过滤
./node-latency -url ... -type ss,vmess,trojan

# 输出 JSON
./node-latency -url ... -output json

# 探测非默认 URL
./node-latency -url ... -test-url https://www.cloudflare.com/cdn-cgi/trace

# 调整并发数 / 超时
./node-latency -url ... -concurrency 100 -timeout 3s
```

## Watch 模式

默认情况下 node-latency 跑一次就退出。加 `-watch <duration>` 后它会进入循环,**只打印差异** —— 适合挂在一个 tmux 面板里看「哪些节点变了」,而不是每 N 秒重复刷同一张表。

```bash
# 每 30 秒探测一次,首次打印全表,之后只显示变化
./node-latency -url ... -watch 30s

# 调高延迟漂移灵敏度:延迟变动 > 20% 即报
./node-latency -url ... -watch 1m -watch-degradation-threshold 20

# 每 5 个静默 tick 打一次心跳(0 = 从不打,默认值)
./node-latency -url ... -watch 1m -watch-heartbeat 5
```

稳态输出示例:

```
14:32:01  HK-01  died — dial tcp 1.2.3.4:443: i/o timeout
14:32:31  HK-01  recovered @ 42ms
14:32:31  US-03  degraded 200ms → 280ms (+40%)
14:32:31  — heartbeat: 38 alive / 40 total (ticks since last change: 5) —
```

### Watch 模式限制

- `-watch` 与 `-output json`、`-api`、批量模式(`-subname all` 或逗号分隔)不兼容。若需要持续 JSON 输出,用 shell 循环或 cron 包一次性模式:
  `while true; do ./node-latency -url ... -output json >> log.jsonl; sleep 30; done`。
- 第一个 tick 始终打印全表(给你基线)。之后的 tick 在没有变化时完全静默。
- "变化"的定义:存活 → 死亡,死亡 → 存活,或延迟**上升**超过阈值(默认 30%,可调)。延迟变快是静默的 —— "degraded" 按定义就是变慢;独立的 "improved" 事件可能后续版本提供。
- 干净退出时(Ctrl-C 或 `SIGTERM`)打印一条 `— summary —` 行。Watch 在收到信号后 1 秒内退出。

### 桌面通知

`-desktop-notify` 与 `-watch` 配对使用,在状态变化时触发原生 OS 通知(存活 → 死亡,死亡 → 存活,延迟漂移 > 阈值)。心跳 tick 静默。同一个代理 5 分钟内不重复通知(冷却)。

```bash
./node-latency -subname home -watch 1m -desktop-notify
```

支持平台:
- **macOS** — `osascript` (AppleScript `display notification`)。
- **Linux** — `notify-send` (libnotify)。未安装时回退到 stderr,前缀 `[notify]`。
- **Windows 10+** — `msg.exe`。

通知默认关闭(怕突然弹窗扰人),需显式 `-desktop-notify`。该 flag 在单次探测、批量、API 模式下无效 —— 仅 `-watch` 触发。

## CLI 参数

| 参数 | 默认值 | 说明 |
|------|---------|------|
| `-url` | (空) | 订阅链接 |
| `-file` | (空) | 本地配置文件(YAML/JSON) |
| `-test-url` | `https://www.gstatic.com/generate_204` | 通过每个代理 HEAD 的目标 URL |
| `-concurrency` | 50 | 最大并发探测数 |
| `-timeout` | 5s | 每代理拨号+HEAD 超时 |
| `-filter` | (空) | 名称正则(Go RE2)—— 仅保留匹配项 |
| `-exclude-filter` | (空) | 名称正则 —— 排除匹配项 |
| `-type` | (空) | 逗号分隔的代理类型白名单(如 `ss,vmess,trojan`);支持短名(`ss`、`hy2`、`wg` 等) |
| `-unified-delay` | `true` | 发送两次 HEAD 并报告"热"延迟(与 ClashX/Verge 一致)。传 `--unified-delay=false` 改回冷连接测量 |
| `-debug-timing` | `false` | 在输出中包含拨号 / 第一次 HEAD / 第二次 HEAD 的毫秒数 |
| `-output` | `table` | `table` 或 `json` |
| `-max-wait` | 3m | 整个流程的硬性超时 |
| `-api` | (空) | 若设置,同时在该地址启动 HTTP API(如 `:8888`) |
| `-subname` | (空) | 从 `~/.config/node-latency/config.yaml` 取一个命名订阅(XDG 感知:优先用 `$XDG_CONFIG_HOME`)。若同时设了 `-url`,`-url` 胜并打 warn。`"all"` 或逗号分隔的名字(`a,b,c`)启用 [批量模式](#批量模式)。schema 见 [配置文件](#配置文件) |
| `-batch-concurrency` | `0` | 批量模式下跨所有订阅的总在飞探测上限。`0`(默认)= 用 `-concurrency`。单订阅模式忽略 |
| `-watch` | `0` | 若 > 0,按该间隔重复探测,只打印状态变化。例:`-watch 30s`、`-watch 5m`。与批量模式、`-output json`、`-api` 不兼容 |
| `-watch-heartbeat` | `0` | 若 > 0,每 N 个静默 tick 打一次心跳(存活/总数 + 距上次变化的 tick 数)。`0`(默认)= 从不 |
| `-watch-degradation-threshold` | `30` | 延迟相对上次值上涨超过 N% 时报 "degraded" 事件 |
| `-desktop-notify` | `false` | 开启后,watch 模式在状态变化时触发原生 OS 通知(macOS / Linux / Windows)。每节点 5 分钟冷却。须 `-watch` |

## 配置文件

如果你有 2-3 个订阅轮换着用,把它们存到 `~/.config/node-latency/config.yaml`,用 `-subname <name>` 选一个,不用每次都打 URL。

路径遵循 XDG:`$XDG_CONFIG_HOME/node-latency/config.yaml`(Linux)或 `$HOME/.config/node-latency/config.yaml`(macOS / 未设 XDG)。一个文件,只支持 YAML。

```yaml
subscription:
  - name: home
    url: https://airport-a.example.com/sub
    filter: '香港|HK'          # 可选,语义同 -filter
    excludeFilter: '测试|过期'  # 可选,语义同 -exclude-filter
    type: ss,vmess             # 可选,语义同 -type

  - name: work
    url: https://airport-b.example.com/sub

  - name: backup
    url: https://airport-c.example.com/sub
```

**用法:**

```bash
# 用命名 sub "home"(filter + type 来自 config)
./node-latency -subname home

# CLI filter 覆盖 config 的
./node-latency -subname home -filter '日本|JP'

# -url 仍能直接用(config 被忽略)
./node-latency -url https://...

# -file 也能直接用(config 被忽略)
./node-latency -file ./proxies.yaml
```

**优先级(首个胜出):**

1. `-url`(config 被忽略;若同时给 `-subname` 打 warn)
2. `-subname <name>`(从 config 查)
3. `-file`(config 被忽略)
4. 报错:`must provide -url, -subname, or -file`

**单 sub 内的 filter 解析:**CLI 的 `-filter` / `-exclude-filter` / `-type` 设置了(非空)就胜;否则用 config sub 对应字段。要显式清掉 config 的 filter,改 config 或设成 `.*`(无操作的正则)。

**限制:**API 模式(`-api`)与 config 不交互 —— 请求体仍需显式 `url` 或 `file`。Watch 模式启动时读一次 config;改 config 后重启 binary。

## 批量模式

一次跑多个订阅。`-subname all` 跑 config 里的所有 sub;`-subname home,work,backup` 跑逗号分隔的子集。每个 sub 一段(标题、摘要行、表)。

```bash
# 探测 config 里的全部订阅
./node-latency -subname all

# 探测指定子集
./node-latency -subname home,work

# 给所有 sub 设一个总在飞探测上限(默认 = -concurrency)
./node-latency -subname all -batch-concurrency 100
```

输出示例:

```
━━ home ━━
home: 87 probes, 84 alive, 3 dead
┌─... home 的表 ...─┘

━━ work ━━
work: 23 probes, 18 alive, 5 dead
┌─... work 的表 ...─┘

━━ backup ━━
✗ backup (error: load: Get "https://airport-c.example.com/sub": dial tcp: lookup airport-c.example.com: no such host)
```

拉取 / 解析失败的 sub 打印 `✗ <name> (error: <原因>)` 占位,跳过该 sub,继续后续;binary 退出码 0(这是状态报告,不是 CI gate)。

成功解析但 filter / type 把所有代理都过滤掉的 sub,打印 `<name>: 0 probes (no proxies matched filter/type)` 而非 `0/0/0`,这样能区分"过滤太严"和"源挂了"。

**FIFO 并发:** `-batch-concurrency` 限制跨所有订阅的总在飞探测。3 个 sub + `-concurrency=10` `-batch-concurrency=10` 时,3 个 sub 加起来同时只跑 10 个。信号量是 FIFO —— 代理多的 sub 可能垄断,但 2-3 个 sub 时用户感觉不到。

**限制:**批量模式与 `-watch`、`-api`、`-output json` 在 v1 不兼容。需要每个 sub 的 JSON,分开跑再拼:

```bash
for s in home work backup; do
  ./node-latency -subname $s -output json
done
```

## Clash Verge 当前节点

查询 Clash Verge 此刻正在使用的节点(通过它内嵌的 mihomo API)并打印:

```bash
node-latency -clash-current
# 🇺🇸美国HY2-03|1.0X

node-latency -clash-current -output json
# {"node":"🇺🇸美国HY2-03|1.0X","source":"connections"}
```

「当前节点」怎么判定:

1. **优先看实际流量** —— 读 `/connections`,返回承载最多活跃连接的代理节点(跳过 `DIRECT`/`REJECT`)。
2. **空闲回退** —— 没有活跃代理连接时,把某个选择器组的当前选择递归解析到叶子节点。组默认 `GLOBAL`;规则模式下 `GLOBAL` 通常是 `DIRECT`,所以请传你的主选择器组:

```bash
node-latency -clash-current -clash-group '🚀 节点选择'
```

连接方式:macOS/Linux 优先用 Clash Verge 的 unix socket(`/tmp/verge/verge-mihomo.sock`,无需 secret),失败回退到 TCP external-controller(`http://127.0.0.1:9090`,需在 GUI 开启「External Controller」开关 + secret)。可用环境变量 `CLASH_SOCK` / `CLASH_API` / `CLASH_SECRET` 或 `-clash-secret` 覆盖。

> socket 路径是 Clash Verge 未公开的实现细节,可能随版本变化;TCP 回退才是稳定路径。

也可作为库引用:

```go
import "github.com/xunull/node-latency/clashapi"

c, _ := clashapi.NewClient(clashapi.Options{})
res, err := c.CurrentNode(ctx, "GLOBAL") // res.Node, res.Source
```

## 作为库使用

其他 Go 项目可以直接通过 `nodelatency` 包复用测速链路——给一个订阅链接,拿到延迟结果。
`internal/*` 仍保持私有,这个包是唯一对外公开的面。

```go
import (
	"context"

	"github.com/xunull/node-latency/nodelatency"
)

results, err := nodelatency.Measure(ctx, "https://airport.example.com/sub", nodelatency.Options{
	// 所有字段都可选。零值 = DefaultTestURL、并发 50、
	// 5s 超时、warm unified-delay 延迟。
	Filter: "香港|HK",
	Types:  "ss,vmess",
})
if err != nil {
	// ...
}
for _, r := range results {
	// r.Name、r.Type、r.Delay(ms)、r.Alive、r.Error、r.ErrorCode ...
}
```

- `Measure(ctx, url, opts)` 先 HTTP 拉取订阅,再探测。
- `MeasureBytes(ctx, buf, opts)` 跳过拉取——直接传你已有的订阅/配置字节
  (base64 URI 列表、YAML 或 JSON)。
- `Options.UnifiedDelay` 是 `*bool`:`nil` 保留默认(`true`,warm 延迟);
  传一个值为 `false` 的 `*bool` 则得到冷连接测量。
- 取消和整体超时由你通过 `ctx` 控制。

> **许可证提示:** 引用 `nodelatency` 会传递性地引入 mihomo 的协议代码,因此继承
> **GPL-3.0**。任何引用它的项目都必须兼容 GPL-3.0。

## HTTP API

传入 `-api :PORT` 后,二进制常驻并提供:

```
GET  /health     → {"status":"ok"}
POST /test       → 请求体 + JSON 响应
```

### POST /test 请求

```json
{
  "subscription": "https://...",   // 或
  "file": "./proxies.yaml",
  "testUrl": "https://...",        // 可选,默认 generate_204
  "concurrency": 50,               // 可选
  "timeoutMs": 5000,               // 可选
  "filter": "香港|HK",              // 可选
  "excludeFilter": "test",         // 可选
  "type": "ss,vmess,trojan",       // 可选
  "unifiedDelay": true,            // 可选;省略 = 默认(true),false = 冷延迟
  "debugTiming": false,            // 可选
  "maxWaitSeconds": 180            // 可选,handler 硬性上限
}
```

### POST /test 响应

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

## 架构

```
main.go                         (CLI 入口 + 信号处理;批量/watch/单订阅派发)
internal/
  convert/   (vendored)         复制自 mihomo common/convert/{base64,converter,util,v}.go
                                把 mihomo/log 依赖替换为标准库 log
  source/source.go              HTTP/文件加载,格式自动嗅探,BuildProxies
  config/config.go              XDG 配置文件 + 命名订阅(Path, Load, Find, ResolveSources)
  latency/urltest.go            来自 mihomo adapter/adapter.go 的 URLTest,移除了
                                (*Proxy) 包装状态和 UnifiedDelay 二次 HEAD
  latency/runner.go             errgroup.SetLimit(N) 并发探测(RunOne 公开),RunAll 排序
  latency/batch.go              RunBatch:用 FIFO 全局信号量并行探测 N 个源;per-source
                                错误跳过但不致命
  latency/filter.go             名称正则 + 类型白名单(支持短名别名)
  latency/watch.go              OPT-IN(-watch):ticker 循环、diff 事件、1s 干净退出
  output/table.go               手写渲染器,uniseg 感知的 CJK 列宽
  output/batch.go               RenderBatch:per-sub section 标题 + 摘要 + 表;
                                 失败 sub 占位 + 0 探测特殊处理
  notify/notify.go               OPT-IN(-desktop-notify):跨平台桌面通知,
                                 watch 状态变化时触发(macOS osascript /
                                 Linux notify-send / Windows msg)。 每节点 5 分钟冷却。
  api/server.go                 net/http 服务,/test + /health

mihomo 远程 import:
  github.com/metacubex/mihomo/adapter          (ParseProxy)
  github.com/metacubex/mihomo/adapter/outbound (所有协议实现)
  github.com/metacubex/mihomo/component/ca     (HTTPS 探测的 CA 池)
  github.com/metacubex/mihomo/constant         (ProxyAdapter 接口,DefaultTestURL)
  github.com/metacubex/mihomo/common/utils     (IntRanges 等)
```
