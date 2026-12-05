#!/usr/bin/env bash
# 交叉编译供 Harbor 上传进任务容器的 egent 二进制。
#
# 容器架构与宿主机一致：Apple Silicon 用 arm64，Intel 用 amd64。产物写进
# bench/bin/（已在 .gitignore 中），不作为仓库内容提交。
set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
arch="${1:-}"
if [[ -z "$arch" ]]; then
	if [[ "$(uname -m)" == "arm64" ]]; then
		arch=arm64
	else
		arch=amd64
	fi
fi

mkdir -p "$repo/bench/bin"
out="$repo/bench/bin/egent-linux-$arch"

cd "$repo"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
	go build -trimpath -ldflags "-s -w -X main.version=bench" -o "$out" .

printf 'wrote %s (%s)\n' "$out" "$(du -h "$out" | cut -f1)"
