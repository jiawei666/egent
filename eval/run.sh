#!/usr/bin/env bash
# egent 评测入口：为每道题复制一份干净工作区，跑一次无头轮次，再用 check.sh 判定。
#
# 设计目标只有三条：隔离、可重复、能定位失败。它不追求复刻公开榜单的 harness，
# 而是让「改一处提示词或工具后，能力有没有变差」这件事有个可比的信号。
set -uo pipefail

EVAL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$EVAL_DIR/.." && pwd)"
TASKS_DIR="$EVAL_DIR/tasks"
RUNS_DIR="${EGENT_EVAL_RUNS:-$EVAL_DIR/.runs}"

# 默认值
BIN=""
TIMEOUT=900
REPEAT=1
OUT=""
CLEAN=0
TASKS=()

usage() {
	cat <<'EOF'
用法: eval/run.sh [选项]

  --task <name>     只跑指定题目，可重复给出；默认跑 tasks/ 下全部题目
  --bin <path>      指定已构建的 egent 二进制；默认按当前源码构建到 .runs/bin/egent
  --timeout <sec>   单题单次运行的墙钟上限，默认 900
  --repeat <n>      每题重复运行次数，默认 1；多次运行用来观察波动
  --out <path>      结果 JSONL 路径，默认 .runs/results/<时间戳>.jsonl
  --clean           跑完后删除本轮的工作区和日志，只保留结果文件
  -h, --help        显示本帮助

环境变量:
  EGENT_LLM_PROVIDER / EGENT_LLM_MODEL / EGENT_LLM_BASE_URL / EGENT_LLM_API_KEY
      模型凭据与模型名。未从环境变量取到凭据时，回退读取 ~/.egent/config.json。
      评测在隔离环境里运行，不读取 ~/.egent/config.json 里的其它配置。
  EGENT_EVAL_RUNS   覆盖工作区根目录（默认 eval/.runs）。

输出:
  每题一次运行写一条 JSONL 记录：task / repeat / status / agent_exit / check_exit
  / duration_sec / session / run_dir。status 取值 pass / fail / error / timeout。
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--task)
		TASKS+=("$2")
		shift 2
		;;
	--bin)
		BIN="$2"
		shift 2
		;;
	--timeout)
		TIMEOUT="$2"
		shift 2
		;;
	--repeat)
		REPEAT="$2"
		shift 2
		;;
	--out)
		OUT="$2"
		shift 2
		;;
	--clean)
		CLEAN=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "未知参数: $1" >&2
		usage >&2
		exit 2
		;;
	esac
done

# 校验并补齐凭据：进程环境变量优先，其次读用户配置里的 llm 段。
# 评测用独立 .env 装配，所以凭据必须显式落到 .env 里。
load_credentials() {
	local value
	if [[ -z "${EGENT_LLM_API_KEY:-}" ]] && command -v python3 >/dev/null 2>&1; then
		local parsed
		parsed="$(python3 - "$HOME/.egent/config.json" <<'PY'
import json, sys
try:
    llm = json.load(open(sys.argv[1])).get("llm", {})
except Exception:
    sys.exit(0)
for key, name in (("provider", "PROVIDER"), ("model", "MODEL"),
                  ("base_url", "BASE_URL"), ("api_key", "API_KEY")):
    value = llm.get(key)
    if value:
        print(f"{name}={value}")
PY
)"
		while IFS='=' read -r key value; do
			[[ -z "$key" ]] && continue
			local target="EGENT_LLM_$key"
			if [[ -z "${!target:-}" ]]; then
				printf -v "$target" '%s' "$value"
				export "$target"
			fi
		done <<<"$parsed"
		if [[ -n "${EGENT_LLM_API_KEY:-}" ]]; then
			echo "提示: 未从环境变量取到 EGENT_LLM_API_KEY，已回退到 ~/.egent/config.json" >&2
		fi
	fi
	export EGENT_LLM_PROVIDER="${EGENT_LLM_PROVIDER:-openai}"
}

