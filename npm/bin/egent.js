#!/usr/bin/env node
'use strict'

// egent 的 npm 启动器：按当前平台找到预编译二进制并原样转发参数和退出码。
// 二进制放在平台子包中，主包只负责解析路径和转发进程。

const { spawn } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')

// PLATFORM_PACKAGES 把 Node 平台标识映射到平台子包名称。
const PLATFORM_PACKAGES = {
  'darwin-arm64': '@jiawei666/egent-darwin-arm64',
  'darwin-x64': '@jiawei666/egent-darwin-x64',
  'linux-arm64': '@jiawei666/egent-linux-arm64',
  'linux-x64': '@jiawei666/egent-linux-x64',
  'win32-arm64': '@jiawei666/egent-win32-arm64',
  'win32-x64': '@jiawei666/egent-win32-x64',
}

// packageNameFor 返回平台对应的子包名称，未支持时返回 undefined。
function packageNameFor(platform, arch) {
  return PLATFORM_PACKAGES[`${platform}-${arch}`]
}

// binaryNameFor 返回平台子包中的二进制文件名。
function binaryNameFor(platform) {
  return platform === 'win32' ? 'egent.exe' : 'egent'
}

// resolveBinary 返回当前平台二进制文件的绝对路径。
function resolveBinary(platform, arch) {
  const packageName = packageNameFor(platform, arch)
  if (!packageName) {
    throw new Error(
      `egent 暂不支持当前平台 ${platform}-${arch}；` +
        '支持 macOS、Linux、Windows 的 x64 与 arm64，也可改用 go install 安装。',
    )
  }

  let packageJson
  try {
    packageJson = require.resolve(`${packageName}/package.json`, {
      paths: [path.resolve(__dirname, '..')],
    })
  } catch (error) {
    throw new Error(
      `未找到当前平台的二进制子包 ${packageName}；` +
        '请重新安装 npm install -g @jiawei666/egent',
    )
  }

  const binary = path.join(
    path.dirname(packageJson),
    'bin',
    binaryNameFor(platform),
  )
  if (!fs.existsSync(binary)) {
    throw new Error(`平台子包 ${packageName} 中缺少二进制文件 ${binary}`)
  }
  return binary
}

// forwardSignals 在类 Unix 系统上把信号转发给子进程。
//
// Windows 的 Ctrl+C 由控制台直接投递给同一进程组，重复转发会收到两次中断。
function forwardSignals(child, platform) {
  if (platform === 'win32') {
    return
  }
  for (const signal of ['SIGINT', 'SIGTERM']) {
    process.on(signal, () => child.kill(signal))
  }
}

// main 启动二进制，并把退出码和标准流透传给父进程。
function main() {
  let binary
  try {
    binary = resolveBinary(process.platform, process.arch)
  } catch (error) {
    console.error(`egent: ${error.message}`)
    console.error('可尝试重新安装：npm install -g @jiawei666/egent')
    process.exit(1)
  }

  const child = spawn(binary, process.argv.slice(2), { stdio: 'inherit' })
  forwardSignals(child, process.platform)

  child.on('error', (error) => {
    console.error(`egent: 启动二进制失败: ${error.message}`)
    process.exit(1)
  })
  child.on('exit', (code, signal) => {
    if (signal) {
      const number = os.constants.signals[signal] || 0
      process.exit(128 + number)
    }
    process.exit(code === null ? 1 : code)
  })
}

if (require.main === module) {
  main()
}

module.exports = { packageNameFor, binaryNameFor }
