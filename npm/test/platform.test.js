'use strict'

// 启动器的平台映射单元测试，使用 Node 内置测试运行器：
// node --test npm/test/

const test = require('node:test')
const assert = require('node:assert/strict')

const { packageNameFor, binaryNameFor } = require('../bin/egent.js')

// TestPlatformPackagesCoverReleaseTargets 验证六个发布目标都有对应子包。
test('平台映射覆盖全部发布目标', () => {
  const expected = {
    'darwin-arm64': '@jiawei666/egent-darwin-arm64',
    'darwin-x64': '@jiawei666/egent-darwin-x64',
    'linux-arm64': '@jiawei666/egent-linux-arm64',
    'linux-x64': '@jiawei666/egent-linux-x64',
    'win32-arm64': '@jiawei666/egent-win32-arm64',
    'win32-x64': '@jiawei666/egent-win32-x64',
  }
  for (const [key, name] of Object.entries(expected)) {
    const [platform, arch] = key.split('-')
    assert.equal(packageNameFor(platform, arch), name)
  }
})

// TestBinaryNameByPlatform 验证 Windows 使用 exe 后缀。
test('Windows 使用 exe 后缀', () => {
  assert.equal(binaryNameFor('win32'), 'egent.exe')
  assert.equal(binaryNameFor('darwin'), 'egent')
  assert.equal(binaryNameFor('linux'), 'egent')
})

// TestUnsupportedPlatform 验证未支持的平台返回 undefined。
test('未支持平台返回 undefined', () => {
  assert.equal(packageNameFor('freebsd', 'x64'), undefined)
  assert.equal(packageNameFor('darwin', 'ia32'), undefined)
})
