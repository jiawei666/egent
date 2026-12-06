#!/usr/bin/env python3
"""消融实验打分：按 PREREGISTER.md 的口径汇总中位数。

对每个条件的每次运行，用 rubric/<题目>.sh 在工作区的原始产物上重算 0–10 分
（优先使用 `work.before-check`，那是判定脚本覆盖之前的 Agent 原样产出），
然后按「条件 × 题目」取中位数。评分脚本只读工作区文件，看不到条件名或分支。
"""

import argparse
import json
import os
import statistics
import subprocess
import sys

DIR = os.path.dirname(os.path.abspath(__file__))
RUBRIC_DIR = os.path.join(DIR, "rubric")


def score_one(root, condition, row):
    """对一次运行的工作区跑评分脚本，返回 (分数, 明细)。"""
    task = row["task"]
    rubric = os.path.join(RUBRIC_DIR, task + ".sh")
    if not os.path.exists(rubric):
        return None, []
    run_dir = row["run_dir"]
    work = os.path.join(run_dir, "work.before-check")
    if not os.path.isdir(work):
        work = os.path.join(run_dir, "work")
    task_dir = os.path.join(root, "stage", condition, "eval", "tasks", task)
    env = dict(os.environ, EVAL_WORK_DIR=work, EVAL_TASK_DIR=task_dir)
    try:
        out = subprocess.run(
            ["bash", rubric], env=env, capture_output=True, text=True, timeout=120
        )
        payload = json.loads(out.stdout.strip().splitlines()[-1])
    except Exception as exc:  # 评分脚本自身出错不应伪装成 0 分
        return None, [{"name": "rubric-error", "ok": False, "error": str(exc)}]
    return payload.get("score"), payload.get("checks", [])


def median(values):
    """返回中位数；没有样本时返回 None。"""
    values = [v for v in values if v is not None]
    if not values:
        return None
    return statistics.median(values)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default="/tmp/egent-ablation")
    parser.add_argument("--condition", action="append", default=None)
    args = parser.parse_args()

    conditions = args.condition or ["A", "B", "C"]
    results = {}
    for condition in conditions:
        path = os.path.join(args.root, "results", condition + ".jsonl")
        if not os.path.exists(path):
            continue
        rows = [json.loads(line) for line in open(path) if line.strip()]
        scored = []
        for row in rows:
            value, checks = score_one(args.root, condition, row)
            scored.append(
                {
                    "task": row["task"],
                    "repeat": row["repeat"],
                    "status": row["status"],
                    "score": value,
                    "checks": checks,
                    "run_dir": row["run_dir"],
                }
            )
        results[condition] = scored

    if not results:
        print("没有可打分的结果", file=sys.stderr)
        return 1

    out_path = os.path.join(args.root, "scores.json")
    with open(out_path, "w", encoding="utf-8") as handle:
        json.dump(results, handle, ensure_ascii=False, indent=2)

    tasks = sorted({row["task"] for rows in results.values() for row in rows})
    print("题目 × 条件（中位数分，括号内为每次重复的分数）")
    header = "%-22s" % "题目"
    for condition in results:
        header += "%-22s" % ("条件 " + condition)
    print(header)
    for task in tasks:
        line = "%-22s" % task
        for condition in results:
            values = [r["score"] for r in results[condition] if r["task"] == task]
            med = median(values)
            shown = "n/a" if med is None else ("%g" % med)
            line += "%-22s" % ("%s %s" % (shown, values))
        print(line)

    print()
    for condition, rows in results.items():
        values = [r["score"] for r in rows]
        print(
            "条件 %s: 总分中位数 %s，平均 %s，pass %d/%d"
            % (
                condition,
                median(values),
                "%.2f" % statistics.mean([v for v in values if v is not None]),
                sum(1 for r in rows if r["status"] == "pass"),
                len(rows),
            )
        )
    print("\n明细: %s" % out_path)
    return 0


if __name__ == "__main__":
    sys.exit(main())
