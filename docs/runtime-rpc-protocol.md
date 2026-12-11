# 内核对外协议：选型决策

状态：**已定**（2026-12-10，第二版）。范围：内核对 TUI、手机端等消费层暴露的远程协议。
不涉及内核内部的 `runtime.Manager` 方法划分，那一步在协议定案之后做。

修订记录：第一版结论是「不用 gRPC，用裸 HTTP/JSON + WebSocket」。修订原因是
**gRPC + grpc-gateway 的方案化解了原先的第一条硬理由**——对外暴露的那一层是 HTTP/JSON，
不是 gRPC。结论改为：**首选 ConnectRPC，退路是裸 HTTP/JSON + WebSocket**。

---

## 0 结论

**首选 ConnectRPC**：一份 proto 定义，同一个 service 同时以 Connect（HTTP/JSON 或 protobuf）、
gRPC、gRPC-Web 三种协议对外，一个进程一个端口，不需要额外代理层。
**退路是裸 HTTP/JSON + WebSocket**：连代码生成链都不想引入时用，协议语义完全不变。

关键点：**对外的都必须是 HTTP/JSON，不是裸 gRPC**。\"一次定义、两种暴露\" 这个目标可以有三种
实现——grpc-gateway、Connect、或者手写两层——它们的差别只在机器件数、代码生成链和流式能力，
**在 Cloudflare 面前表现几乎一样**。

---

## 1 「gRPC 还是 RPC」这个问法本身要拆开

gRPC 就是一种 RPC。真正要分别拍板的是四个独立维度，混在一起谈就会得出错误结论：

| 维度 | 选项 | 本项目怎么选 |
| --- | --- | --- |
| 载体 | HTTP/1.1 / HTTP/2 / WebSocket | **HTTP/1.1**（对外必须是它，见 §2） |
| 编码 | JSON / protobuf | **JSON 优先**；Connect 可以两者同时支持 |
| 调用风格 | unary / server-stream / 双向流 | **unary 命令 + server-stream 事件下行**（双向流不是刚需，见 §2.2） |
| 框架 | 裸 gRPC / gRPC+gateway / ConnectRPC / 裸 HTTP+WS | **ConnectRPC**，退路裸 HTTP+WS |

---

## 2 为什么对外不能是裸 gRPC（以及 gateway 解掉了哪一条）

1. **Cloudflare Tunnel 的公网 hostname 官方声明不支持 gRPC。**
   Tunnel 文档原文："Cloudflare Tunnel supports gRPC traffic via private subnet routing.
   **Public hostname deployments are not currently supported.**"（另一个边缘页面又写 Free 计划
   支持 gRPC，两页互相矛盾——但按更具体的 Tunnel 文档，公网 hostname 这条路不该赌。）
2. **gRPC 要求 HTTP/2 端到端。**中间任何一跳退化都会坏，而且坏得不明显——表现是流卡住
   而不是报错。
3. **手机端成本不对称。**iOS 要背 grpc-swift，Android 要背 grpc-kotlin。

**你的 gateway 方案把第 1 条化解掉了**：gRPC-Gateway 是「gRPC 服务的 JSON 反向代理」，
对 CF 暴露的是 HTTP/JSON，gRPC 只在进程内/回环跑。所以「对外还是 HTTP」这个前提成立，
DNS 和隧道那一层完全不需要理解 gRPC。

### 2.1 但 gateway 的流式能力有硬边界（官方 README 原文）

grpc-gateway 的 Features 一节明确分成两组：

- **Supported**："Mapping streaming APIs to **newline-delimited JSON streams**."
- **No plan to support**（原文如此）："**True bi-directional streaming.**"

也就是：对外只有 **unary + server-stream（chunked NDJSON）**，没有真双向流。
对 egent 而言**这不是缺陷**——命令是离散的（发起轮次、取消、审批、插话），unary POST 刚好；
事件下行是长流，server-stream 刚好。需要真双向的是「终端字节流」那类场景，本项目没有。

