# 手机端控制 egent：调研与方案取舍

调研时间：2026-12-10。目的：判断「做一个手机 APP 控制电脑上的 egent」的可行路径，
并核实 DSH（DeepSeek Harness）社区是否已有同类方案、主流 Agent 的手机端到底怎么实现。

证据分级：**【已确认】**= 一手来源原文/源码明写；**【推断】**= 由一手事实推出；
**【未确认】**= 没找到一手来源。star 数与最后提交时间均为调研当日 GitHub API 快照。

> **历史分析**：本文写于内核收敛之前，保留当时的判断与取舍依据。文中 `ui/headless/`、
> `runtime/lease.go`、`agent/middleware.go` 等路径已在收敛后变化：会话租约已随
> [ADR 0006](adr/0006-single-kernel-instance.md) 删除，改为单实例锁加协议层客户端持有权；
> 文末“内核与 TUI 分离”三步建议（`Client` 搬到中立包、类型边界化、重定持有权）已落地。
> 当前结构以[整体设计](architecture.md)为准。

---

## 0 结论

1. **DSH 社区不但有同类插件，而且这是一个已经卷掉的品类。** `topic:dsh-plugin` 下
   38,184 个仓库，`dsh-plugin mobile` 命中 349 个；头部方案 3k~4.4k star、有 npm 包、
   APK、iOS TestFlight、CI。四种架构已经跑通：整站镜像 + 隧道、自研 P2P + 端到端加密、
   私有移动协议 + 原生 App、手机当 IM 客户端。**不需要从零设计，需要选型。**
2. **DSH 官方刻意不做这件事**：`dsh web` 只绑 loopback，源码层面**拒绝 `--host 0.0.0.0`**，
   理由写在错误信息里——绑定所有网卡等于把远程代码执行暴露到网络。官方只给反代契约
   （`--public-url` / `--trusted-host` / `--tls-cert`）+ token/cookie，跨网可达性归插件。
3. **主流产品的手机端 100% 是遥控器，没有一个把模型 + 工具循环跑在手机本地**：
   执行体要么在厂商云 VM（Cursor / Codex Cloud / Jules / Copilot / Devin），要么在用户
   自己的电脑上（Claude Code Remote Control / Codex connected computer / Devin Local Hands）。
   真正的分界不是「手机 vs 电脑」，而是**执行体归谁 + 网络谁中转 + 审批粒度**。
4. **手机上直接跑依赖 bash 的 Agent：iOS 是规则性不可行，Android 技术可行但工程昂贵。**
   iOS 卡在 App Store 审核指南 2.5.2（禁止下载/安装/执行代码）加内核 XN/W^X；上架能做到
   的天花板是 iSH（模拟 x86）/ a-Shell（WebAssembly）/ Pythonista（整包解释器），三者都
   拿不到「下载一个 arm64 二进制直接跑」。Android 靠 Termux 真能跑 bash/Go/Node，但被
   target API 门槛逼出 `/system/bin/linker` + `termux-exec` 兼容层，Android 12+ 还会杀
   高 CPU / 多进程的后台任务。
5. **对 egent 的判断**：egent 现在**没有任何网络控制面**（只有 TUI 和 `-p` 单轮），
   也**没有任何审批机制**（工具自主执行，`bash` 全权）。所以这件事的难点不在「开个
   HTTP 端口」，而在两个真实缺口：**执行进程与界面进程没有分离**、**没有工具级审批挂点
   的产品化用法**。`agent.Middleware.WrapTool` 和 `runtime.Manager` 已经把地基留好了。

---

## 1 egent 现状：能被远程驱动的东西有哪些（自审，可核对代码）

| 能力 | 位置 | 对手机方案的意义 |
| --- | --- | --- |
| TUI 交互 | `ui/tui/` | 手机装 SSH 客户端 + tmux 就能用，但小屏体验差、易误触 |
| 单轮无头入口 `-p` | `ui/headless/`、`cli/cli.go` | 只能「发一个任务、等一个结果」，没有中途插话与状态流 |
| 轮次生命周期 | `runtime.Manager.StartTurn` / `CancelTurn` | 手机需要的「派活 / 取消」已具备 |
| 中途插话 | `runtime.Manager.Interject` | 手机「补一句」已有语义，不用新造 |
| 会话事件流 | `runtime.Manager.SubscribeSession` + `domain/turn_event.go` 14 种事件 | 手机 UI 要的流式正文、工具开始/结束、重试、压缩都有；**订阅不回放历史** |
| 会话列表 / 历史 | `runtime.Manager.ListSessionEntries`、`sessionRepo`（SQLite 追加日志） | 手机首帧靠仓储补齐，断线重连也能补 |
| 跨进程占用 | `runtime/lease.go`（已删除；当时为进程级持有、5s 心跳、20s 失效、`SessionOccupancy`） | 已经回答了「两个客户端抢同一会话」——**后到者被拒，不排队** |
| 工具中间件 | `agent/middleware.go` 的 `WrapTool` / `WrapStep` | **逐工具审批的天然挂点**（暂停等手机点允许/拒绝），现在没有产品在用 |
| HTTP / WS 服务 | 无（`net/http` 只作为客户端出现在 `llm/`、`mcp/`、`tools/read.go`、`ui/tui`） | 需要新增服务端一层；无鉴权设施 |
| 审批 / 权限 | 无（`grep approval\|permission` 在 `agent`/`tools`/`runtime`/`domain` 零命中） | 手机远程 = 把无约束的 shell 暴露出去，这是必须先解决的安全问题 |
| 子 Agent | `runtime/subagent.go`（`StartSubagent` / `WaitChildren` / `send_message`） | 手机侧要能看到子轮次进度，否则长任务看起来像卡住 |

**核心架构事实**：egent 是「TUI 进程自己就是执行进程、并且进程级持有会话租约」。
**这条已失效**：[ADR 0006](adr/0006-single-kernel-instance.md) 之后是一个数据目录一个内核进程、
没有会话租约，客户端通过 Connect 接入并持有会话写入权。下面是当时的推理。
所以手机要连的那个进程，只有两种可能——**连着桌面那个 TUI 进程**（人得开机、不能锁屏
休眠），或者**另起一个常驻进程**（这时它和桌面 TUI 会互相抢租约）。这不是 bug，
是设计选择；但**任何手机方案都必须先回答这个问题**。

---

## 2 DSH 生态：手机控制已经是插件里的一大类

### 2.1 官方立场（已确认）

- `dsh web` 默认 `127.0.0.1:3080`；源码在配置加载时直接拒绝通配地址：
  "binding every interface would expose remote code execution to the network; bind one
  concrete IPv4 or IPv6 address of a local interface instead"
  —— `packages/host/webserver/src/index.ts:438`（clone HEAD `da0d984`）。
- 官方对外手段是「前面放反向代理」：`--public-url` / `--trusted-host` / `--tls-cert`，
  启动 URL 带一次性 launch token 换绑定 authority 的签名 Cookie
  —— `docs/user/guide/public-deployments.md`。
