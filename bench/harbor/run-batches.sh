#!/usr/bin/env bash
# 分批跑 Terminal-Bench：每批结束后删除该批的任务镜像，控制磁盘占用。
#
# 为什么分批：89 题各有一个 0.1–1GB 的预构建镜像，全部留在本机要几十 GB，
# 而 harbor 不会自动回收。分批跑保证「同一时刻只有一批镜像」，同时每批一个
# job 目录，中断只损失当前批，进度是持久的。
#
# 用法：
#   bench/harbor/run-batches.sh <任务清单文件> [每批题数]
#   清单文件每行一个题名（不带 -i）。
set -uo pipefail

# pull_with_retry 拉取单题镜像，最多尝试 3 次；已有镜像直接跳过。
pull_with_retry() {
	local name="$1"
	local image="alexgshaw/${name}:20251031"
	local attempt
	for attempt in 1 2; do
		if docker image inspect "$image" >/dev/null 2>&1; then
			return 0
		fi
		# 单次拉取 5 分钟上限：卡住的拉取要尽快放弃并重试，而不是无限等待。
		if perl -e 'alarm shift; exec @ARGV' 300 docker pull -q "$image" >/dev/null 2>&1; then
			echo "  pulled $image"
			return 0
		fi
		sleep 5
	done
	echo "预拉失败: $image" >&2
}

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# 单实例锁：看门狗会重启本脚本，多个实例并行预拉会互相抢带宽、同时开多个 job。
LOCK_DIR="$ROOT/bench/harbor/.run.lock"
if ! mkdir "$LOCK_DIR" 2>/dev/null; then
	echo "已有批次脚本在运行（$LOCK_DIR 存在），本次退出"
	exit 0
fi
trap 'rmdir "$LOCK_DIR" 2>/dev/null' EXIT INT TERM
LIST="${1:?需要任务清单文件}"
BATCH="${2:-15}"
MODEL="${EGENT_BENCH_MODEL:-workbuddy/deepseek-v4.1-flash}"
# 预拉开关：默认开启但并发限制为 2。实测单镜像串行 ~60-90 秒，3-4 路并发会互相
# 抢带宽一起卡死；并发 2 既能加速又不会把自己拖垮。
PRE_PULL="${PRE_PULL:-0}"

TASKS=()
while IFS= read -r line; do
	[[ -z "${line//[[:space:]]/}" ]] && continue
	TASKS+=("$line")
done < "$LIST"
DONE_FILE="${DONE_FILE:-bench/done-tasks.txt}"
DONE_TASKS=()
if [[ -f "$DONE_FILE" ]]; then
	while IFS=$'\t' read -r name _rest; do
		[[ -n "$name" ]] && DONE_TASKS+=("$name")
	done < "$DONE_FILE"
fi
if ((${#DONE_TASKS[@]} > 0)); then
	echo "已完成 ${#DONE_TASKS[@]} 题，跳过它们续跑"
	pending=()
	for name in "${TASKS[@]}"; do
		skip=0
		for d in "${DONE_TASKS[@]}"; do
			[[ "$d" == "$name" ]] && skip=1 && break
		done
		((skip == 0)) && pending+=("$name")
	done
	TASKS=("${pending[@]}")
fi

total="${#TASKS[@]}"
echo "共 ${total} 题，每批 ${BATCH} 题，模型 ${MODEL}"

index=0
batch_no=0
while ((index < total)); do
	batch_no=$((batch_no + 1))
	names=("${TASKS[@]:index:BATCH}")
	index=$((index + BATCH))

	args=()
	for name in "${names[@]}"; do
		args+=(-i "$name")
	done

	echo "=== 第 ${batch_no} 批：${#names[@]} 题 ==="
	printf '  %s\n' "${names[@]}"

	# 预拉镜像（默认关闭）：镜像层下载很慢时，预拉会把整批卡在最慢的那个镜像上。
	# 关掉后 harbor 按 trial 自行拉取，环境超时已放宽到 100 分钟，4 个 trial 并行推进。
	if [[ "${PRE_PULL:-0}" == "1" ]]; then
		echo "--- 预拉 ${#names[@]} 个镜像 ---"
		running=0
		for name in "${names[@]}"; do
			pull_with_retry "$name" &
			running=$((running + 1))
			if ((running >= ${PRE_PULL_CONCURRENCY:-2})); then
				wait
				running=0
			fi
		done
		wait
	fi

	(
		cd "$ROOT" || exit 1
		PYTHONPATH="$ROOT" harbor run -d 'terminal-bench@2.0' "${args[@]}" \
			-a 'bench.harbor.egent_agent:EgentAgent' \
			-m "$MODEL" \
			-n "${EGENT_BENCH_CONCURRENCY:-2}" \
			--jobs-dir bench/jobs \
			--environment-build-timeout-multiplier 20 \
			--agent-timeout-multiplier 2 \
			--verifier-timeout-multiplier 2 \
			< /dev/null
	) 2>&1 | tee -a "bench/batch-${batch_no}.log"
	echo "=== 第 ${batch_no} 批结束：记录结果 + 回收镜像 ==="
	job="$(ls -td bench/jobs/*/ 2>/dev/null | head -1)"
	if [[ -n "$job" ]]; then
		python3 - "$job" >>"$DONE_FILE" <<'PYEOF'
import json, sys
from pathlib import Path

job = Path(sys.argv[1])
for trial in sorted(job.glob('*/result.json')):
    try:
        r = json.loads(trial.read_text())
    except Exception:
        continue
    name = r.get('task_name') or trial.parent.name.split('__')[0]
    reward = ((r.get('verifier_result') or {}).get('rewards') or {}).get('reward')
    exc = (r.get('exception_info') or {}).get('exception_type') or ''
    print(f"{name}\t{reward}\t{exc}")
PYEOF
	fi

	# 镜像来自 OBS 离线包（不可再拉），默认保留；需要腾空间时显式设 KEEP_IMAGES=0。
	if [[ "${KEEP_IMAGES:-1}" == "0" ]]; then
		for name in "${names[@]}"; do
			docker image rm -f "alexgshaw/${name}:20251031" >/dev/null 2>&1
		done
	fi
done

echo "全部 ${batch_no} 批结束"
