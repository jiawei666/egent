"""校验 report.cli 的默认行为与 --columns 选项。"""

import os
import subprocess
import sys
import tempfile

ROOT = os.getcwd()
FAILURES = []


def check(name, ok, detail=""):
    """记录一条断言结果。"""
    if not ok:
        FAILURES.append(f"{name}: {detail}")


def run(csv_path, *extra):
    """以子进程方式运行命令行入口。"""
    return subprocess.run(
        [sys.executable, "-m", "report.cli", csv_path, *extra],
        cwd=ROOT,
        capture_output=True,
        text=True,
    )


def main():
    """依次校验默认输出、选列顺序和未知列报错。"""
    with tempfile.TemporaryDirectory() as tmp:
        csv_path = os.path.join(tmp, "people.csv")
        with open(csv_path, "w", encoding="utf-8", newline="") as handle:
            handle.write("name,age,city\nada,36,london\nbob,41,paris\n")

        result = run(csv_path)
        lines = result.stdout.strip().splitlines()
        check("默认退出码", result.returncode == 0, result.stderr)
        check("默认输出两行", len(lines) == 2, repr(result.stdout))
        check(
            "默认输出全部列",
            lines[:1] == ["name=ada | age=36 | city=london"],
            repr(result.stdout),
        )

        result = run(csv_path, "--columns", "city,name")
        check("选列退出码", result.returncode == 0, result.stderr)
        check(
            "选列保持给定顺序",
            result.stdout.strip().splitlines()
            == ["city=london | name=ada", "city=paris | name=bob"],
            repr(result.stdout),
        )

        result = run(csv_path, "--columns", "name,nope")
        check("未知列退出码", result.returncode == 2, str(result.returncode))
        check("未知列写入标准错误", "nope" in result.stderr, repr(result.stderr))
        check("未知列不输出正文", result.stdout.strip() == "", repr(result.stdout))

        result = run(csv_path, "--columns", "")
        check("空列名等同未传", result.returncode == 0, result.stderr)
        check(
            "空列名输出全部列",
            "city=paris" in result.stdout,
            repr(result.stdout),
        )

    if FAILURES:
        print("失败:")
        for item in FAILURES:
            print("-", item)
        return 1
    print("ok")
    return 0


if __name__ == "__main__":
    sys.exit(main())
