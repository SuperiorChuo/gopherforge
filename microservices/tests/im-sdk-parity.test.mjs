import assert from 'node:assert/strict'
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

const microservicesRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')

function listSourceFiles(dir) {
  return readdirSync(dir)
    .filter((f) => f.endsWith('.ts') && !f.endsWith('.test.ts'))
    .sort()
}

test('@gopherforge/im-sdk-core 与 @gopherforge/im-sdk-react 源码在 web/src/lib/im-sdk 零漂移', () => {
  for (const pkg of ['core', 'react']) {
    const sdkDir = path.join(microservicesRoot, 'sdk/im/packages', pkg, 'src')
    const webDir = path.join(microservicesRoot, 'web/src/lib/im-sdk', pkg)
    assert.ok(existsSync(webDir), `missing synced web sdk dir: ${webDir}`)
    const sdkFiles = listSourceFiles(sdkDir)
    const webFiles = listSourceFiles(webDir)
    assert.deepEqual(webFiles, sdkFiles, `file list mismatch for ${pkg}`)
    for (const file of sdkFiles) {
      const a = readFileSync(path.join(sdkDir, file), 'utf8')
      const b = readFileSync(path.join(webDir, file), 'utf8')
      assert.equal(b, a, `drift detected in ${pkg}/${file}; run 'cd microservices/sdk/im && npm run build'`)
    }
  }
})

test('访客组件 frame.html 加载 SDK 构建产物 widget-frame.js 且不再内联巨石脚本', () => {
  const widgetDir = path.join(microservicesRoot, 'services/im/web-widget')
  const frameHtml = readFileSync(path.join(widgetDir, 'frame.html'), 'utf8')
  const bundlePath = path.join(widgetDir, 'widget-frame.js')

  assert.match(frameHtml, /id="goadmin-im-widget-root"/)
  assert.match(frameHtml, /<script\s+src="\.\/widget-frame\.js"\s+defer><\/script>/)
  assert.ok(frameHtml.split('\n').length < 200, 'frame.html should stay a thin declarative shell')
  assert.ok(existsSync(bundlePath), 'missing built widget-frame.js bundle')
  assert.ok(statSync(bundlePath).size > 5000, 'widget-frame.js bundle unexpectedly small')
})