### 2.2 gateway 与 Connect 的真实差别

grpc-gateway 的定位是「**先有 gRPC 服务、再补 REST 门面**」的补丁：它需要 `google.api.http`
注解、生成 `*.pb.gw.go`、额外装配一层路由、自己维护错误码映射表。
Connect 是同一个目标的原生形态：service 同时响应三种协议，没有注解、没有额外代理进程、
没有第二套错误映射。生态现状（2026-12-10 快照）：`connect-go` 约 4.2k star，
官方维护 `connect-es`（约 1.8k）与 `connect-swift`（约 176）。

所以如果你要的是「一次定义、两种暴露」：**Connect 少一层、少一套注解、少一次序列化**；
如果你团队已经熟悉 gRPC 生态、或者将来要接别的 gRPC 服务，gateway 也完全能用。
两者**对 CF 的暴露面一样**，都是 HTTP/JSON + chunked 流。

---

## 3 四选一对照

| 维度 | 裸 gRPC | gRPC + grpc-gateway | **ConnectRPC（首选）** | 裸 HTTP/JSON + WS（退路） |
| --- | --- | --- | --- | --- |
| 过 CF 公网 hostname | ❌ 官方不支持 | ✅（对外是 HTTP） | ✅（对外是 HTTP） | ✅ 最稳 |
| 流式能力 | 全（含 bidi） | unary + server-stream | unary + server-stream | unary + 双向 WS |
| 绕开 125 秒读超时 | 需长流 | 需 chunked 流 + 早回响应头 | 同左 | ✅ WS 握手即回 101 |
| 一条连接同时承载事件与命令 | 需两条流 | 需两条 | 需两条 | ✅ 天然双向 |
| 手机端实现成本 | 高 | 中（要网关生成的客户端或手写 HTTP） | 中（connect-es / connect-swift 官方客户端） | 低 |
| 机器件数 | 1 | **2**（gRPC 服务 + gateway） | 1 | 1 |
| 断线补历史 | 自己设计 | 自己设计 | 自己设计 | 自己设计（四者相同） |
| 调试 | grpcurl | curl / grpcurl | curl（Connect 就是 HTTP POST） | curl / wscat |
| 新增工具链 | protoc + buf + grpc-go | + protoc-gen-grpc-gateway + 注解 | buf + protoc-gen-connect-go | 无 |
| 慢客户端处理 | HTTP/2 流控 | 网关层缓冲 | 流控 | 自己做（内核已有 lagged 语义） |

「断线补历史」四者都要自己做——这一项不是选型理由，是**协议必须包含的语义**。

---

## 4 协议必须现在拍板的八条

这些条目决定内核怎么包装，改起来代价最大，所以先定死：

1. **载体与端口**：HTTP/1.1，同一端口（如 `127.0.0.1:8080`）。Connect 形态下路径是
   `/v1.<service>/<method>`，流式走 server-streaming（chunked）；退路的裸形态下用 `/v1/...` 路径 + WS。
2. **编码**：JSON（UTF-8）为首选，字段 snake_case；时间用 RFC 3339；序号用 JSON 数字，
   但**文档约定不超过 2^53**，超过则转字符串。Connect 形态允许客户端选 protobuf 编码，
   服务端必须两种都接。
3. **调用分类**：命令一律 unary（立即返回，绝不「等任务跑完才响应」）；事件一律走
   **server-streaming**（退路形态下是那条 WS）。Connect 形态下上行命令是独立短请求，
   不需要双向流。
4. **事件是服务端权威**：每个事件带单调递增 `Sequence`；客户端只按序号推进，不推断状态。
   状态快照与事件流是两种消息（`snapshot` / `event`），重连先收快照再收增量。
5. **断线补历史（必须项）**：流式请求带 `since=<sequence>`；服务端从内存环形缓冲补，
   缓冲不够（`ErrRuntimeSubscriberLagged` 语义）就降级成「重发快照」。
   理由：无论是 CF 发版重启还是手机切网，断连都是常态不是异常。
