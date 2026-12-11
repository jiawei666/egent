# 目录分层建议

状态：**已实施**（2026-12-11）。落地时有一处调整：`contract` 需要引用 `core/runtime`
的公开类型（`TurnInfo`、`SessionEvent` 等），因此它不算叶子，允许依赖 `domain` 与 `core`，
禁止依赖 `adapters`／`app`／`entry`／`ui`。

依据：非测试代码的实际依赖图（2026-12-11 快照，业务单测已清空）。这不是审美排序，
判据只有一条——**谁能 import 谁**，以及新增代码时「该放哪」有没有唯一答案。

---

## 0 结论

保留 `domain` / `config` / `pkg` 三个高扇入叶子不动，把其余收敛成 4 组目录：

```
main.go            入口
domain/            领域模型与接口（叶子）
config/            配置加载（叶子）
pkg/               通用辅助（叶子，约定不放业务语义）
core/              核心执行：agent、runtime、contextmgr
adapters/          实现：llm、storage、mcp、tools、observability
contract/          界面与远程共用的契约（现在躲在 ui/tui 里）
entry/             入口与一次性命令：cli、headless
ui/tui/            交互界面（纯消费）
app/               装配（只装配，不再 import ui）
prompts/ skills/   文本与技能资源（小、正交，留顶层）
guardrail/         静态检查
```

顶层项从 17 个 Go 包降到 11 个，每个新文件都能一眼找到落点。

---

## 1 现在的真实分层（从依赖图读出）

| 层 | 包 | 依赖谁 |
| --- | --- | --- |
| 叶子 | `domain`（零内部依赖）、`pkg`、`config` | 标准库 |
| 核心执行 | `agent` | domain、contextmgr、pkg |
| | `runtime` | domain、agent、pkg |
| | `contextmgr` | domain、pkg |
| 实现 | `llm`、`storage`、`mcp`、`tools` | config、domain、pkg |
| | `observability` | domain、**agent**（实现 `agent.Middleware`） |
| | `skills`、`prompts` | domain、pkg |
| 装配 | `app` | 上面全部 **+ ui** |
| 入口 | `main.go`、`cli`、`ui/headless` | app、config、pkg、ui |
| 界面 | `ui/tui` | domain、pkg、runtime、skills |

**结论：依赖方向基本已经干净。** 唯一真正的反向边是 `app → ui`，`ui/` 这个目录名
把两个不同层混在了一起。

---

## 2 三个真问题（按严重度）

1. **`app → ui` 是反向依赖**（`app/app.go:30`、`app/tui_client.go:8`）。
   成因：界面契约（`tui.Client`、`tui.Options`、`tui.MCPLoadResult`）住在界面包里，
   于是装配层要知道界面层。后果很具体：**加第二个界面（Web、手机）就必须改 `app`**。
   这是本次分层里唯一非改不可的项。
2. **实现包与核心平级**：新增一个 provider / 存储 / 传输实现时「放哪」没有唯一答案，
   全靠 `guardrail` 里 9 条逐包枚举的规则去拦。规则是"事后检查"，不是"结构自明"。
3. **入口分散三处**：`main.go`、`cli`、`ui/headless`。而 `ui/headless` 依赖 `app`、
   `ui/tui` 不依赖 `app`——**`ui/` 里放着两个不同层的东西**，目录名误导。

---

## 3 依赖矩阵（谁能 import 谁）

| 目录 | 允许 import | 禁止 |
| --- | --- | --- |
| `domain` | 标准库 | 其他一切内部包 |
| `config`、`pkg` | 标准库 | 其他一切内部包（保持叶子） |
| `core/*` | domain、config、pkg、core 内彼此 | adapters、contract、app、entry、ui |
| `adapters/*` | domain、config、pkg、**core 的接口**（`observability` 实现中间件属此例） | adapters 彼此、contract、app、entry、ui |
| `contract` | domain（只放类型与接口，不放实现） | core、adapters、app、entry、ui |
| `app` | 全部 | —（唯一装配点） |
| `entry/*` | app、config、pkg、contract | core 实现细节、adapters 具体实现（可有例外，需登记） |
| `ui/tui` | domain、pkg、core/runtime、contract、skills | adapters、app、entry、config |
| `guardrail` | 只读源码文本 | 一切内部包 |

`adapters` 之间互相禁止，这条是新加的：两个实现包互相调用，说明其中一个其实是核心。

---

## 4 guardrail 规则从 9 条枚举降到 5 条按层

现在每条规则要列出 11 个包前缀，加一个实现包就得手工加一条。分层后按"层"判定：

```go
var layerRules = []layeringRule{
	{from: []string{"domain"}, forbidden: []string{"core", "adapters", "contract", "app", "entry", "ui"}},
	{from: []string{"core"}, forbidden: []string{"adapters", "contract", "app", "entry", "ui"}},
	{from: []string{"adapters"}, forbidden: []string{"adapters", "contract", "app", "entry", "ui"}}, // 彼此也不许
	{from: []string{"contract"}, forbidden: []string{"core", "adapters", "app", "entry", "ui"}},
	{from: []string{"ui"}, forbidden: []string{"adapters", "app", "entry"}},
}
```

新增 `adapters/embedding/` 之类自动落在规则下，不需要改守卫。

---

## 5 迁移成本（实测）

| 分组 | 包 | 需要改 import 的文件 |
| --- | --- | --- |
| `adapters/` | llm、storage、mcp、tools、observability | 12 |
| `core/` | agent、runtime、contextmgr | 21（agent 7、runtime 10、contextmgr 4，含重合） |
| `entry/` | cli、headless | 4 |
| `contract/`（新增） | 从 `ui/tui/client.go` 抽出 4 个类型 | 约 5 |
| **不动** | domain、config、pkg | 73 / 14 / 29 —— 收益为零 |

**现在是迁移最便宜的时刻**：业务单测已清空，106 个 `_test.go` 不用跟着改 import。
一次性改动约 40 个文件。

---

## 6 建议顺序（每步独立可 `go build`）

1. **`contract/`**：把 `Client`、`EventStream`、`Options`、`MCPLoadResult` 从 `ui/tui`
   搬进 `contract/`。这一步直接拆掉 `app → ui` 的反向边——也是后面接 RPC 的必经之路
   （远程客户端与本地适配器都要实现同一份契约）。
2. **`adapters/`**：一次搬 5 个包，同时把 `guardrail` 规则改成按层判定。
3. **`core/`**：搬 3 个包。
4. **`entry/`**：`cli` 与 `headless` 收进来，`ui/` 从此只剩 `tui`（真的只是界面）。

---

## 7 不建议做的

- **不要动 `domain` / `config` / `pkg`**：73 / 14 / 29 个文件要改 import，换来的只是目录
  整齐，一条约束都没变。
- **不要现在上 `internal/`**：Go 里它是唯一能编译期强制的机制，但一旦加上就再也公开不了。
  等 `domain` 接口稳定、真有人复用时再收，且只收 `adapters/`。
- **不要把 `ui/tui` 改名成 `ui`**：它就是界面；将来 Web/手机是并列的 `ui/web`、`ui/mobile`。
- **不要为了整齐把 `prompts` / `skills` 塞进别的层**：它们是叶子资源，塞进 `adapters/`
  会让它们看起来像"可替换实现"，其实不是。
