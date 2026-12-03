'use strict'

// egent 的安装后钩子：npm 装完就创建 ~/.egent/config.json 模板，并提示下一步。
//
// 模板内容、文件权限 0600、目录权限 0700 都由二进制里的 config init 负责，
// 这里只负责触发、容错和提示，不在 JavaScript 侧重复一份配置结构。

const { spawnSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')

// postinstallTimeoutMs 限制子进程时长，避免安装过程被卡死。
const postinstallTimeoutMs = 30 * 1000

// configPath 返回用户配置文件的默认位置。
function configPath(home = os.homedir()) {
  return path.join(home, '.egent', 'config.json')
}

// launcherPath 返回主包启动器路径。
function launcherPath() {
  return path.join(__dirname, '..', 'bin', 'egent.js')
}

// main 在安装后创建配置模板。
//
// 任何失败都只打印提示并返回 0：npm install 已经装好了二进制，配置缺失应该
// 由用户手动补，不应该让整个安装失败。
function main(options = {}) {
  const {
    home = os.homedir(),
    exists = fs.existsSync,
    spawn = spawnSync,
    execPath = process.execPath,
    log = console,
  } = options

  const target = configPath(home)
  if (exists(target)) {
    log.log(`egent: 保留已有配置 ${target}`)
    return 0
  }

  const result = spawn(execPath, [launcherPath(), 'config', 'init'], {
    encoding: 'utf8',
    timeout: postinstallTimeoutMs,
  })

  if (result.status === 0) {
    log.log(String(result.stdout || '').trim())
    return 0
  }

  log.warn('egent: 自动创建配置失败，请手动运行 `egent config init`')
  const detail = String(result.stderr || '').trim()
  if (detail) {
    log.warn(detail)
  }
  return 0
}

if (require.main === module) {
  process.exit(main())
}

module.exports = { configPath, launcherPath, main, postinstallTimeoutMs }
