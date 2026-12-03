'use strict'

// postinstall 钩子的单元测试：node --test npm/test/

const test = require('node:test')
const assert = require('node:assert/strict')
const path = require('node:path')

const { configPath, launcherPath, main } = require('../scripts/postinstall.js')

// fakeLog 收集钩子写出的日志，避免测试输出污染终端。
function fakeLog() {
  const lines = []
  return {
    lines,
    log: (message) => lines.push(String(message)),
    warn: (message) => lines.push(String(message)),
  }
}

// TestConfigPathUsesHome 验证配置文件定位到 ~/.egent/config.json。
test('配置路径固定在 home 下的 .egent 目录', () => {
  assert.equal(configPath('/home/example'), '/home/example/.egent/config.json')
})

// TestLauncherPathPointsToBin 验证钩子复用主包启动器。
test('钩子复用主包启动器', () => {
  assert.equal(path.basename(launcherPath()), 'egent.js')
  assert.ok(launcherPath().endsWith(path.join('bin', 'egent.js')))
})

// TestSkipsWhenConfigExists 验证已存在配置时不调用二进制、不改动文件。
test('已有配置时只保留原文件', () => {
  const log = fakeLog()
  let called = false
  const status = main({
    home: '/home/example',
    exists: () => true,
    spawn: () => {
      called = true
      return { status: 0, stdout: '', stderr: '' }
    },
    log,
  })

  assert.equal(status, 0)
  assert.equal(called, false)
  assert.match(log.lines.join('\n'), /保留已有配置/)
})

// TestPrintsTemplateHintWhenCreated 验证创建成功时转述二进制的提示。
test('创建成功时输出填写指引', () => {
  const log = fakeLog()
  const status = main({
    home: '/home/example',
    exists: () => false,
    spawn: () => ({
      status: 0,
      stdout: 'wrote config template to /home/example/.egent/config.json\n',
      stderr: '',
    }),
    log,
  })

  assert.equal(status, 0)
  assert.match(log.lines.join('\n'), /wrote config template/)
})

// TestDoesNotFailInstall 验证子进程失败时仍然返回 0，不阻断 npm install。
test('创建失败不阻断安装', () => {
  const log = fakeLog()
  const status = main({
    home: '/home/example',
    exists: () => false,
    spawn: () => ({ status: 1, stdout: '', stderr: 'boom' }),
    log,
  })

  assert.equal(status, 0)
  assert.match(log.lines.join('\n'), /egent config init/)
})
