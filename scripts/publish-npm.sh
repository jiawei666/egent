#!/usr/bin/env bash
# 发布 egent 的 npm 主包与平台子包。
#
# 默认只做 dry-run，确认无误后加 --publish 真正发布。
# 平台子包必须先发布，主包通过 optionalDependencies 引用相同版本。
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
registry="${EGENT_NPM_REGISTRY:-https://registry.npmjs.org}"

dry_run=1
for arg in "$@"; do
  case "$arg" in
    --publish) dry_run=0 ;;
    --dry-run) dry_run=1 ;;
    *)
      echo "unknown option: $arg" >&2
      exit 2
      ;;
  esac
done

"${root}/scripts/build-npm.sh"

# 发布凭证与全局 ~/.npmrc 解耦：优先显式环境变量，其次专用配置文件。
# 配置文件里写 //registry.npmjs.org/:_authToken=${EGENT_NPM_TOKEN} 即可。
userconfig="${EGENT_NPM_USERCONFIG:-}"
if [ -z "$userconfig" ] && [ -f "${HOME}/.npmrc-egent-publish" ]; then
  userconfig="${HOME}/.npmrc-egent-publish"
fi
case "$userconfig" in
  "~/"*) userconfig="${HOME}/${userconfig#\~/}" ;;
esac

auth_args=()
if [ -n "$userconfig" ]; then
  auth_args=(--userconfig "$userconfig")
fi

args=(--access public --registry "$registry")
if [ "$dry_run" = 1 ]; then
  args+=(--dry-run)
else
  echo "==> check npm auth"
  if ! npm whoami --registry "$registry" "${auth_args[@]}" >/dev/null 2>&1; then
    echo "npm 未登录 $registry；请设置 EGENT_NPM_USERCONFIG 指向含 token 的 .npmrc" >&2
    exit 1
  fi
fi

# publish_package 发布单个目录；真实发布时跳过已经存在的同版本，便于失败后续跑。
publish_package() {
  local dir="$1" name version
  name="$(node -p "require('${dir}package.json').name")"
  version="$(node -p "require('${dir}package.json').version")"

  if [ "$dry_run" = 0 ] &&
    npm view "${name}@${version}" version --registry "$registry" >/dev/null 2>&1; then
    echo "==> skip ${name}@${version} (already published)"
    return
  fi

  echo "==> publish ${name}@${version}"
  npm publish "$dir" "${args[@]}" "${auth_args[@]}"
}

for dir in "${root}"/npm/packages/*/; do
  publish_package "$dir"
done

publish_package "${root}/npm/"