# 解析要运行的题目列表。
collect_tasks() {
	if [[ ${#TASKS[@]} -gt 0 ]]; then
		return
	fi
	local path name
	for path in "$TASKS_DIR"/*/; do
		[[ -d "$path" ]] || continue
		name="$(basename "$path")"
		TASKS+=("$name")
	done
}

# 按当前源码构建被测二进制，源码比二进制新时重新构建。
resolve_bin() {
	if [[ -n "$BIN" ]]; then
		[[ -x "$BIN" ]] || {
			echo "错误: $BIN 不可执行" >&2
			exit 1
		}
		return
	fi
	BIN="$RUNS_DIR/bin/egent"
	if [[ -x "$BIN" ]] && [[ -z "$(find "$REPO_DIR" -name '*.go' -newer "$BIN" -print -quit 2>/dev/null)" ]]; then
		return
	fi
	mkdir -p "$RUNS_DIR/bin"
	echo "构建被测二进制: $BIN" >&2
	(cd "$REPO_DIR" && go build -o "$BIN" .) || {
		echo "错误: 构建失败" >&2
		exit 1
	}
}

# 写入本次运行使用的 .env。任务目录里的 env 文件放在最后，可覆盖单题配置。
write_env() {
	local file="$1" work="$2" task_dir="$3"
	local name value
	{
		for name in \
			EGENT_LLM_PROVIDER EGENT_LLM_MODEL EGENT_LLM_SUBAGENT_MODEL \
			EGENT_LLM_BASE_URL EGENT_LLM_API_KEY EGENT_TIMEZONE \
			EGENT_AGENT_STEP_BUDGET_WARNINGS EGENT_CONTEXT_TRIGGER_RATIO \
			EGENT_CONTEXT_RETAIN_RATIO EGENT_CONTEXT_SUMMARY_MAX_TOKENS \
			EGENT_TOOL_RESULT_MAX_BYTES EGENT_TRACE_ENABLED \
			EGENT_TRACE_OTLP_ENDPOINT EGENT_TRACE_PUBLIC_KEY \
			EGENT_TRACE_SECRET_KEY EGENT_TRACE_SAMPLE_RATE; do
			value="${!name:-}"
			[[ -n "$value" ]] && printf '%s=%s\n' "$name" "$value"
		done
		printf 'EGENT_SQLITE_PATH=./egent.db\n'
		printf 'EGENT_LOG_PATH=./egent.log\n'
		printf 'EGENT_MCP_CONFIG=\n'
		printf 'EGENT_TRACE_SERVICE_NAME=egent-eval\n'
		printf 'EGENT_WORKDIR=%s\n' "$work"
		if [[ -f "$task_dir/env" ]]; then
			cat "$task_dir/env"
		fi
	} >"$file"
}

# 把值转义成 JSON 字符串内容。
json_escape() {
	printf '%s' "$1" | tr -d '\n' | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

# 从标准错误里取出终态摘要中的会话标识。
session_id() {
	grep -o 'session [^ ]* turn' "$1" 2>/dev/null | tail -n 1 | cut -d' ' -f2
}

# 运行一道题的一次尝试。
run_once() {
	local task="$1" repeat="$2" run_dir="$3"
	local task_dir="$TASKS_DIR/$task"
	local work="$run_dir/work"
	local state="$run_dir/state"
	local home="$run_dir/home"
	local out_file="$run_dir/agent.out"
	local err_file="$run_dir/agent.err"
	local check_log="$run_dir/check.log"
	local started finished duration agent_exit check_exit status session

	mkdir -p "$work" "$state" "$home"
	if [[ -d "$task_dir/work" ]]; then
		cp -R "$task_dir/work/." "$work/"
	fi
	cat "$task_dir/task.md" >"$run_dir/prompt.md"
	write_env "$state/.env" "$work" "$task_dir"

	started="$(date +%s)"
	# 用 env -i 清空父进程环境：配置只来自 state/.env，HOME 指向空目录，
	# 于是本机 skills 和用户配置都不会混进这次评测。
	(
		cd "$state" || exit 1
		env -i \
			PATH="$PATH" \
			HOME="$home" \
			TERM=dumb \
			LANG="${LANG:-en_US.UTF-8}" \
			"${_AGENT_CMD[@]}" -p -v - <"$run_dir/prompt.md" \
			>"$out_file" 2>"$err_file"
	)
	agent_exit=$?
	finished="$(date +%s)"
	duration=$((finished - started))

	session="$(session_id "$err_file")"
	check_exit="null"
	if [[ "$agent_exit" -eq 142 || "$agent_exit" -eq 124 ]]; then
		status="timeout"
	elif [[ "$agent_exit" -ne 0 ]]; then
		status="error"
	else
		# 判定脚本可能把权威测试覆盖进工作区（例如 multifile-refactor），
		# 覆盖前先留一份 Agent 原样产出的快照，供事后打分和复核。
		cp -R "$work" "$run_dir/work.before-check"
		EVAL_TASK_DIR="$task_dir" EVAL_WORK_DIR="$work" \
			bash "$task_dir/check.sh" >"$check_log" 2>&1
		check_exit=$?
		if [[ "$check_exit" -eq 0 ]]; then
			status="pass"
		else
			status="fail"
		fi
	fi

	printf '{"task":"%s","repeat":%d,"status":"%s","agent_exit":%d,"check_exit":%s,"duration_sec":%d,"session":"%s","run_dir":"%s"}\n' \
		"$(json_escape "$task")" "$repeat" "$status" "$agent_exit" "$check_exit" \
		"$duration" "$(json_escape "$session")" "$(json_escape "$run_dir")" >>"$OUT"

	printf '%-26s %-2s %-8s %6ss\n' "$task" "$repeat" "$status" "$duration"
}

# 主流程
load_credentials
if [[ -z "${EGENT_LLM_API_KEY:-}" ]]; then
	cat >&2 <<'EOF'
错误: 没有模型凭据。

评测在独立工作区里运行，只读 .env，不读 ~/.egent/config.json，所以请先导出：
  export EGENT_LLM_PROVIDER=openai
  export EGENT_LLM_API_KEY=...
  export EGENT_LLM_BASE_URL=...   # 可选
  export EGENT_LLM_MODEL=...      # 建议固定，保证多次运行可比
EOF
	exit 1
fi

collect_tasks
if [[ ${#TASKS[@]} -eq 0 ]]; then
	echo "错误: $TASKS_DIR 下没有题目" >&2
	exit 1
fi

resolve_bin

# perl 的 alarm 在 exec 后仍然生效，因此能跨 macOS/Linux 杀掉超时进程。
if command -v perl >/dev/null 2>&1; then
	_AGENT_CMD=(perl -e 'alarm shift; exec @ARGV' "$TIMEOUT" "$BIN")
else
	echo "警告: 未找到 perl，无法限制单题墙钟时间" >&2
	_AGENT_CMD=("$BIN")
fi

stamp="$(date +%Y%m%d-%H%M%S)"
RUN_ROOT="$RUNS_DIR/$stamp"
mkdir -p "$RUN_ROOT"
if [[ -z "$OUT" ]]; then
	OUT="$RUNS_DIR/results/$stamp.jsonl"
fi
mkdir -p "$(dirname "$OUT")"
: >"$OUT"

echo "被测二进制: $BIN"
echo "模型: ${EGENT_LLM_MODEL:-（自动选择）}"
echo "题目数: ${#TASKS[@]}，每题 ${REPEAT} 次，单次超时 ${TIMEOUT}s"

total=0
passed=0
for task in "${TASKS[@]}"; do
	if [[ ! -f "$TASKS_DIR/$task/task.md" || ! -f "$TASKS_DIR/$task/check.sh" ]]; then
		echo "跳过 $task: 缺少 task.md 或 check.sh" >&2
		continue
	fi
	for ((repeat = 1; repeat <= REPEAT; repeat++)); do
		run_dir="$RUN_ROOT/$task/$repeat"
		mkdir -p "$run_dir"
		run_once "$task" "$repeat" "$run_dir"
		total=$((total + 1))
		if [[ "$(tail -n 1 "$OUT")" == *'"status":"pass"'* ]]; then
			passed=$((passed + 1))
		fi
	done
done

echo
if [[ "$total" -gt 0 ]]; then
	awk -v pass="$passed" -v total="$total" 'BEGIN { printf "pass@1: %d/%d (%.0f%%)\n", pass, total, pass * 100 / total }'
fi
echo "结果: $OUT"
echo "工作区: $RUN_ROOT"

if [[ "$CLEAN" -eq 1 ]]; then
	rm -rf "$RUN_ROOT"
	echo "已删除工作区"
fi

if [[ "$passed" -ne "$total" ]]; then
	exit 1
fi
