# 运行时占用对标

记录 egent 与其他 TUI coding agent 的启动、内存、并发与长任务实测，供 README 对外引用。
原始数据在 `log/`（不纳入版本控制）：`log/tui-mem-2026-12-05/`（TUI 采样）、
`log/long-task-2026-12-04/`（长任务与并发）。

## 一句话结论

egent 单实例常驻 40–50 MB（footprint 24 MB），是 Claude Code 的 1/5、OpenCode 的 1/16；
热启动 140 ms；同一台机器可以几十路并行跑，而长任务（14 分钟、78 次工具调用）正常收尾、
退出后不留子进程。

## 对标表

| agent | 栈 | 冷启动到首帧 | 热启动到首帧 | 空闲 RSS | 空闲 PSS / footprint | 实测峰值 | 安装体积 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **egent** | Go + Bubble Tea | 1.28 s（首次页载入） | **138–140 ms** | **48 MB** | **24 MB** | RSS 62.6 / footprint 37 MB（跑完 42 s、7 次工具调用的真实轮次） | **62 MB** |
| Crush | Go | 0.45 s | 0.08 s | 81 MB | 81 MB | — | 96 MB |
| Goose | Rust | 0.41 s | 0.05 s | 72 MB | 71 MB | — | 315 MB |
| Codex CLI | Node + Rust | 0.51 s | 0.03 s | 179 MB | 178 MB | — | 339 MB |
| Claude Code | Bun + JS | 1.04 s | 0.27 s | 241 MB | 240 MB | RSS 256 MB（启动峰值） | 219 MB |
| OpenCode | Bun + Zig TUI | 6.23 s | 2.85 s | 786 MB | 785 MB | RSS 961 MB（启动峰值） | 185 MB |
| Aider | Python | 6.75 s | 0.82 s | 200 MB | 196 MB | — | 574 MB |

读数：常驻内存是同栈 Crush 的约 60%、Claude Code 的 1/5、OpenCode 的 1/16；热启动与 Codex、
Crush、Goose 同档，比 OpenCode 快 20 倍。

## egent 实测明细（真 TUI，发布口径二进制 62 MB）

| 阶段 | RSS 均值 / 峰值 | phys_footprint | CPU 均值 / 峰值 |
| --- | --- | --- | --- |
| 冷启动 → 首帧 | 20.3 MB 爬升 / 46.3 MB | — | 5.9% / 19.8% |
| 空闲稳态（10 s） | 47.9 / 48.7 MB | **24 MB** | 0.3% / 1.6% |
| 轮次中（42 s、7 次工具调用） | 47.8 / **62.6 MB** | 37 MB | 1.7% / 12.5% |
| 轮次后（6 s） | 45.4 / 54.3 MB | 37 MB | 0.5% / 26.6% |

- 空闲实例 `VSZ` 443 MB（Go 预留虚拟空间，不可用于对比），RSS 47.7 MB、footprint 24 MB、CPU 0.1%。
- 无头对照（无 TUI）：本体均值 37–41 MB、峰值 50–55 MB → **TUI 只多 7–10 MB**。
- macOS 上 RSS 约为 footprint 的 2 倍，差值是可回收的代码页与共享库（62 MB 二进制的常驻只读段）。

## 启动开销拆解

| 阶段 | 耗时 | 说明 |
| --- | --- | --- |
| 首次 exec 载入 62 MB 二进制 | ~980 ms | `--version` 首次 0.98 s、随后 0.02 s；页缓存冷的磁盘读，不是初始化 |
| tmux server / pane 冷启 | ~300 ms | 仅测量环境引入，用户实际是终端直接 exec |
| 首建数据库 + 12 个迁移 | ~7 ms | 已有库只查版本，约 2 ms |
| `config.Load` + `llm.ListModels` + 技能扫描 + TUI 初始化 | **18 ms** | `egent starting` → `tui started` 的日志间隔 |
| 渲染到首帧 | 余量 | 热启动总计 138–140 ms |

启动阶段唯一的网络依赖是 `app/model.go` 的 `llm.ListModels`（填充 `/model` 菜单与回退候选）：
本机代理 10 ms，公网可能 200–800 ms。它当前同步阻塞首帧，建议改成后台刷新（与 MCP 加载同套路）。

