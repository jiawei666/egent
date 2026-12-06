# 本地评测

`eval/` 是一套「能反复跑、能定位失败」的小回归集，用来回答一个问题：
**改了提示词、工具或上下文策略之后，egent 的能力有没有变差。**

它不追求复刻公开榜单的 harness。公开基准（Terminal-Bench、SWE-bench 等）测的是
「模型 × harness」的组合，而且需要容器和补丁判定；这里的题目只覆盖
「读代码 → 改文件 → 跑命令 → 验证」这条主线，单题几秒到几十秒，适合每次改完
就跑一遍。

## 快速开始

```sh
export EGENT_LLM_PROVIDER=openai
export EGENT_LLM_API_KEY=...
export EGENT_LLM_BASE_URL=...    # 可选，自建网关
export EGENT_LLM_MODEL=...       # 建议固定，多次运行才可比

eval/run.sh                      # 跑全部题目，按当前源码构建被测二进制
eval/run.sh --task add-cli-flag  # 只跑一道
eval/run.sh --repeat 3           # 每题跑三次，观察波动
```

`run.sh` 会按当前源码 `go build` 到 `eval/.runs/bin/egent`，源码比二进制新时自动
重建；也可以用 `--bin` 指定已构建的二进制。

## 一道题是怎么跑的

```
eval/tasks/<name>/
├── task.md     必填，给 Agent 的提示词
├── work/       可选，初始工作区的种子文件（复制到临时目录）
├── check.sh    必填，判定脚本；退出码 0 表示通过
├── env         可选，追加到本次运行的 .env，用于单题覆盖配置
└── tests/      可选，判定用的权威测试，放在 work/ 之外防止被改
```

每次尝试都在 `eval/.runs/<时间戳>/<题目>/<第几次>/` 下进行：

| 路径 | 内容 |
| --- | --- |
| `work/` | 题目工作区，`EGENT_WORKDIR` 指向这里 |
| `state/` | 运行状态目录，含 `.env`、`egent.db`、`egent.log` |
| `home/` | 空的 `HOME`，让本机 skills 和用户配置不参与本次运行 |
| `prompt.md` | 本次的提示词 |
| `agent.out` / `agent.err` | Agent 的标准输出与标准错误 |
| `check.log` | 判定脚本的输出 |

三个隔离点是刻意的：

- **进程环境清空**（`env -i`）：配置只来自 `state/.env`，父进程的环境变量不会
  悄悄改变某次运行。
- **工作区独立**：每题一份干净副本，上一题改坏的文件不会影响下一题。
- **HOME 独立**：`~/.agents/skills` 不进提示词，题目是自包含的。

## 判定与结果

`check.sh` 在工作区里执行，拿到两个环境变量：`EVAL_WORK_DIR`（工作区）和
`EVAL_TASK_DIR`（题目目录）。判定用的权威测试放在题目目录里，`check.sh` 覆盖到
工作区后再跑，这样 Agent 改测试无法蒙混过关。

结果按运行写一行 JSONL（默认 `eval/.runs/results/<时间戳>.jsonl`）：

```json
{"task":"add-cli-flag","repeat":1,"status":"pass","agent_exit":0,"check_exit":0,"duration_sec":41,"session":"session_abc","run_dir":"..."}
```

`status` 取值：

| 值 | 含义 |
| --- | --- |
| `pass` | Agent 正常结束，且 `check.sh` 通过 |
| `fail` | Agent 正常结束，但判定不通过 |
| `error` | Agent 退出码非 0（模型/工具/装配出错） |
| `timeout` | 超过 `--timeout` 被终止 |

退出码：全部 `pass` 时为 0，否则为 1，方便放进 CI 或 git hook。

## 怎么读一次失败

先看 `agent.err` 的末尾，那里有稳定的终态行：

```
session session_xxx turn 1 completed
```

拿 `session` 去查本地状态或 Langfuse：

```sh
sqlite3 -line eval/.runs/<时间戳>/<题目>/1/state/egent.db \
  "SELECT sequence, role, step_seq, substr(parts,1,600) FROM messages ORDER BY sequence;"
```