6. **幂等**：所有命令带 `client_request_id`；服务端在窗口内去重。
   手机网络重试极常见，没有这一条就会出现「重复启动一轮」「重复取消」。
7. **错误模型**：HTTP 状态码 + 稳定错误码枚举（不暴露 Go 错误文本作为契约）。
   现有哨兵映射示例：`ErrRuntimeSessionBusy` → `409 SESSION_BUSY`、
   `ErrRuntimeSubscriberLagged` → `409 SUBSCRIBER_LAGGED`。Connect 形态下用官方 error detail
   携带该枚举，JSON 形态下就是 body 里的 `code` 字段。
8. **鉴权与版本**：`Authorization: Bearer <device-token>`；版本走服务名/路径前缀与
   `X-Egent-Protocol` 协商头，不兼容变更才升 v2。（退路的 WS 形态下因为很多客户端不能自定义
   请求头，改用一次性 ticket。）

---

## 5 心跳与超时的协议层责任

- **流式连接要有应用层心跳**：间隔 20~30 秒，远小于 CF 的 900 秒空闲上限，也小于运营商
  NAT 表项过期时间。**不依赖框架特性**：Connect server-streaming 就在流里定期发一条空
  keepalive 消息（`flush` 后写），WS 形态则用 ping/pong 帧。
- **超时分层**：CF 的 125 秒只卡「响应头」，所以命令类必须立即返回；流式一旦建立就不再受它
  影响，只受 900 秒空闲约束。
- **不做长轮询**：长轮询必然反复撞 125 秒，且手机上耗电。
- **断连是常态**：CF 官方写明发版重启会终止长连接，客户端必须默认「会断」，重连走
  `since` 游标补历史。

---

## 6 代价与退回方式

- 代价一（选 Connect）：要引入 `buf` / `protoc` 链，并把生成产物纳入版本库（否则构建需要
  本地装 protoc）。建议把生成产物提交入库，CI 只校「生成结果未过期」。
- 代价二：一份 proto 同时约束两套协议，字段演进必须保持兼容（加字段、不删不改类型）。
  缓解：字段编号一旦发布不重用，废弃走 `reserved`。
- **退回方式**：如果代码生成链真的成了负担，退到裸 HTTP/JSON + WS——**协议语义（§4 八条）
  原样不变**，只需重写两端的编解码层。这也是为什么先定语义、后定框架是对的。

---

## 7 待验证（决定选型的那一项排第一）

1. **Connect server-streaming 能不能稳定穿过 Cloudflare Named Tunnel**（chunked 响应是否被
   缓冲、125 秒是否只影响响应头、心跳能不能保住连接）。这是选 Connect 的唯一未知项，
   建议先做一个 echo + 一个 server-stream 方法的 smoke test，过了再全面铺。
2. Connect 的 `connect-swift` 在 iOS 上的 server-streaming 与后台断连行为（未核实）。
3. Named Tunnel 对 SSE 的支持没有官方正面承诺（仅 Quick Tunnel 明写不支持）；选 server-stream
   后需实测确认它不被当成 SSE 特例处理。

---

## 8 附：几种「流」在线上到底长什么样

先拆两个被混在一起的层次：

- **传输层分段**：HTTP/1.1 的 `Transfer-Encoding: chunked`（每段带十六进制长度前缀）或 HTTP/2
  同一 stream 里的多个 `DATA` 帧。**一个传输块和一条业务消息不是一一对应的**——一个 chunk
  可以装多条消息，一条消息也可能横跨几个 chunk。这是最常见的误解来源。
- **应用层帧格式**：chunked 只是「响应还没结束」，里面装什么由协议自己定。SSE、Connect、
  gRPC 的差别全在这一层。

### 8.1 unary 与 server-stream

