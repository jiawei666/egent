# 交接文档：Terminal-Bench 2.0 评测现状与待办

> 写于 2026-12-06。面向接手的 agent：本文只记**已验证的事实**，未验证的会标注「未验证」。

## 1. 用户的问题（需要回答/决策）

1. **自动压缩阈值 80% 是不是太高？**
   用户观察：用 Codex 时压缩频率高；用 egent 时「很久很久才压缩一次」。想知道 DSH（DeepSeek Harness）与 Codex 各自何时压缩。
   → 已派子代理调研 Codex / DSH / Claude Code / Gemini CLI 的触发阈值，**结果尚未回收**。

2. **要不要做 goal（目标）功能？**
   用户的假设：长任务中 agent 丢失了题目要求，所以需要一个 goal 机制始终记住目标。
   → **数据已推翻这个假设**，见 2.3。

3. **要不要追 4.0 / 4.1 榜单？**
   当前跑的是 2.0。4.0 有 66 题、镜像 176.9GB（仅 x86_64）；4.1 的题目定义 harbor 能解析，但**镜像包未知**。
   → 未开始；用户已同意先收尾 2.0。

## 2. 测试现状

### 2.1 成绩

| 项 | 数值 |
| --- | --- |
| 数据集 | `terminal-bench@2.0`（github.com/laude-institute/terminal-bench-2 @ `69671fbaac6d`），89 题 |
| **结果** | **52 通过 / 87 已判定 = 59.8%** |
| 未判定 | `mteb-leaderboard`（`registry.json` 拉不到）、`train-fasttext`（用户要求停止，已跑 57 分钟未收敛） |

分类通过率：

| 类别 | 通过/总数 | 通过率 |
| --- | --- | --- |
| debugging | 5/5 | 100% |
| data-processing | 4/4 | 100% |
| security | 7/8 | 88% |
| software-engineering | 15/26 | 58% |
| data-science | 4/7 | 57% |
| system-administration | 5/9 | 56% |
| scientific-computing | 4/8 | 50% |
| mathematics | 2/4 | 50% |
| file-operations | 2/5 | 40% |
| machine-learning / model-training | 1/3、1/3 | 33% |
| games / data-querying / video-processing | 0/1 | 0% |

**口径（报数必须一起写）**：egent + `workbuddy/deepseek-v4.1-flash`；Terminal-Bench 2.0 全量 89 题；**arm64 原生镜像**（AISBench 官方 aarch64 包 `alexgshaw/*:20251031`，无 Rosetta）；agent 时限 ×2（离线）／×3（联网）；verifier ×2／×3；容器内 apt/pip 走国内源；adapter 预装 uv；3 job × 3 并发；题目自带 verifier 判定。

公开榜单对照（同一 2.0）：GPT-5.5 73.2%、Claude Opus 4.8 70.0%（官方 scaffold + 默认时限）。我们低约 10 点，但**时限放宽了 2–3 倍**。

### 2.2 失败分类（35 道失败）

| 类别 | 题数 | 典型证据 |
| --- | --- | --- |
| 产物没生成 / 路径错 | 8 | `extract-moves-from-video`：`/app/solution.txt` 不存在；`regex-chess`：`/app/re.json` 不存在；`sam-cell-seg`：`/app/test_output.csv` 不存在 |
| 编译/构建失败 | 4 | `polyglot-c-py`：`gcc returncode=1`；`winning-avg-corewars`：`pmars` 命令失败 |
| 输出格式不合约 | 4 | `gcode-to-text`：得 `haggooD3...`，要求 `flag{...}`；`configure-git-webserver`：缺 `TEST PASSED` |
| 数值/阈值未达标 | 3 | `tune-mjcf`：1.197 要求 ≤0.6；`video-processing`：226 要求 ≤223 |
| 逻辑/算法错 | 5 | `sparql-university` 结果集不符；`torch-pipeline-parallelism` diff 0.0138 |
| 基础设施故障 | 8 | `qemu-startup`、`chess-best-move` 等验证器无输出；`reshard-c4-data` CAS 解码错误 |
| 其他 | 3 | `headless-terminal` ModuleNotFoundError 等 |