## 并发与长任务（已有结论）

| 场景 | 实测 |
| --- | --- |
| 7 路并行、单轮任务 | 合计 RSS 中位 295 MB（峰值 329.6 MB），合计 CPU 中位约 3%、峰值 4.6%，7/7 完成 |
| 单轮真实任务 | 5 分 37 秒 – 8 分 41 秒，41–69 次工具调用 |
| 三连轮长会话 | 14 分 21 秒，78 次工具调用（76 成功），118 条消息，0 次压缩，三轮全部 `turn completed` |
| 长会话资源 | 本体 RSS 均值 41.4 MB / 峰值 54.7 MB，CPU 均值 0.2% / 峰值 1.0% |
| 工具子进程 | `go build`/`go test` 单进程峰值 233–665 MB（与本体无关，属工具链成本） |

待补：1/4/8/16 路并发的内存/CPU/耗时曲线，以及共享同一 `egent.db` 时的写锁竞争。

## 口径（对外引用必须带上）

- **egent**：macOS / arm64 / 8 核，发布口径二进制（`-trimpath -ldflags "-s -w"`），独立 tmux pty
  启动真 TUI，独立 HOME 与 SQLite，每 100 ms 采 `ps -o rss=,%cpu=`，`footprint -p` 取
  `phys_footprint`；空会话空闲 10 秒取值后驱动一个真实轮次。
- **其他 agent**：第三方 startup benchmark（Linux、16 核、容器内 pty、进程树 RSS/PSS、到提示符取值），
  版本快照：Crush 0.93.1、Goose 1.50.0、Codex CLI 0.154.0、Claude Code 2.1.268、
  OpenCode 1.18.30、Aider 0.86.2。
- `phys_footprint` ≈ Linux `PSS`，两列可直接横比；`RSS` 会高估（约 2 倍）。
- egent 的「实测峰值」是**跑完真实轮次**，其他 agent 的峰值是**启动峰值**——这一列对 egent 更不利，仍然领先。
- 竞品的「冷启动」未说明是否清页缓存，跨工具比较**只用热启动列**。

## 不占优的部分

- **工具子进程谁都不便宜**：egent 233–665 MB，第三方真实会话工具树 3.5–5.4 GB。
- **竞品数字不唯一**：Codex CLI 另一份非交互测量只有 44.7 MB 峰值，与 179 MB 来自测法差异。
- **智能不占优**：模型能力取决于所选 provider，表中不比较效果。

## README 可直接引用（草稿）

> ### 资源占用
>
> egent 是一个静态 Go 二进制，没有 Node/Python 运行时。空闲时约占 48 MB RSS（24 MB 实际物理内存），
> 跑完一个真实轮次峰值 62.6 MB；热启动到可输入约 140 ms。
>
> | agent | 热启动 | 空闲 RSS | footprint / PSS | 峰值 |
> | --- | --- | --- | --- | --- |
> | egent | **140 ms** | **48 MB** | **24 MB** | 62.6 MB |
> | Crush (Go) | 80 ms | 81 MB | 81 MB | — |
> | Codex CLI | 30 ms | 179 MB | 178 MB | — |
> | Claude Code | 270 ms | 241 MB | 240 MB | 256 MB |
> | OpenCode | 2850 ms | 786 MB | 785 MB | 961 MB |
>
> 也就是说，同一台机器上 egent 的并发密度约为 Node/Bun 系 agent 的 5–16 倍；
> 7 路并行实测合计约 300 MB、CPU 3–4.6%，全部正常完成。
>
> 口径：egent 在本机 macOS/arm64 实测；其他 agent 为第三方 Linux startup benchmark 数据
> （进程树 RSS/PSS，到提示符取值），版本与复现方法见 `docs/benchmark.md`。

## 复现

```sh
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=bench" -o /tmp/tui-mem/egent .
tmux new-session -d -s mem -x 120 -y 40 \
  "cd <workdir> && HOME=<isolated> EGENT_SQLITE_PATH=<db> /tmp/tui-mem/egent"
ps -o rss=,%cpu= -p <pid>   # 每 100 ms
footprint -p <pid>          # phys_footprint
```