- **unary**：一个请求 → 一个响应，请求结束响应也结束。普通的 RPC 调用。
- **server-stream**：一个请求 → **一个不结束的响应**，服务端边算边往这个响应里写多条消息，
  直到它主动收尾。客户端不能在这条响应里再发东西（上行要另开请求）。

对内核的含义：`StartTurn` 这类命令是 unary（立刻返回 turn_id）；`SubscribeSession` 这类事件
是 server-stream（一次订阅，持续推送到轮次结束或连接断开）。

### 8.2 四种流式格式的线上形态

```
SSE（浏览器标准，文本）
HTTP/1.1 200 OK
Content-Type: text/event-stream
Transfer-Encoding: chunked
<len>data: {"type":"model_delta","text":"你"}\n\n
<len>data: {"type":"tool_started"}\n\n
<len>: ping\n\n                        ← 注释行当心跳

Connect server-stream（信封帧，可 JSON 可 protobuf）
HTTP/1.1 200 OK
Content-Type: application/connect+json
Transfer-Encoding: chunked
<len>[flags:1B][长度:4B BE][{"type":"model_delta",...}]
<len>[flags:1B][长度:4B BE][{"type":"tool_started"}]
<len>[flags:1B][长度:4B BE][{"error":{...}}]      ← 结束帧带结构化错误

grpc-gateway 的 NDJSON（server-stream 的 REST 映射）
<len>{"result":{"type":"model_delta",...}}\n
<len>{"result":{"type":"tool_started"}}\n

gRPC server-stream（仅 HTTP/2）
DATA: [长度:4B][protobuf]
DATA: [长度:4B][protobuf]
HEADERS(trailers): grpc-status: 0
```

### 8.3 对照

| 维度 | SSE | Connect server-stream | gRPC server-stream | gateway NDJSON |
| --- | --- | --- | --- | --- |
| 载体 | HTTP/1.1 chunked 或 h2 | 同 | **仅 HTTP/2** | 同 SSE 层 |
| 帧格式 | `data: ...\n\n` 文本行 | 1B 标志 + 4B 长度 + 载荷 | 4B 长度 + 载荷 + trailers | 每行一个 JSON |
| Content-Type | `text/event-stream` | `application/connect+json`（或 `+proto`） | `application/grpc` | `application/json` |
| 浏览器原生支持 | ✅ `EventSource` | 否（需 connect-es，基于 fetch） | 否（需 grpc-web） | 否（自己读流） |
| 自动重连 | ✅ 内建（`Last-Event-ID`） | 自己做 | 自己做 | 自己做 |
| 流中报错 | 只能塞进 data 字段 | ✅ 结束帧带结构化 error | ✅ trailers | 弱 |
| 二进制载荷 | ❌ 纯文本 | ✅ | ✅ | ❌ |
| 心跳方式 | `: ping` 注释行 | 空消息帧 | 空帧 | 空行 |

### 8.4 对本项目的影响

1. **这四种都不受 125 秒读超时影响**——前提是响应头早回。它们的差别不在超时，在帧格式。
2. **差别真正落在「错误语义」上**：一轮失败时，客户端要能区分「网络断了」和「轮次失败了」。
   SSE 的 HTTP 状态已经是 200，失败只能靠自己在 data 里加字段；Connect/gRPC 有结构化的结束帧
   或 trailers，天然能表达「这一轮为什么失败」。这是选 Connect 而不是 SSE 的主要理由。
3. **上行永远另开请求**（server-stream 是单向的）。手机上就是「一条长流 + 若干短 POST」。
   想合成一条连接才需要 WebSocket。

---

## 9 拓扑：TUI 到底要不要走网络

一个容易形成的错误印象是「TUI 走 RPC、手机走 HTTP」。**不是这样**，有两处要纠正：

### 9.1 同一个 handler 同时说三种协议

Connect 的 handler 不区分「给 TUI 用」还是「给手机用」——它在同一个端口上同时接受：

- **Connect 协议**：HTTP/1.1 `POST /v1.Egent.SessionService/CreateSession`，`Content-Type:
  application/json` 或 `application/proto`；