**合计前四类 19 道（54%）属于「要求没被执行」，而不是「要求丢失」。**

### 2.3 关键结论：goal 假设不成立（已用数据验证）

- 归档的 22 份 `egent.log` 中，**触发上下文压缩的次数为 0**（含 `extract-moves-from-video` 126 次工具调用、`sam-cell-seg` 105 次）。
- 原因：1M 窗口 × 80% 触发比 ≈ 800k token，单题远达不到。
- 因此题目要求**从头到尾都在上下文里**，失败是「看到了却违反/没自检」，不是「忘了」。
- → 「把 goal 原文钉住（首条消息不参与压缩）」解决不了这批失败；真正需要的是**验收清单 + 收尾自检**。

### 2.4 已修复的三个系统性问题（都在 adapter 里）

| 问题 | 现象 | 修复 |
| --- | --- | --- |
| 验证器装 uv 失败 | 题目 `tests/test.sh` 从 `releases.astral.sh` 装 uv，国内容器 SSL 失败 → `uvx: command not found` → 24 道题测试根本没跑就记 0 分 | `install()` 里 apt 装 `python3-pip` + 清华源 pip 装 uv 并放 PATH；重跑后 11 道转通过 |
| 没有现场 | 只有验证器判决，没有 agent 产物与日志，无法 `harbor job regrade`，也无法复盘 | `run()` 结束前把工作区打包进 `/logs/artifacts`、egent 日志拷进 `/logs/agent`，且放在 `finally` 里 |
| 磁盘撑爆导致假失败 | Docker 虚拟盘满 → `overlay2 pivot dir` 失败 → 容器起不来，表现为 `NonZeroAgentExitCodeError` | 提高 Docker 磁盘到 120GB；失败题重跑后 `mcmc-sampling-stan`、`rstan-to-pystan`、`nginx-request-logging`、`hf-model-inference` 均转通过 |

## 3. 待办事项（按优先级）

### P0-a 验收清单 + 收尾自检（预计收益最大）

- 目标：吃掉 2.2 里前三类失败（约 15 道），通过率 59.8% → 68%+。
- 做法建议：Turn 级中间件（`WrapStep` + 收尾钩子），维护可勾选清单：
  - 题目指定的文件路径是否存在且非空
  - 输出是否严格匹配题目要求的格式/字样（如 `flag{...}`、`TEST PASSED`）
  - 数值/性能阈值是否达标（未达标不许收尾）
  - 编译是否成功（`gcc returncode=0`）
- 清单可用现有的 `domain.MessageSourceAgent` 运行时消息注入（和步数提醒同一条路）。
- 验证：重跑那 15 道（镜像都在本地，约 1 小时）。

### P0-b 压缩预算可观测 + 绝对值上限

- 现状：`contextmgr/budget.go`，`target = window × 0.80 − window × 0.05`，`retain = window × 0.16`。
- **观测盲区**：从不记录「本次请求算了多少预算」，导致无法回答「在窗口的百分之几触发」。
- 待办 1：`resolveBudget` 算完后打一条 slog（window / output_reserve / target / retain）——1 行代码。
- 待办 2：加绝对上限，`triggerAt = min(window × ratio, TriggerTokens)`，默认值等子代理调研（Codex ≈ 180k、我们 272k 模型 ≈ 204k、1M 模型 ≈ 750k，差 4 倍）。
- 参考事实：本会话（session_4f243c55aa49，turn 105）压缩过一次，`before_tokens=114,572`、`after_tokens=3,427`（`before` 是**被丢弃部分**的量，不是总量；`model` 列记的是**摘要模型**）。

### P1 goal 钉住（首条消息不参与压缩）

- 只有在**小窗口模型**下才有价值（如 `codex/gpt-6-luna` 真实 272k，压缩会频繁触发）。
- 做法：压缩时不遮蔽本轮第一条 user 消息（及同轮 skill 注入），固定前置在 `compacted` 里；设上限（如超过 8k token 只保留前 N 行）。
- 位置：`contextmgr/manager.go` 计算 `shadowedIDs` 与拼 `compacted` 处；补 `TestCompactionKeepsTaskStatement`。

### P1 工具输出上限可能截断编译错误

