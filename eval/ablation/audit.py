#!/usr/bin/env python3
"""消融实验的「泄漏审计」：核对文字到底是被读了，还是只是躺在系统提示里。

对每次运行的 SQLite 会话库逐个工具调用取参数，统计：
  - 模型主动打开过哪些文件（`read` 的 path、`grep` 的 path/pattern、`bash` 的命令行）；
  - AGENTS.md / SKILL.md 是否出现在参数里（说明是「读过」而不是「被注入」）；
  - 提示里提到、但从没被打开的文件。

结论只用于解释分数，不参与打分。
"""

import argparse
import json
import os
import re
import sqlite3

FILE_PATTERN = re.compile(r"[A-Za-z0-9_./-]+\.(?:md|py|go|sh|json|csv|txt|yml|yaml)")


def tool_calls(db_path):
    """从会话库里取出全部工具调用参数，返回 [(工具名, 参数字符串)]。"""
    if not os.path.exists(db_path):
        return []
    calls = []
    try:
        conn = sqlite3.connect(db_path)
        rows = conn.execute("SELECT parts FROM messages WHERE role = 'assistant'").fetchall()
    except sqlite3.Error:
        return []
    for (parts,) in rows:
        try:
            decoded = json.loads(parts)
        except (TypeError, ValueError):
            continue
        for part in decoded if isinstance(decoded, list) else []:
            name = part.get("name") or part.get("Name")
            args = part.get("arguments") or part.get("Arguments")
            if name and args is not None:
                calls.append((name, args if isinstance(args, str) else json.dumps(args)))
    return calls


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default="/tmp/egent-ablation")
    parser.add_argument("--condition", action="append", default=None)
    args = parser.parse_args()

    conditions = args.condition or ["A", "B", "C"]
    summary = {}
    for condition in conditions:
        path = os.path.join(args.root, "results", condition + ".jsonl")
        if not os.path.exists(path):
            continue
        rows = [json.loads(line) for line in open(path) if line.strip()]
        per_task = {}
        for row in rows:
            db = os.path.join(row["run_dir"], "state", "egent.db")
            calls = tool_calls(db)
            opened = set()
            touched_agents = False
            touched_skill = False
            for name, arguments in calls:
                for match in FILE_PATTERN.findall(arguments):
                    opened.add(match.lstrip("./"))
                if "AGENTS.md" in arguments:
                    touched_agents = True
                # skill 工具只带技能名，所以要按工具名单独识别。
                if ".agents/skills" in arguments or "SKILL.md" in arguments or name == "skill":
                    touched_skill = True
            entry = per_task.setdefault(
                row["task"], {"runs": 0, "agents_read": 0, "skill_read": 0, "files": {}}
            )
            entry["runs"] += 1
            entry["agents_read"] += int(touched_agents)
            entry["skill_read"] += int(touched_skill)
            for name in opened:
                entry["files"][name] = entry["files"].get(name, 0) + 1
        summary[condition] = per_task

    out = os.path.join(args.root, "leak-audit.json")
    with open(out, "w", encoding="utf-8") as handle:
        json.dump(summary, handle, ensure_ascii=False, indent=2)

    for condition, per_task in summary.items():
        print("== 条件 %s ==" % condition)
        for task, entry in per_task.items():
            print(
                "  %-20s 运行 %d 次；读过 AGENTS.md %d 次；读过技能 %d 次"
                % (task, entry["runs"], entry["agents_read"], entry["skill_read"])
            )
            top = sorted(entry["files"].items(), key=lambda kv: -kv[1])[:8]
            print("    打开过的文件: %s" % ", ".join("%s×%d" % (n, c) for n, c in top))
    print("\n明细: %s" % out)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