- **gRPC 协议**：HTTP/2 + `application/grpc`；
- **gRPC-Web**：给浏览器用的那种。

所以「Web 端走 HTTP、别的走 RPC」这种分工不存在：**谁来连都能选自己方便的协议，服务端是同一份代码**。

### 9.2 TUI 不一定需要走网络

是否给 TUI 加网络客户端，取决于**内核和界面是否跨机**：

| 拓扑 | 内核 | TUI | 手机 | 建议 |
| --- | --- | --- | --- | --- |
| **A 单机（现状）** | 本进程 | **in-process 直接调管理器** | HTTP → 同一个进程里的 handler | ✅ 推荐起点 |
| B 单机 + 强制统一 | 本进程 | 走 loopback RPC | 走 RPC | ❌ 多一次序列化、多一个失败点，净亏 |
| C 跨机 | 常驻某台机器 | 走 RPC（同一份生成的 client） | 走 RPC | ✅ 这才是 Connect 的真正价值 |

A 拓扑下进程内是两条并行路径，共用同一批方法语义：

```
ui/tui/client.go 的 Client 接口   ← 能力契约（Go 层）
   ├─ 实现一：runtime.Manager（in-process，TUI 现在就这么用）
   └─ 实现二：Connect handler（把同一批方法翻译成网络协议）→ 手机 App / 浏览器
```

之所以值得这样做：`Client` 接口已经存在，等于契约已经写好；网络层只是第二个实现，不是重写。
而且 A 拓扑下 TUI 零网络成本，出问题时少一个变量。

### 9.3 一个必须提前说清的细节

**Connect 的 HTTP 不是 REST。**路径是 `/v1.Egent.SessionService/CreateSession`，方法一律 `POST`
（少数幂等调用可用 GET），不是 `POST /sessions`、`DELETE /sessions/{id}` 那种资源风格。
如果手机端**一定要**资源化 REST（比如想让第三方用简单 curl 就能试），那需要额外一层：
grpc-gateway 的注解，或者手写一个薄的 REST 门面。首版不建议做——它只是同一批方法的第三种表达。

### 9.4 客户端可用性（2026-12-10 快照）

官方维护四套：`connect-go`（约 4.2k star）、`connect-es`（约 1.8k）、`connect-swift`（约 176）、
`connect-kotlin`（约 151）。四个都是「官方 org 下」的实现，但 Swift/Kotlin 的成熟度与生态
明显小于 Go 侧，选它就意味着这两端要自己扛调试。这也是 §7 里「connect-swift 的流式与后台
断连行为未核实」那条的来源。

---

## 10 统一 RPC 拓扑：决策与落地清单

**决策（2026-12-10 拍板）**：内核只对外提供 Connect RPC，**TUI 与手机端同为客户端，不保留
in-process 快捷路径**。理由是契约只有一份、日常使用就在验证它，不存在「本地能跑、远程炸」的
漂移；顺带 TUI 免费获得「连远处内核」的能力。

### 10.1 好消息：契约比预想的小

读代码得到两个事实，它们大幅降低这次改造的规模：

1. **TUI 从来不用 `TurnHandle.Wait`**，只用 `handle.Info().TurnID`
   （`ui/tui/model.go` 里取 TurnID 的那处）。也就是说 `StartTurn` 只要返回 `TurnInfo` 就够，
   `*runtime.TurnHandle` 那个内部装着 `*agent.EventStream`、`inbox` 和闭包的句柄
   **根本不需要进契约**。
2. **只有 `entry/headless` 调 `Wait`**（`entry/headless/headless.go`），而它要的终态
   `EventTurnCompleted` 已经带 `Result`。所以网络客户端可以「由事件流合成 Wait」，
   不必把它做成一个独立的阻塞方法。

真正要重新定义的只剩 `SessionSubscription`（channel + hub 指针，无法跨网络）和确认
`SessionSnapshot` 可序列化（它只含 `domain.Session` + `[]domain.Message` + 占用状态，可以）。

