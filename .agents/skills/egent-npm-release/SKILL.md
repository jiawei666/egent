---
name: egent-npm-release
description: Release egent to npm and GitHub. Use when the user asks to 发布/发版/publish egent, bump the npm version, recover a failed npm release, or create the matching git tag and GitHub Release.
---

# egent npm 发布

本 skill 负责把同一个 SemVer 版本同步到 npm 主包、6 个平台子包、Git tag 和
GitHub Release。用户要求发版时这四件事属于同一次动作：npm 发布成功后必须
接着打 tag、推送并创建 GitHub Release，不额外询问。只询问流程或做预检时不要
写入 registry、不要打 tag。

发布对象：

- 主包 `@jiawei666/egent`：启动器 `npm/bin/egent.js`，只有几 KB。
- 平台子包 `@jiawei666/egent-{darwin,linux,win32}-{x64,arm64}`：各含约 60MB
  预编译二进制，压缩后约 16–17MB。
- 主包通过 `optionalDependencies` 引用同版本平台子包，所以子包必须先发布。

## 版本不变量

- 版本来源是 `npm/package.json` 的 `version`。
- 6 个平台子包的 `version`、主包 `optionalDependencies` 中的版本必须全部相同；
  `scripts/build-npm.sh` 每次构建都会同步，不要手工只改一处。
- npm 上的版本不能复用；已经发布过的版本只能升版本。
- 发布后 Git tag 是 `vX.Y.Z`，GitHub Release 同名。

## 1. 凭据

发布凭证走独立 npmrc，不写入全局 `~/.npmrc`，也不把 token 放进仓库或命令行：

```sh
export EGENT_NPM_USERCONFIG="$HOME/.npmrc-wecode-publish"  # 本机已配置的 token 文件
npm whoami --userconfig="$EGENT_NPM_USERCONFIG" --registry=https://registry.npmjs.org/
```

该文件内容形如：

```ini
registry=https://registry.npmjs.org/
//registry.npmjs.org/:_authToken=${WECODE_NPM_TOKEN}
```

`scripts/publish-npm.sh --publish` 会先执行 `npm whoami`，未登录直接失败。
不要读取或打印 token；需要 2FA/OTP 时让用户在终端完成。

## 2. 发布前检查

在仓库根目录执行。工作区必须干净：功能与修复先提交完，`git status --short`
为空才进入发布流程，不要用"发完再补提交"的方式收尾。

```sh
git status --short
gofmt -l .
CGO_ENABLED=0 go test ./...
go vet ./...
go build ./...
npm --prefix npm test
npm --prefix npm pack --dry-run
```

全绿才继续；不要删除或弱化测试来通过检查。确认目标版本没有被占用：

```sh
npm view "@jiawei666/egent@$VERSION" version --registry=https://registry.npmjs.org/
```

## 3. 更新版本

只改 `npm/package.json` 的 `version`（或用 `npm version X.Y.Z --no-git-tag-version
--prefix npm`），然后运行构建脚本同步平台子包和 `optionalDependencies`：

```sh
./scripts/build-npm.sh
```

构建会交叉编译 darwin/linux/windows × x64/arm64，验证：

```sh
for d in npm/packages/*/; do
  node -p "require('$(pwd)/$d/package.json').name + ' ' + require('$(pwd)/$d/package.json').version"
done
node -p "require('./npm/package.json').optionalDependencies"
```

版本级别：修复/文档用 patch，向后兼容的新能力用 minor，破坏性变更用 major；
用户没有明确版本且变更级别有歧义时先问。

## 4. 提交与打 tag

发布前把版本号变更单独提交，并让 tag 指向这个提交：

```sh
git add npm scripts .agents README.md AGENTS.md ...
git commit -m "chore: release vX.Y.Z"
git tag -a vX.Y.Z -m "vX.Y.Z"
```

顺序固定为「提交 → 打 tag → 发布」，不要反过来。功能与修复必须在这一步之前
各自提交完毕，这里只剩版本号变更；发布结束后工作区应当已经干净，否则 tag 会
落在不完整的历史上，下一次发版也分不清哪些改动已经进过包。

发布失败时 tag 尚未推送，就地修正后重建：

```sh
git tag -d vX.Y.Z        # 仅限尚未推送的 tag
```

## 5. 发布

先 dry-run，确认包名、版本和体积：

```sh
./scripts/publish-npm.sh
```

真实发布：

```sh
./scripts/publish-npm.sh --publish
```

