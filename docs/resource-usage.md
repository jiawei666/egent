# 资源占用实测

记录一次真实多进程对话的内存与 CPU 实测结果，供评估「同时开 N 个 egent 跑长任务」
的成本。测量脚本见 `scripts/resource-probe.sh`，无头入口见 `ui/headless`。

## 测量方法

- 入口：`go test -c -o /tmp/egent-headless.test ./ui/headless`，用 `-test.run '^TestRun$'`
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
go test -c -o /tmp/egent-headless.test ./ui/headless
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

## 未覆盖的边界

- 只测了单轮次任务（50–70 秒）。多轮、上下文反复压缩、长时间会话的 RSS 曲线
  还没采，必要时把任务改成循环再采 10 分钟。
- 模型走本机代理，网络延迟低于公网；真实环境下模型等待更久，CPU 占比会更低，
  RSS 结论不受影响。
- 未统计 MCP 子进程（`-c` 可一并计入）和 `bash` 工具派生的短命子进程。
