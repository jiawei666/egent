#!/usr/bin/env bash
# 判定 fix-failing-test：用权威测试覆盖工作区副本后执行。
set -uo pipefail

work="${EVAL_WORK_DIR:?缺少 EVAL_WORK_DIR}"
task="${EVAL_TASK_DIR:?缺少 EVAL_TASK_DIR}"

if [[ ! -f "$work/stats.py" ]]; then
	echo "stats.py 不存在"
	exit 1
fi

# 用题目自带的副本覆盖，避免通过改测试蒙混过关。
cp "$task/tests/test_stats.py" "$work/test_stats.py"

cd "$work" || exit 1
python3 -m unittest -q test_stats
