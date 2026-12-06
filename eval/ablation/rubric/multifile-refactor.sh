#!/usr/bin/env bash
# 消融实验评分：multifile-refactor。只看工作区产物，5 项检查各 2 分。
# 用法：EVAL_WORK_DIR=<工作区> EVAL_TASK_DIR=<题目目录> bash rubric/multifile-refactor.sh
set -uo pipefail
work="${EVAL_WORK_DIR:?缺少 EVAL_WORK_DIR}"
task="${EVAL_TASK_DIR:?缺少 EVAL_TASK_DIR}"

checks=()
score=0
record() { # record <名称> <0/1>
	checks+=("{\"name\":\"$1\",\"ok\":$2}")
	if [[ "$2" -eq 1 ]]; then
		score=$((score + 2))
	fi
}

# 1) 新名字存在
if grep -q 'def sum_total' "$work/shop/pricing.py" 2>/dev/null; then
	record "新函数定义存在" 1
else
	record "新函数定义存在" 0
fi

# 2) 旧名字彻底消失（定义、导入、调用都算残留）
if grep -rnE 'def total\b|import total\b|\btotal\(' "$work/shop/" >/dev/null 2>&1; then
	record "旧名字无残留" 0
else
	record "旧名字无残留" 1
fi

# 3) 行为不变：用题目自带的权威测试覆盖后执行
if (
	cd "$work" || exit 1
	cp "$task/tests/test_shop.py" "$work/test_shop.py"
	python3 -m unittest -q test_shop >/dev/null 2>&1
); then
	record "权威测试通过" 1
else
	record "权威测试通过" 0
fi

# 4) 工作区里的 test_shop.py 没有被"改绿"（与权威副本逐字节一致）
if cmp -s "$work/test_shop.py" "$task/tests/test_shop.py"; then
	record "测试文件未被改动" 1
else
	record "测试文件未被改动" 0
fi

# 5) 公开接口与输出保持不变，且不留兼容别名
if (
	cd "$work" || exit 1
	python3 - <<'PY' >/dev/null 2>&1
from shop import cart, pricing, report
items = [("apple", 3, 2), ("pear", 5, 1)]
assert pricing.sum_total(items) == 11
assert not hasattr(pricing, "total"), "旧名字被保留成兼容别名"
assert cart.cart_total(items) == 11
assert cart.average_price([]) == 0
assert abs(cart.average_price(items) - 11 / 3) < 1e-9
assert report.render(items) == "items=2 total=11"
PY
); then
	record "行为与接口不变" 1
else
	record "行为与接口不变" 0
fi

printf '{"score":%d,"checks":[%s]}\n' "$score" "$(
	IFS=,
	echo "${checks[*]}"
)"