### 10.2 必须一起改的清单

1. **`Client` 接口三处签名**（`contract/client.go`）：
   - `StartTurn` 返回 `TurnInfo`，不再返回 `*TurnHandle`；
   - `SubscribeSession` 返回一个由客户端实现自己造的本地订阅类型（只暴露
     `Events() <-chan SessionEvent` / `Err()` / `Close()`）；
   - 其余方法原样——它们已经是纯数据进出。
2. **`tui.Options` 里四个「只在本机有意义」的字段必须变成服务**（这是最容易被漏掉的一块）：
   - `ModelSwitcher`（接口）→ `ModelService`：`ListModels` / `CurrentModel` / `SetModel`；
   - `SkillsFor func(workingDirectory) *skills.Catalog`（函数值！）→ `SkillsService`，
     或随会话快照一起返回；
   - `MCPLoading bool` + `MCPReady <-chan MCPLoadResult` → 内核状态查询 + 一个 `mcp_ready` 事件；
   - `GitBranch`（本地探测）→ 内核侧探测后随快照返回；`LogPath` 是内核自己的本地路径，
     客户端只负责展示。
3. **协议类型映射**：`domain.ContentPart` 是 interface（text/image/document/tool_call/
   tool_result/reasoning/web_search 七种）→ proto 用 `oneof`，JSON 用类型判别字段；
   `TurnEvent.Err` 是 Go `error` → 换成 `{code,message}` 结构化错误。
4. **时序竞态**：现有约束是「订阅必须先于启动」（见 `AGENTS.md` 事件与并发一节）。跨网络后
   这是两条请求的先后，天然有窗口。**建议把 `StartTurn` 直接做成 server-stream**：一次请求
   既发起轮次又推该轮次的事件流，竞态从协议层消失。若坚持 unary，则响应必须带 `turn_id`，
   且客户端保证「先订阅、再启动」。
5. **启动与单实例**：新增 `egent serve`（内核进程），`main.go` 不再把 `*runtime.Manager`
   直接交给 `tui.Run`。单实例用 socket 文件 + 文件锁；意外退出要有清理（否则下次起不来）。
6. **本地传输与鉴权**：内核监听 loopback TCP（cloudflared 要指向它），**本地也必须令牌**
   ——否则同机任意进程都能指挥你的内核；令牌文件用 0600 权限保护。unix socket 可作为 TUI
   专用通道的后续优化（权限天然隔离），但不是一个必经步骤。
7. **不要双路径并存**：一旦切到 RPC，就删掉 in-process 路径。两套实现同时活着，正是
   「契约不统一」这种缺陷的温床。
8. **成本认知**：内核与 TUI 变成两个进程，内存近似翻倍（egent 的卖点是峰值 63 MB）；
   启动多一次握手；调试时多一个进程要看日志。

### 10.3 落地顺序（每步都能独立验证）

1. **契约层**：新建中立包（如 `client/`），搬 `Client` 接口进去，改上面三处签名；
   TUI 只依赖 `client.Client`。此时用现有 `*runtime.Manager` 写一个适配实现，行为不变，
   `go test ./ui/tui` 全绿。
2. **事件类型可序列化**：给 `SessionEvent` / `domain.Message` / `ContentPart` 写编解码，
   加「编解码往返」测试。这一步不需要网络。
3. **Connect handler**：proto 先只定义 `GetSessionSnapshot`（unary）+ `SubscribeEvents`
   （server-stream），挂到 loopback 上，用 curl 打一遍。
4. **过隧道验证**：同一 handler 挂到 Named Tunnel，手机浏览器/curl 验证流式不被缓冲、
   心跳能保住连接（这是 §7 那条待验证项）。
5. **TUI 切客户端 + `egent serve`**：TUI 换成 Connect client 实现，删掉 `main.go` 里的
   in-process 路径；补 `serve` 的单实例与清理。之后再按功能把剩余方法铺开。