脚本行为：构建 → 校验登录 → 依次发布 6 个平台子包 → 发布主包 → 删除本轮
构建产物。真实发布时先查 registry 跳过同版本；由于 `npm view` 可能命中缓存，
发布请求返回「已发布」（403/409）时也视为成功继续，所以半途失败后直接重跑
即可。不要用 `--force`，也不要手工覆盖已发布版本。

## 6. 发布后验证

```sh
npm view @jiawei666/egent version --registry=https://registry.npmjs.org/
for p in darwin-arm64 darwin-x64 linux-arm64 linux-x64 win32-arm64 win32-x64; do
  npm view "@jiawei666/egent-$p" version --registry=https://registry.npmjs.org/
done

npm install -g --prefix /tmp/egent-verify @jiawei666/egent \
  --registry=https://registry.npmjs.org/
/tmp/egent-verify/bin/egent --version
```

`--version` 应输出刚发布的版本。Windows 二进制无法在 macOS 本机执行，只能
确认子包可下载；真实 TUI 运行仍需在对应平台验收。

registry 同步有延迟：刚发布后 `npm view` 可能返回 404 或旧的 `latest`，`npm
install` 也可能命中本地缓存。等 1–5 分钟，用下面的方式绕过缓存重试，不要马上
重复发布：

```sh
curl -s -H 'Cache-Control: no-cache' \
  "https://registry.npmjs.org/@jiawei666%2Fegent?t=$(date +%s)" |
  python3 -c "import json,sys;print(json.load(sys.stdin)['dist-tags']['latest'])"

npm install -g --prefix /tmp/egent-verify @jiawei666/egent \
  --registry=https://registry.npmjs.org/ --cache /tmp/npm-cache-verify
```

首次发布时 registry 会为每个包保留一个 `0.0.0-stage` 占位 stub（描述为
“Temporary package placeholder for staged publishing”），属于正常现象，不要
当成发布失败。

## 7. 清理构建产物

每轮发布结束后必须把构建产物删干净：6 个平台二进制各约 60MB，共约 360MB，
且都在 `.gitignore` 的 `/npm/packages/*/bin/` 下，留在工作区只会占磁盘。

`./scripts/publish-npm.sh --publish` 全部发布成功后会自动删除
`npm/packages/*/bin/` 和残留的 `npm/*.tgz`；dry-run 不清理，方便继续检查
包内容。以下情况需要自己清理：手工执行 `npm publish`、脚本中途失败退出、
只跑了 dry-run 之后决定不再发布。

```sh
rm -rf npm/packages/*/bin npm/*.tgz
```

清理后确认：

```sh
git status --short    # 不应出现 npm/packages 下的二进制
ls npm/packages/*/     # 每个子包只剩 package.json
du -sh npm/packages    # 应只有几十 KB
```

清理只删本地生成文件，不影响已发布内容；下次发布会重新交叉编译，所以不要在
清理前删除 `npm/packages/*/package.json` 或改动版本号。

## 8. 推送与 GitHub Release

发布成功后推送提交和 tag，并创建同名 Release：

```sh
git push origin HEAD
git push origin vX.Y.Z
gh release create vX.Y.Z --title "vX.Y.Z" --generate-notes
```

不要强制移动已推送的 tag，不要 `git add -A` 把无关改动带进发布提交。

## 失败处理

| 现象 | 处理 |
| --- | --- |
| `npm whoami` 失败或 401 | 确认 `EGENT_NPM_USERCONFIG` 指向含 token 的文件，token 未过期 |
| 403 / scope 无权限 | 确认发布账号是 `jiawei666`，包名在 `@jiawei666/` scope 下 |
| `E409` / 版本已存在 | 该版本不可复用，升 patch 后重新构建发布 |
| 平台子包漏发或版本不一致 | 重新运行 `./scripts/build-npm.sh`，再重跑发布脚本（会跳过已发布的） |
| 安装后提示未找到平台子包 | 主包 `optionalDependencies` 与子包版本不一致，或用户平台不在 6 个目标内 |
| Windows 报 `bash was not found` | 安装 Git Bash 或 WSL，并确保 `bash` 在 PATH 中 |

## 不要做

- 不改历史迁移、不跳过测试、不用 `--force` 发布。
- 不把 token、`.npmrc` 内容或完整环境变量打进仓库和聊天回复。
- 不在未确认版本和 scope 的情况下发布；npm 版本号不可回收。
