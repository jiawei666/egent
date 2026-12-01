---
name: egent-langfuse-debugging
description: Diagnose egent TUI or runtime failures by correlating the process log, local SQLite sessions, and Langfuse traces. Use when the user asks why a recent egent turn failed, hung, stopped early, called tools incorrectly, or says to check Langfuse for an egent problem.
---

# egent Langfuse 调试

目标是回答“这次为什么失败或表现异常”，并以进程日志、本地 SQLite 和
Langfuse observation 为证据。不要把 TUI 报错文本、模型自述或单一日志当成
完整根因。

## 先确认人类能提供什么

优先收集，但不要求用户一次性给全：

- 大致时间，例如“刚才”“几分钟前”
- `session_id`（TUI 底部模型旁）或 `turn_id`（TUI 按 `?` 可看到）
- 用户做了什么、期望什么、实际看到什么
- TUI 错误原文或截图
- 是否仍可复现
- 是否允许查看提示词、工具参数和工具结果全文

错误块也会同时显示 `session` 和失败的 `turn`。如果用户只说“刚才那个问题”，
直接查最近更新的会话，不要反复追问。
只有在多个会话时间接近、无法判断目标时才让用户选。

## 1. 定位环境和数据源

在 egent 仓库根目录执行。加载 `.env` 时不要输出文件内容或密钥值。

```sh
ROOT=$(git rev-parse --show-toplevel)
cd "$ROOT" || exit 1

if [ -f .env ]; then
  set -a
  . ./.env
  set +a
fi

DB=${EGENT_SQLITE_PATH:-./egent.db}
LOG=${EGENT_LOG_PATH:-./log/egent.log}
OBS_FIELDS='core,basic,time,io,metadata,model,usage,metrics,trace_context'

printf 'db=%s log=%s trace_enabled=%s\n' \
  "$DB" "$LOG" "${EGENT_TRACE_ENABLED:-unset}"
test -f "$DB" || echo 'SQLite 文件不存在'
test -f "$LOG" || echo '进程日志文件不存在'
```

不要把 `EGENT_TRACE_SECRET_KEY`、API key 或完整 `.env` 打印到回复中。

## 2. 先读进程日志

进程日志是排查的第一步。egent 使用 Go `slog` 文本格式，启动时创建
`./log/egent.log`，也可以通过 `EGENT_LOG_PATH` 修改。TUI 中按 `?` 能看到当前
进程实际使用的绝对路径。

先看最近一次运行的边界和错误，不要把整个日志倾倒进上下文：

```sh
tail -n 200 "$LOG"
```

```sh
rg -n 'egent (starting|stopped)|tui session|turn (starting|started|completed|failed|canceled)|step failed|context compaction|tool completed' "$LOG" \
  | tail -n 120
```

有 `session_id` 或 `turn_id` 时按标识过滤：

```sh
rg -n "level=ERROR|level=WARN" "$LOG" \
  | tail -n 120
rg -n "${SESSION_ID:?set SESSION_ID}" "$LOG" | tail -n 120
rg -n "${TURN_ID:?set TURN_ID}" "$LOG" | tail -n 120
```

重点判断：

- 是否有 `egent starting`，但没有对应的 `egent stopped`
- 是否有 `turn started`，但没有 `turn completed`、`turn failed` 或 `turn canceled`
- 最近的 `level=ERROR` 或 `level=WARN` 是什么，属于哪个 session/turn
- `tool completed` 是否带 `is_error=true`
- TUI 是否在日志显示 `tui session ended` 前退出
- 日志文件是否因 `EGENT_LOG_PATH`、工作目录或权限问题根本没有生成

只报告与当前问题相关的日志行，不输出 API key、环境变量全文或无关历史记录。
原始 `fmt.Print`、终端 TUI 绘制和 panic 的进程级 stderr 不会自动进入该文件；
如果文件完全没有启动记录，先检查路径和启动失败原因。

## 3. 定位会话和轮次

如果用户给了 `session_id`，直接使用。否则先查最近会话：

```sh
sqlite3 -header -column "$DB" "
  SELECT id, title, turn_count, created_at, updated_at
  FROM sessions
  ORDER BY updated_at DESC
  LIMIT 10;
"
```

选定会话后查轮次：