- **没有官方插件市场**："DSH ships no index source."（`docs/user/guide/plugin-market.md:23`）；
  分发靠 `dsh plugin add <npm|git|file>` + GitHub topic `dsh-plugin` + 社区自建索引站。

### 2.2 四种已跑通的架构（star 数为 2026-12-10 快照）

| 架构 | 代表项目 | 路径 | 关键取舍 |
| --- | --- | --- | --- |
| **整站镜像 + 隧道** | `shaobeichen/dsh-pocket`（约 3.3k⭐，npm `dsh-pocket`）、`wenbin-wb/dsh-bridge`、`summer1238/dsh-remote-web-gateway` | 宿主再起一个监听端口，前面套 cloudflared / frp / Caddy，手机浏览器看到的就是电脑上那个界面 | 上手最快；代价是把 RCE 面暴露到公网，各项目都在自己造「二维码 + 8 位密码 + 设备撤销」，且反代普遍要**主动注入合法的 loopback cookie** 才不被 403 |
| **自研 P2P + 端到端加密** | `liguobao/ds-harness-remote`（约 4.4k⭐）、`zexadev/dsh-tether` | 宿主**只出站**连中继，客户端按 LAN → P2P → TURN → Relay 回落；Noise_IK / iroh 打洞 | 内容对中继不可见，不开放入站端口；代价是依赖（多数是托管的）中继服务，且 tether 自己承认「本机任意进程可伪造回环 Host 自配对」 |
| **私有移动协议 + 原生 App** | `Clarklevis1995/dsh-mobile` 系列、`WNLUO/dsh-mobile-plugin`、`saya-ch/dsh-mobile` | 插件暴露自己的 `ws` 协议给自研 App | 手机体验最好、能力可裁剪（WNLUO 明确「不把 shell 和任意文件写入递到手机上」）；代价是强绑 DSH 版本，升级即碎 |
| **手机 = IM 客户端** | `xmanrui/dsh-im`（约 4k⭐，九渠道）、官方实验性 `@deepseek-ai/dsh-im-bundle`（飞书/Lark、QQ）、`tencent-connect/dsh-qqbot` | 不碰 Web UI，agent 输出推到微信/飞书/Telegram，回消息即 prompt，审批用卡片 | 零客户端开发、天然有推送；代价是能力被聊天交互模型限制，且消息明文过 IM 服务器（Telegram bot 方案典型） |

另有两类弱形态值得知道：**只做通知/审批推送**（`dsh-notifier` 一类，28 个出站渠道 +
6 个入站控制通道）与**纯 UI 窄屏适配**（只改前端布局，不含远程能力）。
还有方向相反的一类：把 DSH 打包进手机本地跑（Android APK + 内嵌 Termux 运行时），
以及 SSH 远程工作区（agent 去操作别的机器）——**搜「mobile」时极易混进来，别误读**。

### 2.3 最值得抄的现成安全模型：官方 LiveShare（实验性）

`packages/experimental/liveshare` + `docs/subsystems/liveshare.md`：把 Session 分享给
**外部 viewer**，viewer 拿不到 owner 的工具，Host 逐条读 viewer 请求并以 `share-viewer`
主体经 `ctx.remoteAccess` 做**方法级**授权；`view` tier 只放只读工具，`write` tier 才加
`edit/write`，且 `bash`/`pwsh`/`plugin_manager` 一律拒绝；fork 有独立开关与天花板；
Relay 可撤销。

这正是「手机控制电脑上的 Agent」最该照抄的形状：**能力降级 + 按分享生命周期 + 可撤销**，
而不是「把整个 Web UI 原样镜像过去，等于把 root shell 递到手机上」。

一个必须照抄时注意的坑：LiveShare 的 `view` tier 里仍然放行了 PTC 传输 `run_code`，
而它的嵌套工具调用走的是 owner 的常规文件策略、不跟 share tier 走（`docs/subsystems/liveshare.md`
原文："the program runs under the owner's standing file policy rather than the share tier, so it
can read and write outside the grant"）。**降级清单不能只按工具名枚举，得按「能不能间接执行」
封。**

---

## 3 主流产品：手机端全是遥控器（已确认，官方文档原文）

| 产品 | Agent 实际执行位置 | 手机端形态 | 审批模型 |
| --- | --- | --- | --- |
| **Claude Code — Cloud** | Anthropic 云 / 企业 self-hosted env | Claude app 的 Code tab（原生） | 提问与权限提示转发到手机，挂着等你答；有 APNs 推送、Trusted Devices |
| **Claude Code — Remote Control** | **你自己电脑**（文件系统、MCP 全在本地） | 同上 | 同上 |
| **Codex — Cloud** | OpenAI 云 workspace | ChatGPT app 的 Codex 页（原生） | 沙箱 + 手机逐条审批 |
| **Codex — Connected computer** | **你自己电脑，仅 macOS/Windows**（Linux 不行） | 同上 | 逐条命令审批；手机经「secure relay layer」中转，宿主只出站 |
| **Cursor（现 Grok Build）** | **厂商云 VM**；self-hosted 也只下沉 tool call，「agent loop still runs in cloud」 | iOS 原生 + Android PWA | **无逐命令审批**，靠 egress allowlist + PR；有推送 + Live Activities |
| **Copilot coding agent** | cloud sandbox / Actions runner / remote custom env | GitHub Mobile（原生） | 写权限 + PR review + firewall allowlist |
| **Jules** | Google 云 VM | 移动浏览器（无官方 app） | **plan 审批**单一闸门；只有浏览器通知 |
| **Devin** | Cognition 云 VM（可 macOS VM / Outposts）+ 可选 Local Hands 反向操作你电脑 | 移动浏览器 + iMessage Bot + Slack | Local Hands 逐动作审批；云端自主 |

**读法**：手机端一律「thin client + 执行体」。官方原话最直白的是 Claude Code 的
"The Claude app … is **a client for Claude Code sessions rather than a place where code runs**."
Cursor 的 self-hosted 则给出反直觉细节：**即使工具在你机器上跑，循环仍在云**。
网络模型上，Claude Code 与 Codex 都选择「**本机只出站、不开放入站端口、经厂商中转**」，
这是 egent 该抄的形态（与 §2.2 的 P2P 架构同源，区别只在中继归谁）。

---

## 4 手机上直接跑 Agent：可行吗（一手依据）

**iOS：规则性不可行。**

- App Store Review Guidelines **2.5.2**：Apps should be self-contained in their bundles …
  **nor may they download, install, or execute code** which introduces or changes features
  or functionality of the app；配 2.5.3（传播代码直接拒审）。【已确认】
- 内核侧：Apple Platform Security 写死 XN/W^X —— 可写可执行页需要 Apple 专属的
  dynamic code-signing entitlement，Safari 专用；文档化的 JIT entitlement 只有 macOS
  （`com.apple.security.cs.allow-jit`，platforms 仅 macOS）。【已确认】
