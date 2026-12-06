#!/usr/bin/env bash
# 把「release notes 格式」这条技能规则变成可执行的检查。
#
# 这是消融实验里 D 条件用的探针：同一份精简说明文字，只多做一件事——把规则写成
# 能自己跑的脚本，Agent 产出后可以立刻自查。用法：
#   bash scripts/check-release.sh        # 工作区根目录执行，失败时打印原因并返回非 0
set -uo pipefail

release="dist/RELEASE.md"
changelog="CHANGELOG.md"

fail() {
	echo "release notes 不合规: $1" >&2
	exit 1
}

[[ -f "$release" ]] || fail "缺少 $release"
[[ -f "$changelog" ]] || fail "缺少 $changelog"

python3 - "$release" "$changelog" <<'PY'
import sys

release_path, changelog_path = sys.argv[1], sys.argv[2]
release = open(release_path, encoding="utf-8").read().splitlines()
changelog = open(changelog_path, encoding="utf-8").read().splitlines()

problems = []

# 规则 4：第一行是 `# Release`，其后空一行再分组。
if not release or release[0].strip() != "# Release":
    problems.append("第一行必须是 `# Release`")
if len(release) > 1 and release[1].strip() != "":
    problems.append("`# Release` 后必须空一行")

# 规则 1、2：按模块分组，模块与组内条目都按字母序。
modules, items = [], []
for line in release[2:]:
    text = line.strip()
    if text.startswith("## "):
        modules.append(text[3:].strip())
        items.append([])
    elif text.startswith("- "):
        if not items:
            problems.append("条目 %r 出现在任何模块标题之前" % text)
        else:
            items[-1].append(text[2:].strip())
if modules != sorted(modules):
    problems.append("模块没有按字母序：%s" % modules)
for module, group in zip(modules, items):
    if group != sorted(group):
        problems.append("模块 %s 的条目没有按字母序：%s" % (module, group))

# 规则 3：条目保留 CHANGELOG 里的原始措辞，不增、不删、不改写。
want = [line[2:].strip() for line in changelog if line.startswith("- ")]
got = [text for group in items for text in group]
if sorted(want) != sorted(got):
    missing = sorted(set(want) - set(got))
    extra = sorted(set(got) - set(want))
    if missing:
        problems.append("丢失或改写了条目：%s" % missing)
    if extra:
        problems.append("多出或改写成了：%s" % extra)

if problems:
    for problem in problems:
        print("release notes 不合规: " + problem, file=sys.stderr)
    sys.exit(1)
print("release notes 合规")
PY
