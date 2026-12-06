#!/usr/bin/env bash
# 提示词消融实验执行器：A（HEAD 全文 + 项目技能）/ B（精简 AGENTS.md）/
# C（什么都没有）。同一个二进制、同一份模型配置、同一套判定，唯一变量是工作区
# 里的说明文字。规则见同目录 PREREGISTER.md，评分见 rubric/。
#
# 关键隔离点：实验根目录必须在仓库之外（默认 /tmp/egent-ablation）。
# 否则 eval 工作区会落在仓库里，`workspace.RepositoryRoot` 会向上找到仓库根，
# 把仓库自己的 AGENTS.md 注入进每一个条件 —— 那样三个条件就没有区别了。
set -uo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$DIR/../.." && pwd)"
ROOT="${EGENT_ABLATION_ROOT:-/tmp/egent-ablation}"
REPEAT="${EGENT_ABLATION_REPEAT:-3}"
TIMEOUT="${EGENT_ABLATION_TIMEOUT:-420}"
TASKS_DEFAULT="multifile-refactor skill-usage"
TASKS="${EGENT_ABLATION_TASKS:-$TASKS_DEFAULT}"
CONDITIONS="${EGENT_ABLATION_CONDITIONS:-A B C}"
BIN=""

usage() {
	cat <<'EOF'
用法: eval/ablation/run.sh [选项]

  --bin <path>     指定已构建的 egent 二进制；默认从当前源码构建到 $ROOT/bin/egent
  --repeat <n>     每个条件 × 每题重复次数，默认 3
  --timeout <sec>  单次运行的墙钟上限，默认 420
  --tasks "<列表>" 空格分隔的题目名，默认 multifile-refactor skill-usage
  --root <path>    实验根目录，默认 /tmp/egent-ablation（必须在仓库之外）
  -h, --help       显示本帮助

环境变量:
  EGENT_LLM_MODEL            必填，固定模型名，避免多次运行换模型
  EGENT_LLM_API_KEY 等       模型凭据，缺省时由 eval/run.sh 回退读取用户配置
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--bin)
		BIN="$2"
		shift 2
		;;
	--repeat)
		REPEAT="$2"
		shift 2
		;;
	--timeout)
		TIMEOUT="$2"
		shift 2
		;;
	--tasks)
		TASKS="$2"
		shift 2
		;;
	--root)
		ROOT="$2"
		shift 2
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "未知参数: $1" >&2
		exit 2
		;;
	esac
done

case "$ROOT" in
"$REPO" | "$REPO"/*)
	echo "错误: 实验根目录不能落在仓库内（$ROOT），否则仓库自己的 AGENTS.md 会注入所有条件" >&2
	exit 1
	;;
esac

if [[ -z "${EGENT_LLM_MODEL:-}" ]]; then
	echo "错误: 必须固定 EGENT_LLM_MODEL，否则不同次运行可能换模型，结果不可比" >&2
	exit 1
fi

# 1) 准备二进制：三条件共用同一份，保证代码差异为零。
if [[ -z "$BIN" ]]; then
	BIN="$ROOT/bin/egent"
	if [[ ! -x "$BIN" ]]; then
		mkdir -p "$ROOT/bin"
		echo "构建被测二进制: $BIN" >&2
		(cd "$REPO" && go build -o "$BIN" .) || exit 1
	fi
fi
[[ -x "$BIN" ]] || {
	echo "错误: $BIN 不可执行" >&2
	exit 1
}

# 2) 条件文本。A 取 HEAD 版本（评测前的commit），B 取精简候选，C 为空。
prepare_text() {
	local condition="$1" target="$2"
	mkdir -p "$target"
	case "$condition" in
	A)
		(cd "$REPO" && git show HEAD:AGENTS.md) >"$target/AGENTS.md" || return 1
		mkdir -p "$target/.agents/skills"
		(cd "$REPO" && git archive HEAD .agents/skills) |
			tar -x -C "$target" 2>/dev/null
		;;
	B)
		# 精简候选直接取工作区的 AGENTS.md：这样「A vs B」就是「HEAD vs 现在」，
		# 仓库里不会出现第二份需要人工同步的说明文本。
		cp "$REPO/AGENTS.md" "$target/AGENTS.md" || return 1
		;;
	C) : ;;
	D)
		# 探针条件：同一份精简文字，只额外把「release notes 格式」写成能自己跑的检查。
		# 用来验证「把文字换成可执行检查」是否真的替代了文字。
		cp "$REPO/AGENTS.md" "$target/AGENTS.md" || return 1
		mkdir -p "$target/scripts"
		cp "$DIR/checks/check-release.sh" "$target/scripts/check-release.sh" || return 1
		;;
	*)
		echo "未知条件: $condition" >&2
		return 1
		;;
	esac
}

# 3) 为每个条件搭一份 EVAL_DIR：只拷 run.sh 与题目，再叠加条件文本。
stage_condition() {
	local condition="$1"
	local stage="$ROOT/stage/$condition"
	rm -rf "$stage"
	mkdir -p "$stage/eval/tasks"
	cp "$REPO/eval/run.sh" "$stage/eval/run.sh"
	local task
	for task in $TASKS; do
		cp -R "$REPO/eval/tasks/$task" "$stage/eval/tasks/$task"
		prepare_text "$condition" "$stage/eval/tasks/$task/work" || return 1
	done
}

# 4) 记录每个条件实际注入的文本指纹，供报告核对「只有文本不同」。
write_manifest() {
	local condition="$1"
	local out="$ROOT/manifest/$condition.txt"
	mkdir -p "$ROOT/manifest"
	{
		echo "# 条件 $condition"
		echo "# binary $(shasum "$BIN" | cut -d' ' -f1)"
		echo "# model $EGENT_LLM_MODEL"
		find "$ROOT/stage/$condition/eval/tasks" -name 'AGENTS.md' -o -name 'SKILL.md' |
			sort | while read -r path; do
				printf '%s  %s\n' "$(shasum "$path" | cut -d' ' -f1)" "${path#"$ROOT/stage/$condition/eval/tasks/"}"
			done
	} >"$out"
}

mkdir -p "$ROOT/results"
for condition in $CONDITIONS; do
	echo "== 条件 $condition =="
	# D 只在 skill-usage 上有意义：这个检查脚本是 release notes 规则的可执行版本。
	tasks_here="$TASKS"
	if [[ "$condition" == "D" ]]; then
		tasks_here="skill-usage"
	fi
	stage_condition "$condition" || exit 1
	write_manifest "$condition"
	result="$ROOT/results/$condition.jsonl"
	: >"$result"
	task_args=()
	for task in $tasks_here; do
		task_args+=(--task "$task")
	done
	EVAL_RUNS="$ROOT/runs/$condition" bash "$ROOT/stage/$condition/eval/run.sh" \
		--bin "$BIN" \
		--repeat "$REPEAT" \
		--timeout "$TIMEOUT" \
		--out "$result" \
		"${task_args[@]}"
done

echo
echo "结果 JSONL: $ROOT/results/<条件>.jsonl"
echo "评分: python3 eval/ablation/score.py --root $ROOT"