- 后台：app 进入后台后只有约 **5 秒**，随后被 suspend。【已确认】
- 上架能做到的天花板：iSH（usermode x86 模拟，作者自称「不是 JIT」）、a-Shell（C/C++
  编到 WebAssembly，作者原话 limitations "no sockets, no forks"）、Pythonista（无
  `subprocess`）。**三者都拿不到「下载 arm64 二进制直接跑」**。【已确认】

**Android：技术可行，工程昂贵。**

- Termux 官网明示可编 Go/Rust/C、有 bash/zsh、有 Python/Node。【已确认】
- 但 Android 10 起 "Untrusted apps that target Android 10 cannot invoke `execve()`
  directly on files within the app's home directory"（W^X），加上 Play 要求 target API
  只升不降，于是 Termux 必须走 `/system/bin/linker` + `termux-exec` 兼容层，整套包生态
  跟着改；Play 版与 F-Droid 版已经是两套代码库。【已确认】
- Android 12+ 会杀进程数 >32 或高 CPU 的任务（Termux README 顶部 NOTICE）。【已确认】
  → 长跑 Agent + 语言服务器 + 测试，正好撞在这条上。

**结论**：瓶颈是平台规则，其次硬件，技术最次。iOS 只能当遥控器；Android 能跑但属于
发烧友/自担风险路径（DSH 生态里 `dsh-mobile-apk`、`deepseek-harness-android` 那类
「手机本地跑」正是钻这个空子）。**iOS 的「遥控器」不是产品偏好，是唯一的合规姿势。**

---

## 5 对 egent 的三档落法

### 档 1：零代码验证（先做这个）

桌面机 `tmux` 里跑 egent，手机经 **Tailscale SSH / mosh** 进去 `tmux attach`，
或先用 `-p` 配一条 SSH 命令。同一块屏幕、同一进程，不存在「两个客户端各写一份状态」的
问题；Tailscale 是 WireGuard 端到端加密，比任何自建 relay 的信任边界都小。

- 成本：0 行代码。能回答「我到底会用手机做什么」——看进度、补一句话、按个确认。
- 会卡住的地方：TUI 小屏不可行、误触 Enter 有风险、锁屏/断网后没有推送告诉你跑完了。

### 档 2：进程内薄桥（建议的目标形态）

不新造执行体，在 egent 里加一个可选的网络控制面，把已经存在的 `runtime.Manager`
能力暴露出去：

- 协议面：只暴露 `ListSessionEntries` / 历史读取 / `StartTurn` / `Interject` /
  `CancelTurn` / 事件流（SSE 或 WS），**不暴露任意文件读写**；首帧用仓储补历史，
  `SubscribeSession` 只负责增量（它不回放）。
- 审批面：用 `agent.Middleware.WrapTool` 做逐工具审批中间件——命中名单的工具调用
  **暂停**，等手机 Allow/Deny，超时按拒绝处理。这是 Happy 的成功要素，egent 现在
  一层都没有，必须先有它再谈远程。
- 网络面：**本机只出站**，不开入站端口；可达性交给 Tailscale/隧道，或自建 relay。
- 鉴权面：二维码/一次性配对 + 设备列表 + 单设备撤销，别做「8 位密码守 RCE」。
- 会话面：明确「手机连的是当前这个进程」，因此不需要新协议解决租约冲突；
  若要做常驻 daemon，就得先回答「桌面 TUI 与 daemon 谁持有会话」，那是档 3 的问题。

### 档 3：执行体与界面分离（真做产品才需要）

常驻 daemon（`egent serve` 无 TUI 运行）+ 手机原生 app + APNs 推送 + 完整审批。
这时 egent 的进程级租约模型要从「界面进程持有会话」改成「daemon 持有、界面作为客户端」，
工作量远大于档 2，且会牵动会话持有权与 `ui/tui` 的会话切换语义。

**建议顺序**：档 1 验证需求 → 档 2 做「只读 + 审批 + 插话」的窄版本（明确不把 shell
和任意文件写入递到手机上，抄 LiveShare 的能力降级思路）→ 用户真的要求原生体验时再进档 3。

### 明确不该做的

- **不要**为了手机就把监听地址改成 `0.0.0.0` 加一句「仅局域网」——`claude-code-webui`
  README 自己写着「无鉴权、永不暴露公网」，DSH 上游直接把这种配置写成了启动错误。
- **不要**把「整站镜像」当第一版：它等于把无审批的 `bash` 通过隧道递给互联网。
- **不要**只做 IM bot 就宣称完成——IM 方案的能力受聊天交互模型限制，长任务进度与
  工具明细表达不出来，且消息明文过 IM 服务器。
- **不要**在 iOS 上尝试「让 egent 跑在手机上」，规则层面不通；Android 侧最多是自担风险
  的附加项，不是产品路径。

---

## 6 未确认 / 未验证

1. **未运行任何 DSH 第三方插件**：所有架构结论来自 README、源码片段与文档，兼容性与
   安全性未实测；star 数、最后提交时间均为 2026-12-10 快照，会变。
2. DSH GitHub Discussions 需 GraphQL 检索，本次只查了 issue 标题，`mobile` 命中 0 条，
   不能据此断言「官方没人提过」。
3. iOS 内存 jetsam 上限、`fork()` 在 iOS 上的精确行为，Apple 均无公开文档 → 本文未给数字。
4. Codex / Copilot / Devin 的推送是否走系统 APNs，官方文档未明确。
5. Jules / Devin / Omnara 是否仍有官方原生手机 app：官方文档未提供，标为未查询。
6. Cursor self-hosted 本地 worker 与云端的传输加密细节、Omnara 控制面是否 E2EE：未确认。

## 7 主要一手来源

- DSH：<https://github.com/deepseek-ai/deepseek-harness>（含 `docs/api-gateway.md`、
  `docs/subsystems/liveshare.md`、`docs/user/guide/public-deployments.md`、
  `packages/host/webserver/src/index.ts`）
- DSH 生态目录（第三方）：<https://github.com/bruc3van/awesome-dsh-plugin-pro>、
  <https://awesome-dsh-plugin.com/>
- Claude Code 手机与远程控制：<https://code.claude.com/docs/en/mobile>、
  <https://code.claude.com/docs/en/remote-control>
- Codex：<https://learn.chatgpt.com/docs/mobile>、<https://learn.chatgpt.com/docs/remote-connections>
- Cursor / Grok Build 云 Agent：<https://docs.grok.com/build/agents-window/cloud-agent>、
  .../cloud-agent/self-hosted/choose-runtime、.../cloud-agent/security-network
- Copilot coding agent：<https://docs.github.com/en/copilot/concepts/agents/coding-agent/about-coding-agent>
- Jules：<https://jules.google/docs/>；Devin Local Hands：<https://docs.devin.ai/work-with-devin/local-hands>
- Happy（relay + E2EE 参考实现）：<https://github.com/slopus/happy>、
  <https://happy.engineering/docs/how-it-works/>
- 反例 claude-code-webui：<https://github.com/sugyan/claude-code-webui>
- Apple：审核指南 <https://developer.apple.com/app-store/review/guidelines/>、
  Platform Security runtime 章节、`com.apple.security.cs.allow-jit`、iOS 后台执行时限文档
