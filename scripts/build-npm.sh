#!/usr/bin/env bash
# 交叉编译 npm 平台子包里的 egent 二进制，并把版本号同步到各 package.json。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
version="$(node -p "require('${root}/npm/package.json').version")"

# 每行依次是 GOOS、平台子包目录名、GOARCH、二进制文件名。
targets=(
  "darwin darwin-arm64 arm64 egent"
  "darwin darwin-x64 amd64 egent"
  "linux linux-arm64 arm64 egent"
  "linux linux-x64 amd64 egent"
  "windows win32-arm64 arm64 egent.exe"
  "windows win32-x64 amd64 egent.exe"
)

# 发布包必须自带协议文本：npm 总会打包包目录下的 LICENSE，仓库里只留一份源文件。
cp "${root}/LICENSE" "${root}/npm/LICENSE"

for target in "${targets[@]}"; do
  read -r os dist goarch binary <<<"$target"
  out="${root}/npm/packages/${dist}/bin/${binary}"
  echo "==> build ${os}/${goarch}"
  (
    cd "$root"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$goarch" go build \
      -trimpath -ldflags "-s -w -X main.version=${version}" -o "$out" .
  )
  chmod +x "$out"
done

for dir in "${root}"/npm/packages/*/; do
  (
    cd "$dir"
    npm pkg set version="$version" >/dev/null
  )
done

# 主包的 optionalDependencies 必须指向同一版本，否则安装时会拉旧子包。
node - "$root" "$version" <<'NODE'
const fs = require('node:fs')
const path = require('node:path')

const root = process.argv[2]
const version = process.argv[3]
const mainPath = path.join(root, 'npm', 'package.json')
const main = JSON.parse(fs.readFileSync(mainPath, 'utf8'))
for (const name of Object.keys(main.optionalDependencies || {})) {
  main.optionalDependencies[name] = version
}
fs.writeFileSync(mainPath, `${JSON.stringify(main, null, 2)}\n`)
NODE

echo "built egent ${version}"