```sh
SESSION_ID='session_xxx'

sqlite3 -header -column "$DB" "
  SELECT
    turn_id,
    turn_sequence,
    COUNT(*) AS messages,
    MIN(created_at) AS started_at,
    MAX(created_at) AS finished_at
  FROM messages
  WHERE session_id = '$SESSION_ID' AND turn_id <> ''
  GROUP BY turn_id, turn_sequence
  ORDER BY turn_sequence DESC;
"
```

如果用户给了 `turn_id` 但没有 `session_id`：

```sh
sqlite3 -header -column "$DB" "
  SELECT DISTINCT session_id
  FROM messages
  WHERE turn_id = 'turn_xxx';
"
```

## 4. 查询 Langfuse

当前 egent 面向 Langfuse v4 `events_only` 模式：

- 不要使用 `/api/public/traces`，该接口在 v4 `events_only` 下返回 404
- 使用 `/api/public/v2/observations`
- 必须请求 `fields=core,basic,time,io,metadata,model,usage,metrics,trace_context`
- 按 `sessionId` 或 `traceId` 查询

从 OTLP endpoint 推导 Langfuse 根地址：

```sh
LF_BASE=$(printf '%s' "${EGENT_TRACE_OTLP_ENDPOINT:-}" \
  | sed -E 's#/api/public/otel(/v1/traces)?/?$##')

curl -fsS --max-time 5 "$LF_BASE/api/public/health"
```

按会话查询，结果先写入 `/tmp`：

```sh
OBS="/tmp/egent-langfuse-${SESSION_ID}.json"

curl -fsS -u "$EGENT_TRACE_PUBLIC_KEY:$EGENT_TRACE_SECRET_KEY" --get \
  --data-urlencode "sessionId=$SESSION_ID" \
  --data-urlencode "fields=$OBS_FIELDS" \
  --data-urlencode 'limit=1000' \
  "$LF_BASE/api/public/v2/observations" \
  -o "$OBS"
```

若响应 `meta.cursor` 非空，使用该值作为 `cursor` 继续请求，并合并
`data`。不要假定一次查询覆盖所有历史 observation。

如果用户直接给了 32 位 trace ID，可以按 `traceId` 查询：

```sh
curl -fsS -u "$EGENT_TRACE_PUBLIC_KEY:$EGENT_TRACE_SECRET_KEY" --get \
  --data-urlencode "traceId=$TRACE_ID" \
  --data-urlencode "fields=$OBS_FIELDS" \
  --data-urlencode 'limit=1000' \
  "$LF_BASE/api/public/v2/observations" \
  -o "$OBS"
```

## 5. 把本地轮次和 trace 对上

优先用 Langfuse metadata 里的稳定字段：

- `metadata.egent_root_session_id`
- `metadata.egent_root_turn_id`
- `metadata.egent_root_turn_sequence`
- `metadata.egent_root_agent_type`、`metadata.egent_agent_type`
- observation 级的 `metadata.egent_session_id`、`metadata.egent_turn_id`

找轮次对应 trace：

```sh
TURN_ID='turn_xxx'

jq -r --arg turn "$TURN_ID" '
  [.data[]
   | select(.metadata.egent_root_turn_id == $turn
            or .metadata.egent_turn_id == $turn)]
  | group_by(.traceId)
  | .[]
  | .[0].traceId
' "$OBS"
```

展开一条 trace 的时间顺序：

```sh
TRACE_ID='trace_hex'

jq -r --arg trace "$TRACE_ID" '
  [.data[] | select(.traceId == $trace)]
  | sort_by(.startTime)
  | .[]
  | [
      .type,
      .name,
      .level,
      (.latency // ""),
      (.statusMessage // ""),
      (.metadata.egent_step_index // "")
    ]
  | @tsv
' "$OBS"
```

## 6. 必须检查的证据

### 本地 SQLite

读取目标轮次的原始消息：

```sh
sqlite3 -line "$DB" "
  SELECT
    sequence,
    role,
    step_seq,
    turn_id,
    substr(parts, 1, 4000) AS parts,
    created_at
  FROM messages
  WHERE session_id = '$SESSION_ID' AND turn_id = '$TURN_ID'
  ORDER BY sequence;
"
```

重点检查：

- 最后一条用户输入是否真的持久化
- assistant 是否产生 `tool_call`
- `tool_call.call_id` 是否有对应 `tool_result`
- 工具结果 `is_error` 是否为 true
- 是否有轮次开始但缺少最终 assistant 消息
- 是否有 `context_compactions` 记录影响模型可见历史