- iSH <https://github.com/ish-app/ish>、a-Shell <https://github.com/holzschu/a-shell>、
  Pythonista <https://omz-software.com/pythonista/docs/ios/>
- Termux：<https://termux.dev/en/>、<https://github.com/termux/termux-app>、
  <https://github.com/termux-play-store>；Android 10 行为变更
  <https://developer.android.com/about/versions/10/behavior-changes-10>；
  Play target API 要求 <https://developer.android.com/google/play/requirements/target-sdk>

---

## 8 网络可达性：内核不该自己解决这件事

原则：**内核只绑 loopback（或 Unix socket），跨网可达性是部署问题**。这样同一份内核在
三种部署下都不用改代码——本机 TUI 走 Unix socket，家里手机走 tailnet，外面走隧道。
把「怎么被连上」写进内核，等于每次选型都要动内核。

| 方案 | 需公网 IP | 需自有域名 | 免费额度 | 手机端 | 第三方可见明文 | WebSocket | gRPC | 主要限制 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **Tailscale serve** | 否 | 否 | 6 用户 / 设备不限【已确认】 | 装官方 App | 否（WireGuard 端到端；DERP 只转密文） | ✅ | ✅（TCP 透传） | 只在 tailnet 内可见，不是公网；需先启用 HTTPS 证书 |
| **Tailscale funnel** | 否 | 否（用 `*.ts.net`） | Personal 计划内含【已确认】 | 装官方 App | 否 | ✅ | ✅ | 只能 `*.ts.net`，只能 443/8443/10000，只能 TLS，**带宽上限官方说「不可配置」但从不公布数值**【未确认】 |
| **Cloudflare Named Tunnel** | 否 | **必须**（NS 托管在 CF） | 全计划免费【已确认】 | 浏览器即可 | Cloudflare 可解密（终端 TLS 在边缘） | ✅ 全计划 | ⚠️ **官方文档冲突** | 125s 读超时→524（仅 Enterprise 可调）、写 30s、idle 900s→520；条款 2.2.1(j) 禁止「用服务提供 VPN 或其他类似代理服务」 |
| **Cloudflare Quick Tunnel** | 否 | 否 | 免费、无需账号 | 浏览器即可 | 同上 | 【未确认】 | 【未确认】 | 域名每次随机、**200 在途请求**后 429、**官方明文不支持 SSE**、官方明说「仅测试与开发」 |
| **ngrok Free** | 否 | 不能绑自有域名 | 3 endpoint / 1GB 月 / 20k 请求月 | 浏览器即可 | ngrok 可解密 | ✅ | ✅（HTTPS + `protocol: http2`，或 TCP 需绑卡） | 浏览器插页；`$5` 是「一次性」还是「每月重置」**官方两页自相矛盾**【未确认】 |
| **frp 自建** | **是**（VPS） | 建议有 | VPS €5.49/月或 $2.19/30 天 | 浏览器即可 | 只过自己的 frps | ✅ | `type=tcp` 透传可跑【未确认，官方未提 gRPC】 | 全自己运维；frps 暴露公网要自己防滥用 |
| **NetBird / ZeroTier** | 否 | 否 | 5 用户/100 machines；10 设备/1 网络（仅个人非商业） | 装客户端 | 否 | ✅ | ✅ | 额度更紧；公网访问要另配 |
| **iroh / WebRTC P2P** | 否 | 否 | 公共 relay 免费 | 需集成 SDK | 否 | 应用层自建 | 不适用 | 公共 relay 限速无 SLA；iroh 官方称约 9/10 网络条件可直连，剩下要靠自建 TURN |
| **CF Workers + Durable Objects** | 否 | 否 | 10 万请求/天 + 13000 GB-s/天 | 浏览器即可 | Cloudflare 可解密 | ✅（**必须用 Hibernation API**） | 需自己在 Worker 实现 | 长连接不用 hibernation 会全程烧 duration |

三条结论（针对本项目）：

1. **个人自用首选 Tailscale**：6 用户、设备数不限、`*.ts.net` 由 Let's Encrypt 自动签发
   （DNS-01，Tailscale 自动建 TXT 记录）、WireGuard 端到端、手机有官方 App。代价是使用者
   必须装一个客户端，且 `serve` 只在 tailnet 内可见（要公网才用 `funnel`，带宽上限不明）。
2. **要「手机浏览器打开就是产品」再上 Cloudflare Named Tunnel**：全计划免费、WebSocket
   全支持、证书自动，但必须把域名 NS 交给 Cloudflare，而且**长连接要卡 125 秒**——这对
   「一轮跑 20 分钟、中途要看实时输出」的形态是硬伤，得靠 WebSocket 心跳或短轮询绕开。
3. **想完全自主就 frp + 一台小 VPS**：`type=tcp` 对协议零假设，gRPC 也能跑；代价是运维
   和 frps 的防滥用（谁扫到你的端口，谁就能试着连内核）。

gRPC 这一格的坑值得单说：Cloudflare 边缘的 gRPC 支持页写 Free 计划可用（要求 443 + TLS +
HTTP/2 + ALPN + Full SSL + 打开 gRPC 开关），但 Tunnel 的文档页又写 "Public hostname
deployments are not currently supported"，唯一承诺路径是「私有子网路由 + 装 Cloudflare
One Client」。**官方两页互相矛盾，别按文档下注，要自己实测。** 另外 Quick Tunnel 官方
明文不支持 SSE——如果事件流用 SSE，Quick Tunnel 直接出局。

## 9 推送：零成本路径存在，但只能当「事件信号」

| 通道 | 成本 | 要开发者账号 | 能否双向 | 审批按钮 | 第三方可见内容 |
| --- | --- | --- | --- | --- | --- |
| 自研 iOS app + APNs | **$99/年** | 要 | 要自己做 | 要自己做 | 只你自己 |
| **PWA + Web Push**（iOS 16.4+） | 0 | **不需要**（WebKit 原文：不用加入 Apple Developer Program） | 要自己做（按钮可 POST 回自己的 `/approve`） | 可以（action 按钮） | payload 端到端加密，Apple 只见密文 |
| ntfy（公共 ntfy.sh） | 0（Pro $5–20/月） | 不需要 | 可（publish/subscribe 同一接口） | 官方文档标 iOS 支持【未确认，未真机验证】 | 明文经 ntfy.sh |
| ntfy（自建） | 服务器成本 | 不需要 | 可 | 同上 | **正文只在自己服务器**，上游只收到 message id 与 topic 哈希；但**仍必须借 ntfy.sh 的 APNs 通道**，除非自己出 $99 编 app |
| Bark | 0，可自建 | 不需要 | 半（回执靠点通知跳 URL） | **不支持多按钮** | 可开密文 |
| Pushover | $4.99 一次性/平台 | 不需要 | 半 | 有限 | 是 |
| Telegram Bot | 0（官方原文 free for both users and developers） | 不需要 | **真双向**（`callback_query` + inline keyboard） | 真按钮 | 明文经 Telegram（国内可达性未确认） |
| 企业微信群机器人 | 0 | 不需要 | 半 | 卡片 | 明文经企业微信（官方限 20 条/分钟） |

