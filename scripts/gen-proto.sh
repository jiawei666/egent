#!/usr/bin/env bash
# 生成协议 Go 代码。用法：scripts/gen-proto.sh
#
# 生成器版本固定：protoc-gen-go v1.36.11、protoc-gen-connect-go v1.18.1。
# 本机 go 驱动器是 1.24.4 而 /usr/local/go 是 1.21，直接 go install 会报
# `compile: version ... does not match`，因此必须显式指定 GOTOOLCHAIN。
set -euo pipefail
cd "$(dirname "$0")/.."

GO_VERSION="go1.24.4"
export GOTOOLCHAIN="${GOTOOLCHAIN:-$GO_VERSION}"

install_tool() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "installing $1..."
    go install "$2"
  fi
}

install_tool protoc-gen-go google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
install_tool protoc-gen-connect-go connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.18.1

protoc -I proto \
  --go_out=proto --go_opt=paths=source_relative \
  --connect-go_out=proto --connect-go_opt=paths=source_relative \
  proto/egent/v2/*.proto

echo "generated proto/egent/v2"