### 进程日志

和 SQLite/Langfuse 对照时重点检查：

- `turn started` 和终态日志之间的时间差
- `step failed` 的错误原文
- `tool completed` 的 `tool`、`call_id` 和 `is_error`
- 上下文压缩成功或失败
- 进程是否在轮次中结束，或日志最后一行是否停在模型/工具调用之前

### Langfuse

重点检查：

- 根 `AGENT` observation 是否 `level=ERROR`
- `statusMessage` 是否包含真实失败原因
- `CHAIN` 步骤是否缺少结束时间
- `GENERATION` 的 `stop_reason`、token、TTFT、输入消息数
- `stop_reason=max_tokens` 是否导致回答截断
- `TOOL` 的 `output.is_error`
- 同一条 trace 是否缺少根 observation
- 同名同参数工具是否重复调用多次
- 本地有轮次但 Langfuse 没有对应 trace

快速列出错误 observation：

```sh
jq -r '
  .data[]
  | select(.level == "ERROR" or (.statusMessage // "") != "")
  | [.traceId, .type, .name, (.statusMessage // "")] | @tsv
' "$OBS"
```

快速列出模型停止原因和 token：

```sh
jq -r '
  .data[]
  | select(.type == "GENERATION")
  | [
      .traceId,
      .name,
      (.model // ""),
      ((.output // "") | fromjson? | .stop_reason // ""),
      (.totalUsage // 0),
      (.latency // 0)
    ]
  | @tsv
' "$OBS"
```

## 7. 如何判断

| 现象 | 优先判断 |
| --- | --- |
| Langfuse 有 ERROR，statusMessage 明确 | 以该错误为根因，回查对应 step 和本地消息 |
| 日志有 `turn started`，没有终态 | 轮次仍在运行或进程已退出；继续查最后事件、工具和进程状态 |
| 日志有 `step failed` | 先读该行的 `error`，再查对应 step 的 Langfuse observation 和本地消息 |
| 日志有 `tool completed is_error=true` | 检查工具参数和返回，再判断模型是否正确处理失败 |
| 本地有轮次，Langfuse 无 trace | 检查采样、导出刷新、进程是否异常退出、Langfuse 是否可用 |
| 本地只有 tool_call，没有 tool_result | 工具执行期间中断、进程退出或持久化失败 |
| 根 observation 没有结束时间 | 轮次仍在运行、崩溃或最后一批 span 未 flush |
| generation `stop_reason=max_tokens` | 输出上限导致截断，检查输入上下文和 `EGENT_LLM_MAX_TOKENS` |
| 工具结果 `is_error=true` | 先看工具实际返回，再判断模型是否错误使用结果 |
| 同名同参数工具反复调用 | 可能存在工具循环、结果为空或模型没有使用结果 |
| 所有 input/output 为空 | `EGENT_TRACE_CAPTURE_CONTENT=false` 或只采集了指标 |
| 只有耗时很长，没有错误 | 分段看 generation、tool 和链路过长，不要直接归因模型 |

## 8. 输出给用户

结论要区分“已证实”和“推测”。使用以下结构：

```text
结论：
一句话说明最可能的失败点和依据。

证据：
- 进程日志中的时间、级别、msg、session_id、turn_id
- session / turn / trace
- 本地消息或工具结果
- Langfuse observation 的 type、name、statusMessage、耗时

原因：
按执行顺序说明模型、工具、持久化或上下文发生了什么。

修复建议：
只给和证据直接相关的修改。

未确认：
列出 Langfuse 未采集、本地缺失或无法复现的部分。
```

如果证据不足，明确说“目前无法确认”，并指出缺的是哪一项，不要编造根因。

## 边界和禁止事项

- 查询数据库必须只读，不执行 `INSERT`、`UPDATE`、`DELETE`、迁移或 vacuums
- 读取日志必须只读，不修改、截断或轮转正在使用的日志文件
- 不修改 `.env`，不输出密钥，不把完整 `.env` 放进上下文
- 不把完整 prompt、工具结果和用户代码无差别倾倒给用户；先摘要，必要时再看片段
- 不把 Langfuse UI 上看到的现象直接当成根因，必须结合 observation 和本地消息
- 不把“没有 ERROR”等同于“行为正确”，还要检查耗时、token、重复工具和缺少结果
- 轮次仍在运行时，Langfuse 可能尚未刷新最后一批 span；先确认进程状态和结束时间
