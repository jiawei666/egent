# Langfuse 链路追踪

egent 通过 OpenTelemetry OTLP/HTTP 把 Agent 轮次发送给 Langfuse。Langfuse
作为独立服务运行，不共享 egent 的 SQLite，也不参与 Agent 执行。

## 数据模型

```text
Langfuse Session = 根 egent Session
└── Trace = 一次顶层 Turn
    └── agent: main
        ├── chain: step 1
        │   ├── generation: llm
        │   └── tool: echo
        └── chain: step 2
            └── generation: llm
```

- `agent` 记录一轮 Turn 的输入、最终输出、耗时和错误。
- `chain` 记录一个 ReAct Step，并包住该步骤的模型调用和工具调用。
- `generation` 记录实际发送给模型的 messages、tools、max_tokens、模型响应、
  耗时、TTFT 和 token 用量。
- `tool` 记录工具参数、结果和错误状态。
- 子 Agent 使用独立的 Langfuse Session 和 Trace，根身份是子会话本身；
  父 Session ID 和父 Turn ID 写入 trace metadata，子会话 ID 和父 Turn ID
  同时写入 observation metadata，便于从子链路回溯父链路。

`generation.input` 使用 Langfuse Playground 可识别的 ChatML 兼容结构：稳定
系统指令作为首条 `system` 消息，运行时上下文作为随后的 `user` 消息，正文写入
`content`，工具调用写入 `tool_calls`，工具结果使用独立的 `tool` 消息和
`tool_call_id`，工具定义使用 `parameters`。因此可以从具体 `generation`
通过 `Add to Playground` 导入完整请求。

## 启动 Langfuse

本地验收推荐使用官方 Docker Compose。它需要 Docker、约 4 核 CPU、16 GiB
内存和 100 GiB 磁盘，不适合作为生产高可用部署。

```sh
git clone https://github.com/langfuse/langfuse.git
cd langfuse
```

按官方文档创建 `.env` 中的随机 secret，然后启动：

```sh
docker compose up -d
```

等待健康检查：

```sh
curl -sf http://localhost:3377/api/public/health
```

打开 `http://localhost:3377`，注册第一个用户，创建组织和项目，再在项目设置
中创建 public key 和 secret key。

生产环境应使用 Kubernetes Helm、AWS、Azure 或 GCP 部署，不要把 Compose
部署当作高可用方案。

## 配置 egent

在 `.env` 中设置：

```text
EGENT_TRACE_ENABLED=true
EGENT_TRACE_OTLP_ENDPOINT=http://localhost:3377/api/public/otel
EGENT_TRACE_PUBLIC_KEY=pk-lf-...
EGENT_TRACE_SECRET_KEY=sk-lf-...
EGENT_TRACE_SERVICE_NAME=egent
EGENT_TRACE_CAPTURE_CONTENT=true
EGENT_TRACE_SAMPLE_RATE=1
```

`EGENT_TRACE_CAPTURE_CONTENT=false` 时仍会上报 Agent、Step、Generation 和
Tool 的层级、耗时、模型名、TTFT 和 token 用量，但不会写入提示词、模型输出
或工具内容。

## 发送验收 Trace

仓库提供了不依赖真实大模型的 smoke 命令：

```sh
go run ./cmd/trace-smoke
```

命令会生成一个两步骤 Agent 轮次，其中第一步调用 `echo` 工具，然后把完整
trace 刷入 Langfuse。成功后终端输出：

```text
trace sent: session=smoke-session turn=smoke-turn
```

在 Langfuse 的 Sessions 中打开 `smoke-session`，应能看到：

```text
agent main
├── step 1
│   ├── generation llm
│   └── tool echo
└── step 2
    └── generation llm
```

也可以直接查询 Langfuse v2 observation API。`metrics` 和 `time` 字段组必须
显式请求，否则耗时和 TTFT 即使已经入库也会显示为空：

```sh
curl -sS -u "$EGENT_TRACE_PUBLIC_KEY:$EGENT_TRACE_SECRET_KEY" \
  "http://localhost:3377/api/public/v2/observations?sessionId=smoke-session&fields=core,basic,time,io,metadata,model,usage,metrics,trace_context&limit=1000"
```

## 接入应用装配

当前根 `main.go` 仍为空，尚未接入完整应用装配。入口完成时按以下方式创建
Provider，并把中间件注册到 Agent：

```go
provider, err := observability.New(ctx, observability.Config{
    Endpoint:       cfg.Observability.Endpoint,
    PublicKey:      cfg.Observability.PublicKey,
    SecretKey:      cfg.Observability.SecretKey,
    ServiceName:    cfg.Observability.ServiceName,
    CaptureContent: cfg.Observability.CaptureContent,
    SampleRatio:    cfg.Observability.SampleRate,
})
if err != nil {
    return err
}
defer func() {
    shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    _ = provider.Shutdown(shutdownCtx)
}()

middlewares := []agent.Middleware{provider.Middleware()}
```

上下文压缩摘要器不经过 ReAct 的主模型中间件。需要显式包装它的模型，再传给
Agent，并为摘要调用指定可区分的 span 名称：

```go
summarizer := contextmgr.NewLLMSummarizer(
    provider.WrapLLM(baseModel, "generation compaction"),
    cfg.LLM.Model,
)

config := agent.ReActConfig{
    Model:       baseModel,
    Summarizer:  summarizer,
    Middlewares: []agent.Middleware{provider.Middleware()},
    // 其余装配字段...
}
```

`baseModel` 是主模型，只能由 `provider.Middleware()` 记录；不要再次传给
`WrapLLM`，否则同一次模型请求会出现重复 generation。`WrapLLM` 只用于摘要器
这类不经过 ReAct 模型中间件的旁路调用。`WrapLLM` 的第二个参数是外部指定的
span 名称；为空时使用默认名称 `generation llm`。

上报使用异步批处理；Langfuse 不可用不会阻断 Agent 轮次。进程退出前必须调用
`Shutdown`，否则短生命周期进程可能丢失最后一批 span。

## 隔离与隐私

- Langfuse 使用独立进程、数据库、对象存储和 Redis，与 egent 没有存储耦合。
- egent 只向 OTLP endpoint 发送 trace，不把 Langfuse 凭据用于其他服务。
- 开启内容采集后，提示词、工具参数、工具结果和模型输出会复制到 Langfuse。
- 本地 Langfuse 只监听本机时，数据仍离开 egent 进程，但留在本机。
- 生产环境应限制 Langfuse 网络入口、启用 TLS、设置数据保留策略，并在采集前
  处理密钥、个人信息和工具结果中的敏感内容。

## 已知边界

- 当前只支持 OTLP/HTTP，不支持 OTLP/gRPC。
- 子 Agent 使用独立 Trace 和 Session，父子关系通过 trace metadata 记录，
  在 Langfuse 中表现为两条可分别查询的链路。异步子 Agent 可能晚于父 span
  结束，需要在 Langfuse 的 Sessions 视图中分别验收两条链路。
- trace 与 observation metadata 使用 `egent_root_agent_type` 和
  `egent_agent_type` 标记 `main` / `sub`；不再写入 Agent 实例名称。恢复子会话
  后，后续 trace 也应保持为 `sub`。
- Langfuse 不展示 OTel span links；父子关系依赖同一 Trace 内的 span 层级。
- 非流式模型调用没有增量事件，因此无法计算 TTFT，但总耗时仍由 span 时长
  记录。

官方参考：

- <https://langfuse.com/self-hosting/deployment/docker-compose>
- <https://langfuse.com/integrations/native/opentelemetry>
