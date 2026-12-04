#!/usr/bin/env bash
# 判定 add-cli-flag：用题目自带的权威测试脚本校验命令行行为。
set -uo pipefail

work="${EVAL_WORK_DIR:?缺少 EVAL_WORK_DIR}"
task="${EVAL_TASK_DIR:?缺少 EVAL_TASK_DIR}"

cd "$work" || exit 1
python3 "$task/tests/check_cli.py"
