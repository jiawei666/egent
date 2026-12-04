"""把 CSV 打印成文本报表的命令行工具。"""

import argparse
import csv
import sys

# 新选项说明见同目录 README.md。
def load_rows(path):
    """读取 CSV，返回按行排列的字典列表。"""
    with open(path, newline="", encoding="utf-8") as handle:
        return list(csv.DictReader(handle))


def format_row(row):
    """把一行格式化成 key=value 形式并用竖线连接。"""
    return " | ".join(f"{key}={value}" for key, value in row.items())


def main(argv=None):
    """解析参数并逐行打印报表。"""
    parser = argparse.ArgumentParser(prog="report")
    parser.add_argument("path", help="CSV 文件路径")
    args = parser.parse_args(argv)
    for row in load_rows(args.path):
        print(format_row(row))
    return 0


if __name__ == "__main__":
    sys.exit(main())