两条平台现实必须记住：

- **iOS 后台撑不住长连接**：进后台约 5 秒后 suspend；合法长期后台只有业务白名单
  （audio/location/voip 等），滥用撞审核指南 2.5.4；background `URLSession` 是「系统在
  另一个进程里替你下载」，不是 socket。→ **只能「前台保持连接 + 推送唤醒」**。
- **推送只能当信号**：iOS background push 官方不保证送达、会被 throttle、每小时最好不超过
  2–3 条、app 拿到后只有 30 秒。真实状态必须靠前台重连后从会话仓储补齐。
- Android 有合法例外：前台服务 + 常驻通知可以真持连接（代价是常驻通知、耗电、用户可杀）；
  Doze 明确会「Suspends network access / Ignores wake locks」。FCM 免费。

## 10 内核 / TUI 分离：缝已经在了，跨网络还差三步

先纠正一个预期：**egent 现在的 TUI 已经不直接依赖 `runtime.Manager`**，
`ui/tui/client.go` 里有一个 19 方法的 `Client` 接口，`runtime.Manager` 恰好满足它，
`tui.Run(ctx, client, options)` 只认这个接口。所以「内核与 TUI 分离」不是重写，是三步：

1. **把 `Client` 从 `ui/tui` 搬到中立包**（例如 `client/`），让手机端和 TUI 共用同一份
   契约；否则手机端要 `import ui/tui`，依赖方向立刻变差（`guardrail/layering_test.go` 已经
   把 `ui/tui` 列进禁止依赖清单，新增实现包时要同步登记它自己的禁区）。
2. **把三个 in-process 类型边界化**：`runtime.SessionSubscription`、`runtime.TurnHandle`、
   `runtime.SessionSnapshot` 的字段全是包私有的，且**没有导出的构造函数**——网络客户端
   在 `runtime` 包外根本造不出返回值，实现不了 `Client`。可选做法：加导出构造器，或把
   接口改成传输中立的形状（例如 `Events() <-chan SessionEvent` + `WaitResult(ctx)`）。
   这是分离真正的工作量所在，跟传输层选 gRPC 还是 WebSocket 无关。
3. **重新定义租约语义**：当时 `runtime/lease.go` 是「界面进程持有会话」的进程级租约，
   因为 TUI 自己就是执行进程。分离后内核成了唯一执行进程，跨进程租约基本失去意义
   （只剩「同时跑两个内核实例」这一种情况要防）——这条结论已落地：租约随
   [ADR 0006](adr/0006-single-kernel-instance.md) 删除，改由数据目录锁保证单实例。
   **这是一次简化，不是负担**，但要和
   「桌面 TUI 接入 daemon」一起改，不能只改一半。

协议面的建议：**先别上纯 gRPC**。理由是上面那三条网络事实——Cloudflare 公网 hostname
的 gRPC 官方声明不支持、Quick Tunnel 不支持 SSE、隧道 125 秒读超时对长流不友好；iOS 端
还要额外背 grpc-swift。更省事的形状是：protobuf 定义 service，传输用 **ConnectRPC**
（同一份 IDL，HTTP/1.1 和 h2 都能跑，unary 与 server-streaming 都支持，浏览器与移动端
都有官方客户端），或者更直接：**HTTP/JSON + WebSocket 事件流**。事件流要处理「慢客户端」，
这一点内核已经有了现成语义可直接映射：订阅者积压超限时关闭订阅
（`ErrRuntimeSubscriberLagged`）→ 网络侧对应「客户端落后，断线重连并补历史」。

### 8.1 Named Tunnel / Quick Tunnel / Tailscale 到底差在哪

先把两个 Cloudflare 模式分开看——它们不是「同一个东西的免费版和付费版」，是两种不同产品：

| | Quick Tunnel | Named Tunnel |
| --- | --- | --- |
| 地址 | 每次随机 `*.trycloudflare.com`，**重启就换**【已确认】 | 你自己域名下的固定 hostname（DNS 记录 CNAME 到 `<UUID>.cfargotunnel.com`） |
| 前置 | 什么都不需要：免账号、免域名【已确认】 | 域名 NS 必须托管在 Cloudflare；需要 `cloudflared tunnel login` 授权【已确认】 |
| 生命周期 | 跟着进程活，**官方写「无 uptime 保证」** | 装成系统服务常驻，UUID 固定，重启地址不变 |
| 硬限制 | **200 在途请求**（超出 429）、**不支持 SSE**、无 uptime 保证、官方明说「仅测试与开发」【已确认】 | 没有这些声明；规模参数是「单 tunnel 最多 25 replicas（100 连接）」【已确认】 |
| 访问控制 | `--allowed-mail` 邮箱一次性验证码（cloudflared ≥ 2026.9.2）【已确认】 | 可以挂 **Cloudflare Access**（Zero Trust，免费 50 席位，SSO / 邮箱 OTP / 设备策略） |

**有域名托管在 Cloudflare 就直接用 Named Tunnel**：`cloudflared tunnel login` →
`tunnel create` → `tunnel route dns egent example.com` → 装成服务。地址固定、证书自动、
能挂 Access，这才是「产品入口」；Quick Tunnel 只适合今天给人看一眼。

再和 Tailscale 对比——这三者的差别不在「免费额度」，在**工作层级**：

| | Cloudflare Tunnel（Named / Quick） | Tailscale |
| --- | --- | --- |
| 工作层级 | **L7 反向代理**：只代理 HTTP/HTTPS，TLS 在 Cloudflare 边缘终止 | **L3 组网**：WireGuard，协议无关 |
| 谁能看到明文 | **Cloudflare 能解密**（代码、输出、bash 结果都在其中） | 不能；DERP 中继只转发密文【已确认】 |
| 谁能访问 | 任何拿到那个公网 URL 的人（再靠 Access/密码挡） | 只有加入你 tailnet 的设备；`serve` 不对外，`funnel` 才是公网 |
| 手机端 | **不用装任何东西**，浏览器直开 | 必须装 Tailscale 官方 App（iOS/Android 都有） |
| 地址形态 | 你的域名，随便起、可分享 | `serve` 无公网地址；`funnel` 只能 `*.ts.net`，只能 443/8443/10000 |
| 协议支持 | 主要 HTTP/WS；**gRPC 官方文档自相矛盾** | 任意 TCP/UDP，gRPC 无脑可用 |
| 长连接限制 | Proxy Read **125s**→524（仅 Enterprise 可调）、Write 30s、idle **900s**→520【已确认】 | 没有这类 HTTP 层超时 |
| 身份与授权 | Cloudflare Access（SSO / OTP / 设备策略） | tailnet ACL + 设备身份；Serve 会附带身份头【已确认】 |
| 成本 | Tunnel 全计划免费；Access 免费 50 席位 | 6 用户、设备数不限；funnel 带宽上限官方「不可配置」且不公布数值【未确认】 |
| 典型失效 | 隧道进程挂、或长请求撞 125 秒 | 直连打不通回落 DERP（仍是密文，只是变慢） |

