# Harbor 适配器（Terminal-Bench）

把 egent 接进 [Harbor](https://harbor-docs.randomseedlabs.space/) 跑 Terminal-Bench。
Harbor 的「installed agent」模型是：把 Agent 装进任务容器 → 在容器里跑一次任务
→ 由任务自带的 verifier 判定。egent 自带 `bash` 与文件工具，容器里的任务目录就是
它的工作区，所以适配器只负责三件事：传二进制、注环境变量、跑 `-p`。

## 前置

| 依赖 | 说明 |
| --- | --- |
| Docker | ≥20.10，compose v2；容器架构与宿主机一致（Apple Silicon 为 arm64） |
| harbor | `uv tool install harbor`（国内加 `UV_DEFAULT_INDEX=https://pypi.tuna.tsinghua.edu.cn/simple`） |
| 磁盘 | 单题镜像通常 1–3GB；Terminal-Bench 2.0 全量镜像数十 GB |
| 模型网关 | 必须监听 `0.0.0.0`，容器通过 `host.docker.internal:<port>` 访问 |

## 准备二进制

```sh
./bench/harbor/build.sh          # 产物：bench/bin/egent-linux-<arch>（不提交）
```

## 跑单题

```sh
export EGENT_LLM_API_KEY=...
export EGENT_LLM_MODEL=deepseek-v4.1-flash
export PYTHONPATH=.

harbor run -d 'terminal-bench@2.0' -t <task-name> \
  -a bench.harbor.egent_agent:EgentAgent \
  -m "$EGENT_LLM_MODEL" -n 1
```

先跑 `--install-only` 可以只验证「二进制进容器 + `egent --version`」这一步：

```sh
harbor run -d 'terminal-bench@2.0' -t <task-name> \
  -a bench.harbor.egent_agent:EgentAgent -m "$EGENT_LLM_MODEL" --install-only
```

## 跑子集与全量

```sh
# 10 道题，4 并发
harbor run -d 'terminal-bench@2.0' -l 10 \
  -a bench.harbor.egent_agent:EgentAgent -m "$EGENT_LLM_MODEL" -n 4

# 指定若干道
harbor run -d 'terminal-bench@2.0' -i 'task-a' -i 'task-b' \
  -a bench.harbor.egent_agent:EgentAgent -m "$EGENT_LLM_MODEL" -n 2

# 全量（89 题），结果写在 jobs/<job-name>/
harbor run -d 'terminal-bench@2.0' \
  -a bench.harbor.egent_agent:EgentAgent -m "$EGENT_LLM_MODEL" -n 8
```

## 容器内镜像源

适配器在 `install()` 里**无条件**把容器内的下载源切到国内镜像（不改题目文件，
只改下载地址）：

| 目标 | 替换 | 依据 |
| --- | --- | --- |
| apt（amd64） | `archive.ubuntu.com` / `security.ubuntu.com` → `mirrors.aliyun.com` | 单请求 2.4s → 0.13s |
| apt（arm64） | `ports.ubuntu.com` → `mirrors.aliyun.com/ubuntu-ports` | arm64 镜像用的是 ports 源，不改就完全没生效 |
| apt（debian 系） | `deb.debian.org` → `mirrors.aliyun.com` | 部分题目基于是 debian |
| pip | `index-url` → `pypi.tuna.tsinghua.edu.cn` | — |

实测 `apt-get update` 从 **1m14s 降到 8.4s**。Terminal-Bench 的 verifier 自己也要
装 `curl` 与 `uv`，所以这一步同时降低了 `VerifierTimeoutError` 的概率。

**口径影响**：装到的包版本可能与默认源有细微差异，报告里必须写明
「容器内 apt/pip 走国内源」。

## 环境变量

全部可选，除 `EGENT_LLM_API_KEY`：

| 变量 | 默认 | 作用 |
| --- | --- | --- |
| `EGENT_LLM_API_KEY` | 无（必填） | 注入容器内的 egent |
| `EGENT_BENCH_MODEL` | `-m` 参数 | 容器内使用的模型 ID |
| `EGENT_BENCH_BASE_URL` | `http://host.docker.internal:3425/v1` | 容器内访问的模型网关 |
| `EGENT_BENCH_PROVIDER` | `openai` | `openai`（Responses）或 `anthropic` |
| `EGENT_BENCH_WORKDIR` | `/app` | 容器内的任务目录 |
| `EGENT_BENCH_WEB_SEARCH` | `false` | 是否开启提供商原生联网搜索 |
| `EGENT_BENCH_BINARY` | `bench/bin/egent-linux-<arch>` | 覆盖待上传的二进制 |
| `EGENT_BENCH_ARCH` | 宿主机架构 | 选择二进制文件名 |

容器内的状态写在 `/tmp/egent.db`、`/tmp/egent.log`，不污染任务目录。

## 结果怎么看

- 每个 trial 在 `jobs/<job>/<task>/` 下有 agent 日志与 verifier 输出；
  通过率由 Harbor 汇总，口径是「verifier 退出码 0」。
- egent 的退出码保留自己的约定（0 完成、1 失败、2 用法错误、130 中断），
  非零表示这一轮 agent 运行没正常结束，不等于任务判定失败。
- 题目指令按原样传给 egent（含换行），适配器只做 shell 转义。

## 目前没有做的部分

- **ATIF 轨迹**：适配器没有把 egent 的原生日志转成 ATIF，Harbor 的轨迹预览里
  看不到逐步工具调用。要看细节请读 `jobs/<job>/<task>/` 下的 stderr，那里有
  `[tool] <name> <ok|error>` 行。需要的话再补 `convert_trajectory`。
- **断点续跑**：没有实现 Harbor 的 resume 能力，中断后重跑会从零开始。
- **多模型对比**：一个 job 只跑一个 `-m`；对比不同模型请分别跑并各自记录
  `-m`、`-n`、`--timeout-multiplier` 与代码版本。
