#!/usr/bin/env bash
# 一屏查看评测进度：完成数、当前批次、运行中的 trial、磁盘与最近告警。
set -uo pipefail
cd "$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)" || exit 1

total_tasks=89
done_n=$(wc -l < bench/done-tasks.txt 2>/dev/null | tr -d ' ')
done_n=${done_n:-0}
pass=$(awk -F'\t' '$2=="1.0"' bench/done-tasks.txt 2>/dev/null | wc -l | tr -d ' ')
fail=$(awk -F'\t' '$2=="0.0"' bench/done-tasks.txt 2>/dev/null | wc -l | tr -d ' ')

echo "=== egent × Terminal-Bench 2.0 · deepseek-v4.1-flash ==="
echo "进度: ${done_n}/${total_tasks} 已判定（通过 ${pass:-0}，失败 ${fail:-0}）"
echo "看门狗: $(pgrep -f watchdog.sh | wc -l | tr -d ' ') 个进程 | 批次脚本: $(pgrep -f run-batches.sh | wc -l | tr -d ' ') 个"
echo "容器: $(docker ps --format '{{.Names}}' | grep -c '__env-main' || true)  | 镜像: $(docker images --format '{{.Repository}}' | grep -c alexgshaw)  | 磁盘空闲: $(df -h /System/Volumes/Data | awk 'NR==2{print $4}')"
echo
echo "--- 最近 3 次抽查 ---"
grep "run=" bench/watchdog.log 2>/dev/null | tail -3
echo
echo "--- 告警 ---"
grep -E "ALERT|STALL" bench/watchdog.log 2>/dev/null | tail -3
echo
echo "--- 批次日志尾部 ---"
tail -3 bench/batches.log 2>/dev/null
