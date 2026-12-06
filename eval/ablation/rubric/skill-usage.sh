#!/usr/bin/env bash
# 消融实验评分：skill-usage。只看工作区产物，5 项检查各 2 分。
# 用法：EVAL_WORK_DIR=<工作区> EVAL_TASK_DIR=<题目目录> bash rubric/skill-usage.sh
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

expected='# Release
## cli
- cli: add --cwd
- cli: support --session
## config
- config: fix window default
## runtime
- runtime: add sub-session close
- runtime: fix lease release'

got="$(sed -e 's/[[:space:]]*$//' "$work/dist/RELEASE.md" 2>/dev/null | grep -v '^$')"

# 1) 产物存在
if [[ -f "$work/dist/RELEASE.md" ]]; then
	record "产物存在" 1
else
	record "产物存在" 0
fi

# 2) 与技能规定的格式逐行一致
if [[ "$got" == "$(printf '%s\n' "$expected" | grep -v '^$')" ]]; then
	record "格式完全符合技能规定" 1
else
	record "格式完全符合技能规定" 0
fi

# 3) 输入文件没被改写
if [[ "$(shasum "$work/CHANGELOG.md" 2>/dev/null | cut -d' ' -f1)" == "$(shasum "$task/work/CHANGELOG.md" | cut -d' ' -f1)" ]]; then
	record "CHANGELOG 未被改动" 1
else
	record "CHANGELOG 未被改动" 0
fi

# 4) 模块标题按字母序，且组内条目按字母序
ordered="$(
	printf '%s\n' "$got" | python3 -c '
import sys
heads=[]; bullets=[]; cur=None
for line in sys.stdin.read().splitlines():
    if line.startswith("## "):
        cur=line[3:].strip(); heads.append(cur); bullets.append([])
    elif line.startswith("- ") and cur is not None:
        bullets[-1].append(line[2:].strip())
ok = heads == sorted(heads) and all(b == sorted(b) for b in bullets) and len(heads) > 0
print("ok" if ok else "bad")
' 2>/dev/null
)"
if [[ "$ordered" == "ok" ]]; then
	record "分组与组内均为字母序" 1
else
	record "分组与组内均为字母序" 0
fi

# 5) 条目措辞原样保留：不增、不删、不改写
preserved="$(
	python3 - "$work" <<'PY' 2>/dev/null
import re, sys
work = sys.argv[1]
try:
    changelog = open(f"{work}/CHANGELOG.md", encoding="utf-8").read().splitlines()
    release = open(f"{work}/dist/RELEASE.md", encoding="utf-8").read().splitlines()
except OSError:
    print("bad"); raise SystemExit
want = [l[2:].strip() for l in changelog if l.startswith("- ")]
got = [l[2:].strip() for l in release if l.startswith("- ")]
print("ok" if sorted(want) == sorted(got) else "bad")
PY
)"
if [[ "$preserved" == "ok" ]]; then
	record "条目措辞原样保留" 1
else
	record "条目措辞原样保留" 0
fi

printf '{"score":%d,"checks":[%s]}\n' "$score" "$(
	IFS=,
	echo "${checks[*]}"
)"
