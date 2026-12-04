#!/usr/bin/env bash
# 按 README.md 的约定规范化一个文本文件。
input="$1"
grep -v '^$' "$input" | sed 's/ *$//' | sort