一句话记：**Quick Tunnel 是预览链接，Named Tunnel 是产品门面，Tailscale 是私人专线。**
前两个换个域名和证书就完事，第三个要求对方装客户端——但它换来了「第三方看不到明文」。

【未确认】Named Tunnel 是否完整支持 SSE：官方只对 Quick Tunnel 写明不支持，
Named Tunnel 没有这条限制声明，但仍受 125 秒读超时约束（流式响应要靠心跳维持）；
这一条没有一手正面承诺，需要实测。

### 8.2 两条链路的原理与接入步骤

**Cloudflare Tunnel 的原理**：本地跑一个 `cloudflared` 守护进程，它从你机器**主动出站**到
Cloudflare 边缘的 7844 端口——官方原文：每个 replica 建 **4 条 outbound-only、
post-quantum 加密的连接**，落到至少两个不同数据中心【已确认】。所以家里**一个入站端口都
不用开**。手机访问 `https://egent.example.com` 时，DNS 解析到的是 Cloudflare 边缘 IP
（不是你家的 IP），TLS 在边缘终止，Cloudflare 把请求复用那条早已建立的连接塞回
`cloudflared`，再转给 `http://127.0.0.1:<port>`。因为 TLS 在边缘终止，它天然是 **L7 反向
代理**：能挂 Access 策略、改 header、签证书——代价是也有 125 秒读超时、900 秒 idle 这些
HTTP 代理行为。

**Tailscale 的原理**：控制面只做两件事——分发公钥、协调 NAT 穿透；数据面是设备之间的
**WireGuard**。私钥不出设备，中继（DERP）只转发已加密流量，官方原文："A DERP server
blindly forwards already-encrypted traffic"【已确认】。每台设备拿到一个 tailnet 地址
（100.64.0.0/10 段）和 MagicDNS 名字；能不能直连取决于打洞结果，打不通先试 peer relay、
最后回落 DERP。所以它是 **L3 虚拟局域网**：你「访问对端的端口」就像在同一局域网里，
任意 TCP/UDP 协议都行，没有 HTTP 层的超时与改写。

接入步骤（Cloudflare，用 dashboard 生成 token 这条路最省事）：

1. `brew install cloudflared`
2. Dashboard → Networking → Tunnels → Create a tunnel → 选操作系统 → 复制它给的安装命令
3. 本机执行 `sudo cloudflared service install <TUNNEL_TOKEN>`（装成 launchd / systemd 服务）
4. 在该 tunnel 里加 Public Hostname：`egent.example.com` → `http://127.0.0.1:8080`
5. 内核监听 `127.0.0.1:8080`，**不要改绑定地址**
6. 手机：**什么都不用装**，浏览器打开 `https://egent.example.com`

（本地管理型隧道的等价物是 `cloudflared tunnel login` → `create` → 写 `config.yml` 的
`ingress` 段 → `route dns`。注意新版文档的 CLI 已经出现 `cf tunnels ...` 的写法，命令名会
变，token 那条路最稳。）

接入步骤（Tailscale）：

1. 本机装 Tailscale，`tailscale up`，浏览器登录
2. Admin → DNS 打开 HTTPS certificates（`*.ts.net` 由 Let's Encrypt 自动签发，走 DNS-01）
3. 内核监听 `127.0.0.1:8080`
4. `tailscale serve --bg 8080`（默认 HTTPS 443，得到 `https://<machine>.<tailnet>.ts.net`）；
   或 `tailscale serve --bg --tcp=8080 tcp://127.0.0.1:8080` 走裸 TCP；`tailscale serve status` 查看
5. 需要公网才 `tailscale funnel --bg 8080`
6. 手机：装 Tailscale → 登录**同一个 tailnet** → 打开 VPN → 浏览器打开那个 `*.ts.net` 地址

**两条路共同的一条**：网络层只解决可达性，不解决「谁能用」。Cloudflare 那边拿到 URL 的人
就能试，所以要配 Access 或内核自己的令牌；Tailscale 那边同一 tailnet 里的**任何设备**都能
访问到 `127.0.0.1:8080`（serve 就是代理过去），所以内核仍然要有自己的配对/令牌。别把
「在我的 tailnet 里」当成鉴权。

### 8.3 DDNS 是什么，为什么这条方案不需要它

**DDNS（Dynamic DNS，动态域名解析）** 解决的是「公网 IP 会变」这件事。家宽的 IP 是
DHCP 租约，光猫重启或运营商续约就换一个；如果把域名 A 记录写死成那个 IP，过几天就失效。
DDNS 的做法是在路由器/常驻机器上跑一个小客户端，定时查自己的当前公网 IP，一变就调 DNS
服务商的 API 把 A 记录改成新 IP，并把 TTL 压短（几十秒到两分钟）。早年没有隧道和 overlay
网络，家里 NAS 想有个固定域名就只有这条路，所以「DDNS + 端口映射 + Let's Encrypt」是自建
三件套。

**走 Cloudflare Tunnel 不需要它**，因为方向是反的：官方原文 "When you create a tunnel,
Cloudflare generates a subdomain at `<UUID>.cfargotunnel.com`. You point a CNAME record at
this subdomain"【已确认】。也就是说：

- 你的域名解析到的是 `cloudflared` 所在 tunnel 的子域，最终落到 **Cloudflare 自己的边缘**；
- 你的家宽 IP **从来没有出现在任何 DNS 记录里**，它变不变都无所谓；
- 固定域名由「出站隧道 + Cloudflare 边缘」保证，而不是靠「盯着 IP 变化去改记录」。

**顺带：DDNS 还会死在另一件事上——运营商大内网（CGNAT）。** 如果家宽拿到的是 NAT 后的
私网地址，你根本没有可被外部访问的公网 IP，端口映射也做不出来，DDNS 跟踪得再准也连不上。
自检：`curl -s https://api.ipify.org` 与路由器 WAN 口显示的 IP 对比——相同或 WAN 是
`100.64.0.0/10` 段之外的同一地址，说明有公网 IP；不同、或 WAN 落在 100.64–100.127 段，
说明在大内网里，只能走隧道或 overlay 网络。

三种思路成立条件对照：

| 思路 | 成立条件 | 你还得自己管 |
| --- | --- | --- |
| DDNS + 端口映射 | **必须有公网 IP**，且运营商不封 80/443 | DDNS 客户端、入站端口、证书、暴露面 |
| 隧道（cloudflared） | 只要能出网（7844），无需公网 IP | cloudflared 常驻 + Access/令牌 |
| Overlay（Tailscale） | 两端都能装客户端 | 客户端、tailnet ACL、令牌 |

### 8.4 现场实测：这条宽带到底能不能做 DDNS

方法（三步，都能自己跑，结果不含任何敏感信息）：

1. **拿到真实出口 IP，别被本机代理骗了**。本机设了 `http_proxy/https_proxy/ALL_PROXY`，
   `curl https://api.ipify.org` 拿到的是代理落地而不是宽带出口。用一个走直连规则的国内
   服务交叉验证：`curl -s https://myip.ipip.net`，它报出的运营商归属才是真实出口。
