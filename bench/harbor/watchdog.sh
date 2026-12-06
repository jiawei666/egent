#!/usr/bin/env bash
# 评测看门狗：定时抽查批次进度，进程死掉就重启，疑似卡死就告警。
#
# 为什么需要：harbor 拉镜像时不打日志、不起子进程，看起来和"卡死"完全一样；
# 而批次脚本一旦被信号带走，剩下的题就永远不会开始。这里每 3 分钟记一行状态，
# 出现下面两种情况就处理：
#   - 批次脚本不存在、但日志里没有结束标记 → 视为中断，自动重启（有次数上限）
#   - 有 trial 在跑却长时间完成为 0、也没有任何评测容器 → 记录 STALL 告警
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT" || exit 1

INTERVAL="${INTERVAL:-180}"
STATE="${STATE:-bench/watchdog.state}"
LOG="${LOG:-bench/watchdog.log}"
LIST="${LIST:-bench/harbor/all-tasks.txt}"
BATCH_SIZE="${BATCH_SIZE:-15}"
MAX_RESTARTS="${MAX_RESTARTS:-3}"

touch "$STATE" "$LOG" 2>/dev/null

log() {
	printf '%s %s\n' "$(date '+%m-%d %H:%M:%S')" "$*" >>"$LOG"
}

state_get() {
	sed -n "s/^$1=//p" "$STATE" 2>/dev/null | tail -1
}

state_set() {
	local key="$1" value="$2"
	if grep -q "^${key}=" "$STATE" 2>/dev/null; then
		sed -i '' "s|^${key}=.*|${key}=${value}|" "$STATE"
	else
		printf '%s=%s\n' "$key" "$value" >>"$STATE"
	fi
}

launch_batch() {
	# setsid 让批次脱离当前会话，工具调用被中断时不会连带杀掉它。
	perl -MPOSIX -e 'setsid(); exec @ARGV' \
		bash bench/harbor/run-batches.sh "$LIST" "$BATCH_SIZE" \
		>>bench/batches.log 2>&1 &
	log "launched batch runner pid=$!"
}

while true; do
	# macOS 的 pgrep 没有 -c，用 wc -l 计数。
	running="$(pgrep -f 'run-batches\.sh' 2>/dev/null | wc -l | tr -d ' ')"
	running="${running:-0}"
	finished="$(grep -c '全部 .* 批结束' bench/batches.log 2>/dev/null || true)"
	finished="${finished:-0}"
	job="$(ls -td bench/jobs/*/ 2>/dev/null | head -1)"
	stats="$(python3 - "$job" <<'PY' 2>/dev/null
import json, sys
from pathlib import Path
job = Path(sys.argv[1]) if len(sys.argv) > 1 and sys.argv[1] else None
if not job or not (job / 'result.json').exists():
    print('0 0 0 0'); raise SystemExit
s = json.loads((job / 'result.json').read_text())['stats']
print(s['n_completed_trials'], s['n_running_trials'], s['n_errored_trials'], s['n_total_trials'])
PY
)"
	set -- ${stats:-0 0 0 0}
	done_n="${1:-0}" run_n="${2:-0}" err_n="${3:-0}" total_n="${4:-0}"
	containers="$(docker ps --format '{{.Names}}' 2>/dev/null | grep -c '__env-main' || true)"
	containers="${containers:-0}"
	free="$(df -h /System/Volumes/Data 2>/dev/null | awk 'NR==2{print $4}')"
	images="$(docker images --format '{{.Repository}}' 2>/dev/null | grep -c 'alexgshaw' || true)"
	images="${images:-0}"
	done_file="$(wc -l <bench/done-tasks.txt 2>/dev/null | tr -d ' ')"
	done_file="${done_file:-0}"

	log "run=${running} job=${job:-none} done=${done_n}/${total_n} err=${err_n} containers=${containers} images=${images} recorded=${done_file} free=${free}"

	if ((running == 0)) && ((finished == 0)); then
		restarts="$(state_get restarts)"
		restarts="${restarts:-0}"
		if ((restarts >= MAX_RESTARTS)); then
			log "ALERT 批次脚本不在了且已重启 ${restarts} 次，停止自动重启，请人工检查"
		else
			log "ALERT 批次脚本不在了（未到结束标记），第 $((restarts + 1)) 次重启"
			state_set restarts "$((restarts + 1))"
			launch_batch
		fi
	else
		last_done="$(state_get last_done)"
		last_done="${last_done:-0}"
		stall="$(state_get stall)"
		stall="${stall:-0}"
		last_images="$(state_get last_images)"
		last_images="${last_images:-0}"
		((images > last_images)) && state_set last_images "$images"
		if ((running > 0)) && ((done_n <= last_done)) && ((containers == 0)) && ((images <= last_images)) && ((images == last_images)); then
			stall=$((stall + 1))
			state_set stall "$stall"
			if ((stall >= 3)); then
				log "STALL 已 ${stall} 次抽查判定/镜像/容器都不动，可能真的卡住"
			fi
		else
			((done_n > last_done)) && state_set last_done "$done_n"
			state_set stall 0
		fi
	fi

	((finished > 0)) && ((running == 0)) && log "批次全部结束" && exit 0
	sleep "$INTERVAL"
done