失败通常分成三类，对应不同的修法：

| 现象 | 含义 |
| --- | --- |
| `status=error`，错误里有 `model call` | 模型或网关问题，先看 `agent.err` 的原文 |
| `status=fail`，`check.log` 指出具体断言 | Agent 理解或执行不到位，看它改了哪些文件 |
| `status=timeout` | 步数或命令耗时失控，看 `agent.err` 里最后几个工具调用 |

## 加一道题

1. 建目录 `eval/tasks/<name>/`，写 `task.md`（提示词，最后一句要求它收尾总结）。
2. 需要初始文件就放 `work/`；题目必须自包含，不依赖网络和本机状态。
3. 写 `check.sh`：只依赖 `bash` 和标准库（`python3` 可用），失败时打印原因并
   返回非 0。
4. 判定用的测试放 `tests/`，由 `check.sh` 复制进工作区，不要直接放进 `work/`。
5. 先用 `work/` 的初始状态跑一次 `check.sh`，确认它**失败**；再手工改好跑一次，
   确认它**通过**。两条都验证过再提交，否则题目可能在白白放水。
6. 需要单题改配置时写 `env`，例如限制步数预算：

```sh
EGENT_AGENT_STEP_BUDGET_WARNINGS=12,24
```

## 口径与边界

- **同一模型、同一步数预算、同一工具集**才能横向比较；换模型后的分数变化不代表
  harness 变好或变差。
- 单题单次的结果是随机的，报数字时至少跑 `--repeat 3`，只看趋势，不报小数点。
- 题目数量少时波动大，这里的目标是「发现回归」而不是「给出排名」。
- `state/` 里有模型凭据副本（`state/.env`），不要把 `.runs/` 提交或分享；
  `eval/.runs/` 已在 `.gitignore` 中。
- Agent 通过 `bash` 工具派生的子进程能读到 egent 进程的环境变量，因此凭据对
  Agent 可见；这些题只在本机跑，不要把它当沙箱。

## 接公开基准

`egent -p "<prompt>"` 就是给外部 harness 的适配点：

```sh
egent -p "修复这个仓库的构建失败" --cwd /path/to/repo -v
```

- 正文写标准输出，过程和终态写标准错误（`-v` 打开工具调用与推理摘要）。
- 提示词可以从标准输入读：`-p -`，长提示词因此不受命令行长度限制。
- 退出码固定：`0` 完成、`1` 失败、`2` 用法错误、`130` 被中断。
- 结束时标准错误有一行 `session <id> turn <n> <status>`，用于回查会话。

接 Terminal-Bench 这类容器化基准时，把 egent 二进制装进镜像，用上面的命令包一层
adapter 即可；注意 egent 目前只支持 OpenAI Responses 与 Anthropic Messages 协议，
自建网关需要暴露 `/v1/responses`。

## 提示词消融实验

`eval/ablation/` 用同一套题目回答另一个问题：**写给 Agent 看的说明文字值不值得占用
上下文窗口。** 三个条件只差工作区里的说明文字：

| 条件 | 工作区文本 |
| --- | --- |
| `A` | `git show HEAD:AGENTS.md` 全文 + HEAD 里的项目技能 |
| `B` | 当前工作区的 `AGENTS.md`（精简候选） |
| `C` | 什么都没有 |

```sh
export EGENT_LLM_MODEL=...        # 必须固定，否则不可比
eval/ablation/run.sh              # 每条件每题 3 次，实验根目录在 /tmp 下
python3 eval/ablation/score.py --root /tmp/egent-ablation
python3 eval/ablation/audit.py --root /tmp/egent-ablation   # 文字到底被读了吗
```

判定规则在 `eval/ablation/PREREGISTER.md` 里预先写定，评分脚本是 `rubric/*.sh`
（只读工作区产物，看不到条件名）。实验根目录必须落在仓库之外，否则
`workspace.RepositoryRoot` 会向上找到仓库根，把仓库自己的 `AGENTS.md` 注入进每个条件。

审计结论和实测分数见 `docs/context-audit.md`。
