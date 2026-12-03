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
  # bash 3.2 在 set -u 下展开空数组会报 unbound，用 + 形式兼容。
  if ! npm whoami --registry "$registry" ${auth_args[@]+"${auth_args[@]}"} >/dev/null 2>&1; then
    echo "npm 未登录 ${registry}；请设置 EGENT_NPM_USERCONFIG 指向含 token 的 .npmrc" >&2
    exit 1
  fi
fi

# publish_package 发布单个目录；真实发布时跳过已经存在的同版本，便于失败后续跑。
publish_package() {
  local dir="$1" name version output
  name="$(node -p "require('${dir}package.json').name")"
  version="$(node -p "require('${dir}package.json').version")"

  if [ "$dry_run" = 0 ] &&
    npm view "${name}@${version}" version --registry "$registry" >/dev/null 2>&1; then
    echo "==> skip ${name}@${version} (already published)"
    return
  fi

  echo "==> publish ${name}@${version}"
  # npm view 会命中缓存，把已经发布成功的版本判成未发布；发布请求本身的
  # 403/409 才是权威结论。命中「已发布」时视为成功继续，避免一轮发布因为
  # 前面某个包已经上线而中断，导致后面的包和主包发不出去。
  if output="$(npm publish "$dir" "${args[@]}" ${auth_args[@]+"${auth_args[@]}"} 2>&1)"; then
    printf '%s\n' "$output" | grep -E '^\+ ' || true
  elif printf '%s\n' "$output" | grep -qE 'previously published|previously staged'; then
    echo "==> skip ${name}@${version} (already published)"
  else
    printf '%s\n' "$output"
    return 1
  fi
}

for dir in "${root}"/npm/packages/*/; do
  publish_package "$dir"
done

publish_package "${root}/npm/"

# 真实发布结束后删除构建产物：平台子包二进制每个约 60MB，留在本地没有用途，
# 只会占磁盘；dry-run 保留，方便继续检查包内容。下次发布会重新构建。
if [ "$dry_run" = 0 ]; then
  echo "==> clean build output"
  for bin_dir in "${root}"/npm/packages/*/bin; do
    if [ -d "$bin_dir" ]; then
      rm -rf "$bin_dir"
    fi
  done
  find "${root}/npm" -maxdepth 1 -name '*.tgz' -delete
fi