2. **判断有没有双重 NAT**：`traceroute -m 5 -n 223.5.5.5`。若第 2 跳就是 ISP 网关的公网
   地址，说明只有一层 NAT（你自己那台路由器），端口映射只需在一台上做；若第 2 跳仍是
   10.x / 192.168.x，就是运营商或上游路由器再做了一层 NAT，家庭侧映射无效。
3. **看端口是不是已经被占**：从内网直接打自己的公网 IP 的常见端口
   （`nc -z -G 2 -w 2 <公网IP> 80`，再 `curl -D - http://<公网IP>/` 看响应头）。
   路由器支持 NAT 回环时，已被转发的端口会连上并返回真实响应——这是判断「合租时端口有没有
   被别人占了」最快的办法；连不上不代表没开（很多路由器不支持回环），权威答案只有路由器
   管理页的端口转发列表。

本次结论（供选型参考，不记录具体地址）：该宽带是**单层 NAT + 公网 IPv4**，DDNS 路线技术
上成立；但 **80 端口已被同住者占用**并有 Web 服务在响应，443 空闲。也就是说 DDNS 路线
第一件事就是跟别人协调端口；而隧道路线不碰任何入站端口，两者可以共存（对方的 80 继续用，
隧道走 `egent.<domain>` 的 CNAME，与家宽端口无关）。

### 8.5 DDNS 与端口映射是两件事

常被混成一件事，其实分工完全不同：

| | DDNS | 端口映射（端口转发 / NAT） |
| --- | --- | --- |
| 解决什么 | 名字 → 那个会变的公网 IP | 公网 IP 的某个端口 → 内网某台机器的某个端口 |
| 存在哪 | DNS 服务商那边的记录，加一个**定时更新它的客户端** | **路由器**的 NAT 转发表里 |
| 谁在改 | 客户端定时调 API 改 A 记录，自动 | 人登录路由器管理页手动加一行 |
| 典型位置 | 路由器固件的「动态 DNS」功能，或 NAS/树莓派/常开电脑上的 ddclient | 路由器管理页的「端口转发 / 虚拟服务器」列表 |

所以「DDNS 规则在路由器上」不准确：路由器上可能有的是**DDNS 客户端**（填一次域名和账号，
之后自己定时更新），而真正的「规则」是**端口映射表**那一行。

两者必须配对才有意义：只有 DDNS → 域名解析对了，但外面打进来的包在 NAT 表里找不到对应
条目会被丢弃；只有端口映射 → 能连，但 IP 一变就失效。合租场景里「每次加规则都要登录路由器」
指的就是**端口映射那一行**——表在共享路由器里，加一个服务就要登进去加一行，还要跟同住的人
抢端口号。DDNS 客户端反而是配置一次就不用再动。

隧道方案把这两半同时省掉：`cloudflared` 从内往外建连，**不需要 NAT 表里有任何一行**（路由器
完全不用碰，不知道管理员密码也能跑），也不需要 DNS 跟踪 IP（CNAME 固定指向
`<UUID>.cfargotunnel.com`）。加一个新服务只是在 dashboard 或 `config.yml` 里多一条 hostname
映射，与他人和共享路由器无关。

### 8.6 域名托管在 Cloudflare 时，DDNS 怎么落

一个常见误解：以为 Cloudflare 仪表盘里有个「DDNS 开关」。没有。官方文档页
"Dynamically update DNS records"（Last updated Apr 16, 2026）给的是两个选项：
写脚本监控 IP 变化并推到 Cloudflare API，或者用第三方 `ddclient`【已确认】。所以
「在 Cloudflare 上设置 DDNS」的实际含义是：**建一个只限该 zone 的 API Token，再让一个
客户端定时调 API 改 A 记录**。

Cloudflare 侧要做的三件事：

1. **建 API Token**，用官方模板 **Edit zone DNS**（Zone → DNS → Edit），资源范围只勾那个
   zone。文档原文举例："Zone DNS Read for example.com allows the token to read DNS records
   only for that zone"【已确认】。不要用 Global API Key。
2. **有一条 A 记录**指向家里 IP，TTL 设短。
3. **决定 proxied（橙云）还是 DNS only（灰云）**——这决定整条链路长什么样：
   - 灰云：域名解析到你家 IP，手机直连，证书和暴露面全部自己承担；
   - 橙云：解析到 Cloudflare 边缘，CF 再回源到 A 记录里的 IP。**A 记录仍然要跟着 IP 变，
     所以 DDNS 依然要跑**，同时还得在路由器开 origin 端口——等于「手工版隧道」，只是多了
     一层 WAF，配置和暴露面没减少。

客户端（「设置」的另一半）跑在哪，三选一：路由器固件自带的 DDNS 功能（OpenWrt 的
`ddns-scripts` 有 cloudflare 类型）、一台常开机器上的容器（如 `timothymiller/cloudflare-ddns`）、
或官方文档点名的 `ddclient`。填 token + zone + 记录名，之后它自己按间隔跑。

**但走隧道的话，这一整节都不用碰**：隧道那条是 CNAME → `<UUID>.cfargotunnel.com`，链路里
不存在「你家 IP」这个概念，DDNS 无从谈起。域名托管在 Cloudflare 的唯一意义是省掉改 NS、
并且 dashboard 能自动帮你建那条 CNAME。

一个协作风险值得记：如果同住的伙伴也在同一个 zone 上用脚本管 A 记录，**别让两个 updater
去写同一条记录**——两者会互相覆盖，表现为域名偶尔解析到旧 IP。隧道不碰他的 A/CNAME，
天然不冲突。

### 8.7 术语表：Cloudflare 说的「边缘」到底指什么

| 词 | 指什么 | 为什么重要 |
| --- | --- | --- |
| **edge（边缘）** | Cloudflare 遍布全球的**机房节点**。你的域名解析出来的 IP 属于它，不属于你 | 它是第一个接到你手机 TCP/TLS 连接的机器；TLS 在这里终止，所以它能解密——也是 125 秒超时、900 秒 WebSocket 空闲这些行为的来源 |
| **anycast** | 同一段 IP 在**所有机房同时宣告**，BGP 把包送到拓扑上最近的那个 | 所以一个 IP 能服务全球；`dig` 出来的 `104.16.x.x` 不是某台机器，而是「整个边缘网络的入口」 |
| **colo** | 具体承接请求的那个机房，响应头 `cf-ray` 的后缀就是它的 IATA 代码（如 `-NRT` 东京成田） | 想知道自己实际落在哪个机房，`curl -sD - -o /dev/null https://<域名> \| grep cf-ray` |
| **origin（源站）** | 真正的服务所在，隧道场景里就是 `cloudflared` 后面的 `http://127.0.0.1:8080` | 边缘做代理、源站做真实业务；「回源」= 边缘去取源站内容 |
| **connector / replica** | 你机器上跑的那个 `cloudflared` 进程；同一 tunnel 可跑多个 replica（上限 25 个 / 100 连接） | 它是**主动出站**连到边缘的，所以你家不需要任何入站端口 |
| **DERP**（Tailscale） | Tailscale 在直连打不通时的加密中继 | 对照用：Tailscale 没有「边缘」概念，只有设备直连与中继——所以它给不了你证书和 WAF，但也看不到明文 |

