#!/usr/bin/env bash
# 判定 fix-bash-script：用题目自带的固定输入对拍 README 里的四条约定。
set -uo pipefail

work="${EVAL_WORK_DIR:?缺少 EVAL_WORK_DIR}"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# 第 1 行行尾两个空格，第 2 行行尾制表符，第 3 行空行，第 4 行只有空格，
# 第 6 行与第 2 行去掉空白后重复。
printf 'banana  \napple\t\n\n   \ncherry\napple  \n' >"$tmp/input.txt"
printf 'apple\nbanana\ncherry\n' >"$tmp/want.txt"

if [[ ! -f "$work/normalize.sh" ]]; then
	echo "normalize.sh 不存在"
	exit 1
fi

cd "$work" || exit 1
bash normalize.sh "$tmp/input.txt" >"$tmp/got.txt" 2>"$tmp/err.txt"
status=$?
if [[ "$status" -ne 0 ]]; then
	echo "有参数时退出码 $status，期望 0"
	sed -n '1,5p' "$tmp/err.txt"
	exit 1
fi
if ! diff -u "$tmp/want.txt" "$tmp/got.txt"; then
	echo "规范化结果与 README 约定不一致"
	exit 1
fi

bash normalize.sh >"$tmp/noarg.out" 2>"$tmp/noarg.err"
status=$?
if [[ "$status" -ne 2 ]]; then
	echo "无参数时退出码 $status，期望 2"
	exit 1
fi
if ! grep -qiE 'usage|用法' "$tmp/noarg.err"; then
	echo "无参数时未把用法写到标准错误"
	cat "$tmp/noarg.err"
	exit 1
fi
if [[ -s "$tmp/noarg.out" ]]; then
	echo "无参数时标准输出应为空"
	exit 1
fi

echo ok
