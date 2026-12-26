# 资源占用实测

> 以下性能记录和测试命令对应测量时的版本。当前工作区已移除测试文件。

记录一次真实多进程对话的内存与 CPU 实测结果，供评估「同时开 N 个 egent 跑长任务」
的成本。测量脚本见 `scripts/resource-probe.sh`，无头入口见 `entry/cli`。

## 测量方法

- 入口：`go test -c -o /tmp/egent-headless.test ./entry/headless`，用 `-test.run '^TestRun$'`
  启动，`EGENT_HEADLESS_PROMPT` 提供任务。每个进程独立数据库与日志，避免互相干扰。
- 采样：`./scripts/resource-probe.sh -n egent-headless.test -d 180 -i 5 -o ...csv`，
  按进程名匹配，5 秒一次，RSS 取 `ps` 常驻内存，CPU 取两次采样间的累计 CPU 时间增量。
- 整机：macOS / arm64 / 8 核 / Go 1.24.4，模型走本机 HTTP 代理（`http://127.0.0.1:3425/v1`）。

## 场景

7 个进程同时执行同一个任务：

> 逐个检查当前仓库 runtime 目录下的所有 .go 文件（不含测试文件）：先列出文件，
> 再对每个文件读取内容、统计函数数量并说明职责，最后运行 `go build ./...` 验证
> 编译。全部完成后给出汇总表。

一次会话、一个轮次，含十几步工具调用（`ls`、`grep`、`read`、`bash`）和一次编译。

## 结果

| 指标 | 数值 |
| --- | --- |
| 每进程 RSS | 起步 39–43 MB，峰值 46–49.5 MB（全程增长 5–9 MB） |
| 7 进程合计 RSS | 中位 295 MB，典型 285–330 MB，峰值 329.6 MB |
| 每进程 CPU | 均值 0.4–0.5%，峰值 0.6–0.8% |
| 7 进程合计 CPU | 中位约 3%，峰值 4.6%（整机 8 核的 0.4–0.6%） |
| 任务耗时 | 采样跨度 77 秒；最快约 50 秒完成，最慢约 66 秒 |
| 完成情况 | 7/7 `turn 1 completed`，退出码 0 |

逐进程峰值 RSS：49.5 / 49.1 / 48.9 / 48.7 / 48.6 / 47.1 / 46.1 MB。

对照：单个进程常驻 36–50 MB（与 TUI 空闲时同量级）；7 个进程合计约为单进程的
7 倍，没有共享开销。

## 结论

1. **内存随进程数线性放大。** 每个进程有独立的 Go 堆、GC、上下文缓存和 SQLite
   连接，无法摊薄。按当前版本，7 路并行需要预留约 300 MB 常驻内存，单进程按
   50 MB 估算峰值即可。
2. **CPU 不是瓶颈。** 7 路并行合计仅 3–4.6%，时间几乎都花在等模型响应上；CPU
   只被 `go build`、JSON 编解码和 SQLite 写入短暂占满，属毫秒到秒级脉冲。
3. **单轮次内内存涨幅有限。** 从首帧到峰值只增长 5–9 MB，主要来自上下文消息和
   transcript 缓存；轮次越长、工具输出越多，RSS 会继续小幅上行。

## 测量噪声

采样中有一帧 7 个进程的 RSS 同时掉到约 16.7 MB，下一帧回到 27–39 MB。这是
macOS 在内存压力下回收或压缩常驻页造成的（`ps` 只报常驻页），不是进程真的释放
了内存。统计已剔除该帧；需要更细的堆构成时用 `vmmap --summary <pid>` 或
`sample <pid> 10`，`pprof` 的 `inuse_space` 不含 goroutine 栈和运行时预留，
不能直接和 RSS 对比。

## 复现

```sh
go test -c -o /tmp/egent-headless.test ./entry/headless
PROMPT='逐个检查当前仓库 runtime 目录下的所有 .go 文件（不含测试文件）：先列出文件，
再对每个文件读取内容、统计函数数量并说明职责，最后运行 go build ./... 验证编译。
全部完成后给出汇总表。'
for i in $(seq 7); do
  (EGENT_HEADLESS_PROMPT="$PROMPT" \
     EGENT_SQLITE_PATH=/tmp/mem2-$i.db \
     EGENT_LOG_PATH=/tmp/mem2-$i.log \
     /tmp/egent-headless.test -test.run '^TestRun$' -test.timeout 900s \
     >/tmp/mem2-$i.out 2>&1) &
done
./scripts/resource-probe.sh -n egent-headless.test -d 180 -i 5 -o /tmp/mem2-7.csv
```