- `EGENT_TOOL_RESULT_MAX_BYTES` 默认 16KB；`gpt2-codegolf`、`polyglot-c-py` 的 stderr 被截断，agent 看不到完整编译错误。

### P2 追 4.0 / 4.1

- 4.0：66 题，OBS 有 `terminal-bench-4.0-images-x86_64.tar`（176.9GB）与 `selected-0.20`（29.6GB），**仅 x86_64**；arm64 需 Rosetta。
- 4.1：题目定义 harbor 可解析（`-d terminal-bench@4.1`），**镜像包未找到**；镜像命名是 `harborframework/terminal-bench:<task>-<hash>`，需从 Docker Hub 拉。

## 4. 环境与复现

### 关键路径

| 文件 | 作用 |
| --- | --- |
| `bench/harbor/egent_agent.py` | Harbor adapter（国内源 + uv 预装 + 现场归档） |
| `bench/harbor/build.sh` | 交叉编译 Linux 二进制（`arm64`/`amd64`） |
| `bench/harbor/extract-images.py` | **按需从 OBS 大包抽单个镜像**（见坑 1） |
| `bench/harbor/run-batches.sh` | 分批跑 + 断点续跑 + 批间清镜像 |
| `bench/harbor/watchdog.sh` | 每 3 分钟记状态，卡住告警 |
| `bench/status.sh` | 一屏概览 |
| `bench/REPORT.md` / `bench/FAILURES.md` | 成绩报告 / 失败原因（含断言原文） |
| `bench/tb-results.txt` | 逐题台账 |
| `bench/jobs/` | 每个 trial 的 `result.json`、`verifier/test-stdout.txt`、归档日志 |

### 典型命令

```bash
export PYTHONPATH=$PWD                      # 必须，否则 adapter import 失败
harbor run -d 'terminal-bench@2.0' -i <任务> \
  -a 'bench.harbor.egent_agent:EgentAgent' -m workbuddy/deepseek-v4.1-flash \
  -n 3 --job-name x --jobs-dir bench/jobs \
  --environment-build-timeout-multiplier 20 --agent-timeout-multiplier 3 --verifier-timeout-multiplier 3

# 按需抽镜像（整包导不下时的唯一办法）
python3 bench/harbor/extract-images.py --only alexgshaw/<task>:20251031
docker load -i bench/images/<task>-20251031.tar
```

## 5. 已知坑（都踩过）

1. **整包导不下**：89 个镜像约需 133GB，Docker 虚拟盘 120GB，导入到第 65 个即 `no space left`。必须用 `extract-images.py` 按需抽。包尾 22GB 处有个 8.1GiB layer，其 ustar 头 size 写成 0、真实长度在 **PAX 扩展头**里，只读 ustar 头的解析器会失步。
2. **`registry.json` 在 `raw.githubusercontent.com`**，国内时通时断；拉不到时 harbor 起不来。临时办法：用 `harbor run --path <本地缓存任务目录>` 绕过（缓存位于 `~/.cache/harbor/tasks/*/<task>`）。
3. **磁盘满的伪装**：VM 盘满时表现为 `Error setting up pivot dir` + `AddTestsDirError` + `NonZeroAgentExitCodeError`，看起来像 agent 失败。判断办法：看 `trial.log` 里有没有 `no space left`。
4. **删镜像不还给宿主**：`docker rmi` 后宿主空间不释放，必须 `docker desktop stop/start` 压缩才回来（实测 18GB → 99GB）。
5. **`PYTHONPATH` 必须传给 harbor 进程**：写在同一行 `export ... && nohup ... &` 会把它放进子 shell，主进程拿不到。
6. **并发不要开大**：镜像拉取是串行瓶颈，历史上 3–4 路并发会把彼此拖死；跑题用 3×3 并发较稳。

## 6. 尚未验证 / 有疑问

- 本会话压缩时的**实际窗口**与触发百分比（缺 budget 日志，见 P0-b）。
- 子代理关于 Codex / DSH / Claude Code 压缩阈值的调研结论（进行中）。
- 联网题里 8 道「基础设施故障」到底是验证器超时还是环境问题，未逐题定位。
- 4.1 的镜像来源。