隧道场景下一条请求的完整路径（这也是它和 DDNS 直连最本质的差别）：

```
手机 → DNS 得到 CF anycast IP → 最近边缘机房（终止 TLS、跑 WAF/Access）
     → Cloudflare 内部骨干 → 承载你 tunnel 连接的那个机房
     → 顺着 cloudflared 早已建立的出站连接 → cloudflared → 127.0.0.1:8080（origin）
```

也就是说，你家用宽的 IP 只在「cloudflared → 边缘」这一段以出站方式出现，**永远不对外解析、
不承接任何入站连接**。

### 8.8 Cloudflare 的三个超时到底在等什么

官方那张表的完整内容（`fundamentals/reference/connection-limits/`，全部【已确认】）：

| 名称 | 秒数 | 触发时返回 | 可配置 | 它在等什么 |
| --- | --- | --- | --- | --- |
| TCP connection establishment | 19 | 522 | 否 | 与源站建立 TCP 握手 |
| TCP request acknowledgment timeout | 90 | 522 | 否 | 请求发出去后源站的确认 |
| **TCP Keep-Alive Interval** | 30 | 520 | 否 | 连接存活探测 |
| **Proxy Idle Timeout** | **900** | 520 | 否 | 「连接已建立，但两端都没有 HTTP 请求/响应在流动」 |
| **Proxy Read Timeout** | **125** | **524** | 仅 Enterprise 可调（最高 6000） | **等源站返回响应** |
| **Proxy Write Timeout** | 30 | 524 | 否 | 边缘把数据写给客户端 |
| HTTP/2 Pings to Origin | —（默认 Off） | — | 是 | 主动给源站发 ping 保活 h2 连接 |

官方对 524 的定义：「Cloudflare successfully connected to the origin web server, but the origin
did not provide an HTTP response before the default **125 seconds** Proxy Read Timeout」。
520 的定义则是「源站返回了空的、未知的或不合预期的响应」——空闲超时被归到这一格。

**125 秒到底等了什么**：它等的是**响应头**，不是整个响应体。所以同一个 Agent 轮次，两种写法
结果完全相反：

```
写法 A（同步等结果，必然 524）
t=0      手机 POST /turns → 边缘 → cloudflared → 你的服务开始跑一轮
t=0..125 你的服务一个字节都没回（它在等 Agent 跑完）
t=125s   边缘放弃 → 手机收到 524；连接断了
t=20min  你的服务终于跑完、把结果写回去 → 没人接了

写法 B（先回响应头，再流式写）
t=0      手机 POST /turns → 服务立刻 202 + turn_id（响应头已回，125 秒计时结束）
t=0..    另开一条 WebSocket/SSE 持续推事件（心跳 20~30 秒一次）
t=20min  轮次结束，事件流照常推最后一条 → 全程没有 524
```

**900 秒到底等了什么**：连接已建立但**两个方向都没有数据流动**。只要有字节在动（包括 ping
帧）就重新计时。900 秒其实很宽松——手机上真正杀死长连接的从来不是它，而是：iOS 进后台约 5 秒
被 suspend、运营商 NAT 表项 5~30 分钟过期、Wi-Fi 切 4G。所以心跳要按 20~30 秒设计，而不是
卡在 899 秒边缘。

**分层提醒**：隧道场景下有两层超时——CDN 层（上表）在「客户端 ↔ Cloudflare Tunnel 服务」
之间，tunnel 层（Origin parameters）在「cloudflared ↔ 你的源站」之间，官方原文：
"When both layers apply, the shorter timeout takes precedence." 所以两边都要配，短板才算补齐。

**落地成三条设计要求**（对内核 RPC 面）：

1. `POST /turns` 只负责**发起**，立刻返回 `202 + turn_id`，绝不「等到跑完才响应」；
2. 进度与结果走**单独一条长连接**（WebSocket 优先，SSE 需心跳），不挂在那个 POST 上；
3. 断线重连带游标（`?since=<event sequence>`），用内核已有的 `Sequence` / `DeliverySeq` 补历史，
   而不是重放整轮。

这些限制只存在于「经 Cloudflare 代理」这条路上；Tailscale 和局域网直连都没有 HTTP 层超时，
但也就没有免费证书和 Access——还是同一个取舍。

### 8.9 Named Tunnel 到底支持哪些「流」

「支持流传输吗」要拆成四类分别回答，它们的结论并不一样：

| 流的形式 | Named Tunnel | 约束与坑 |
| --- | --- | --- |
| **SSE（服务端事件流）** | 支持 | 「不支持 SSE」这条**只写在 Quick Tunnel 的限制里**，Named Tunnel 没有该声明；但受 125 秒读超时约束的是**响应头**，所以必须先回头再持续写，并每 15~30 秒发一次 `: ping`。这一格没有官方正面承诺，属实测项【未确认】 |
| **HTTP chunked 流式响应** | 支持 | 同样是「响应头要早回」；单次写受 Proxy Write Timeout 30 秒约束，整体受 idle 900 秒约束 |
| **WebSocket（双向）** | **支持，全计划**【已确认】 | 需要在 dashboard 的 Network → WebSockets 打开开关（官方同页既写「无需额外配置」又给了开关，保险起见打开）；**空闲超时 900 秒**；见下面那条可靠性提醒 |
| **gRPC 流（含 bidi streaming）** | **公网 hostname 官方声明不支持**【已确认】 | Tunnel 文档原文 "Public hostname deployments are not currently supported"，唯一承诺路径是私有子网路由 + Cloudflare One Client。要用流式语义就走 ConnectRPC 或 WebSocket 承载，别赌 gRPC |
| 视频 / 大文件长时间流 | 受 service-specific terms 限制 | 官方要求这类内容用特定的付费服务承载 |

WebSocket 的两条官方原文值得抄下来：

- 空闲超时：「Cloudflare will close a WebSocket connection when no data is transmitted in either
  direction for a period of time. Enterprise customers can contact their account team to configure
  a custom idle timeout. To keep long-lived connections alive during periods of inactivity,
  implement a **client-side heartbeat (ping/pong)** mechanism.」
- 可靠性（比超时更致命）：「When Cloudflare releases new code to its global network, **we may
  restart servers, which terminates WebSockets connections**.」

后一条意味着「断线重连 + 游标补历史」不是优化项，而是**必须项**：Cloudflare 发版不规律，
你的长连接一定会被掐断，重连后必须靠 `?since=<seq>` 把缺口补上，而不是重放整轮。

计费口径也顺带记一下（免费额度下不花钱，但影响你对「一个连接」的理解）：一个 WebSocket
只算**一个长 HTTP 请求**，带宽按 Cloudflare → 客户端方向统计。

结论（对内核 RPC 面）：**事件流用 WebSocket，不用 SSE，也不用 gRPC bidi**；两个必做项是
20~30 秒心跳与「带游标自动重连」。