`-test.timeout 0` 或足够大的值必须显式给出，否则 `go test` 默认 10 分钟会杀掉
长任务；`EGENT_SQLITE_PATH` 必须显式指定，测试二进制按自身工作目录解析相对路径。

## 长会话实测：三连轮，14 分 21 秒

上表只覆盖 50–70 秒的单轮任务。这一节记录一次真实的长任务：**同一个会话连续三轮**
（新增 `pkg/expr`、基于它实现 `infrastructure/tools/calc.go` 并收敛 `tools` 的公共辅助、补文档并
跑全量验证），全程采样品级资源占用。

### 结果

| 指标 | 数值 |
| --- | --- |
| 会话总时长 | 14 分 21 秒（采样跨度 850 秒） |
| 每轮时长 | 6 分 25 秒 / 5 分 28 秒 / 2 分 21 秒 |
| 工具调用 | 78 次（76 成功 / 4 失败），`bash` 50、`edit` 10、`write` 10、`read` 9 |
| 消息数 | 118 条，上下文压缩 0 次 |
| egent 本体 RSS | 均值 41.4 MB，峰值 54.7 MB |
| egent 本体 CPU | 均值 0.2%，峰值 1.0%（整机 8 核） |
| 子进程峰值 RSS | 665 / 654 / 437 MB，来自 `go build`、`go test`、`go vet` 的编译阶段 |
| 交付物复核 | `go vet ./...` 通过、`go test ./...` 全包通过、`pkg/expr` 覆盖率 91% |

### 结论

1. **长任务不会卡在工具调用上。** 三轮共 78 次工具调用，最大一次工具间隔来自一次
   全量 `go test ./...`，属于命令自身耗时，不是轮次停滞；三轮都以 `turn completed`
   正常收尾，退出码均为 0。
2. **内存随消息累积缓慢上行。** 14 分钟内均值 41 MB 上下，比 7 进程并行测量的单进程
   均值（40 MB 左右）略高，涨幅来自消息与工具结果累积，未出现台阶式增长。
3. **CPU 仍不是瓶颈。** 等模型的时间占绝大部分，本体 CPU 均值 0.2%、峰值 1.0%。
   报告里的几百 MB 峰值来自 `go` 工具链子进程，不是 egent 本体。
4. **同一会话多轮才是长任务的正确测法。** 在当前模型（单步 2–5 秒）下，单纯堆任务量
   顶不住 10 分钟：6 个新包 + 跨包重构的单轮任务也只跑 6 分 56 秒。

### 测量中发现并修复的两处缺陷

- `bash` 工具超时后只杀直接子进程，`go test` 这类子树会变成孤儿继续读写工作区。
  现在命令在独立进程组中启动，取消与超时都结束整组（见 `infrastructure/tools/procgroup_*.go`）。
- 无头入口启动后没有清理 `EGENT_HEADLESS_*`，在仓库内执行 `go test ./...` 时测试
  入口会读到同一个提示词，递归重启整套无头运行。现在 `headless.Run` 装配前清除
  这些变量（见 `entry/cli/run.go`）。

### 复现

```sh
# 同一会话连续三轮：每轮用上一轮的 session 标识续跑
EGENT_HEADLESS_PROMPT="$(cat /tmp/turn1.txt)" \
  EGENT_SQLITE_PATH=/tmp/long.db EGENT_LOG_PATH=/tmp/turn1.log \
  /tmp/egent-headless.test -test.run '^TestRun$' -test.timeout 3600s >/tmp/turn1.out 2>&1
EGENT_HEADLESS_SESSION=session_xxx EGENT_HEADLESS_PROMPT="$(cat /tmp/turn2.txt)" \
  EGENT_SQLITE_PATH=/tmp/long.db EGENT_LOG_PATH=/tmp/turn2.log \
  /tmp/egent-headless.test -test.run '^TestRun$' -test.timeout 3600s >/tmp/turn2.out 2>&1
./scripts/resource-probe.sh -n egent-headless.test -c -i 5 -d 3600 -o /tmp/long.csv
```

采样要用 `-c` 一并统计子进程，否则看不到 `go` 编译阶段的峰值；同时用 `lsof +D <工作副本>`
确认没有上一轮遗留的孤儿进程，否则会把别的进程算进来。

## 未覆盖的边界

- 单轮任务（50–70 秒）与三连轮会话（14 分 21 秒）都测了；更长的会话（30 分钟以上）、
  上下文反复压缩、会话恢复后的 RSS 曲线还没采。
- 模型走本机代理，网络延迟低于公网；真实环境下模型等待更久，CPU 占比会更低，
  RSS 结论不受影响。
- 未统计 MCP 子进程和 `bash` 派生的短命子进程，长会话数据里的子进程峰值只覆盖
  `go` 工具链。
