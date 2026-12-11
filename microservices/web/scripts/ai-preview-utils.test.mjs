import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildHtmlPreviewSrcDoc,
  buildJsRunnerSrcDoc,
  buildSvgPreviewSrcDoc,
  detectCodePreviewKind,
  isHtmlComplete,
  isSafeImageSrc,
  isSvgComplete,
  parseCsvPreview,
  parseMarkdownBlocks,
} from '../src/components/common/aiPreviewUtils.ts'

test('isSafeImageSrc allowlists internal AI images, https, and raster data URIs only', () => {
  assert.equal(isSafeImageSrc('/api/v1/ai/images/abcdef0123456789'), true)
  assert.equal(isSafeImageSrc('https://cdn.example.com/cat.png'), true)
  assert.equal(isSafeImageSrc('data:image/png;base64,iVBORw0KGgo='), true)

  assert.equal(isSafeImageSrc('javascript:alert(1)'), false)
  assert.equal(isSafeImageSrc('data:text/html;base64,PHNjcmlwdD4='), false)
  assert.equal(isSafeImageSrc('data:image/svg+xml;base64,PHN2Zz4='), false)
  assert.equal(isSafeImageSrc('/api/v1/ai/images/../../etc/passwd'), false)
})

test('detectCodePreviewKind identifies SVG, HTML, JS, CSV, and ignores backend code', () => {
  assert.equal(detectCodePreviewKind('svg', '<svg viewBox="0 0 100 100"></svg>'), 'svg')
  assert.equal(detectCodePreviewKind('xml', '<svg xmlns="http://www.w3.org/2000/svg"></svg>'), 'svg')
  assert.equal(detectCodePreviewKind('html', '<div>Hello</div>'), 'html')
  assert.equal(detectCodePreviewKind('js', 'console.log(42)'), 'js')
  assert.equal(detectCodePreviewKind('csv', 'a,b\n1,2'), 'csv')
  assert.equal(detectCodePreviewKind('go', 'package main'), null)
  assert.equal(isSvgComplete('<svg></svg>'), true)
  assert.equal(isSvgComplete('<svg><circle/>'), false)
  assert.equal(isHtmlComplete('<div>Hello world</div>', true), true)
})

test('parseMarkdownBlocks parses standalone images, fenced SVG, and raw SVG blocks', () => {
  const md = [
    '![小橘猫](/api/v1/ai/images/cat01)',
    '',
    '```svg',
    '<svg viewBox="0 0 10 10"><circle cx="5" cy="5" r="4"/></svg>',
    '```',
    '',
    '<svg width="20" height="20">',
    '  <rect width="20" height="20"/>',
    '</svg>',
  ].join('\n')

  const blocks = parseMarkdownBlocks(md)
  assert.equal(blocks.length, 3)
  assert.equal(blocks[0].type, 'image')
  assert.equal(blocks[0].imageUrl, '/api/v1/ai/images/cat01')
  assert.equal(blocks[0].imageAlt, '小橘猫')
  assert.equal(blocks[1].type, 'code')
  assert.equal(blocks[1].lang, 'svg')
  assert.equal(blocks[1].closed, true)
  assert.equal(blocks[2].type, 'code')
  assert.equal(blocks[2].lang, 'svg')
  assert.equal(blocks[2].closed, true)
})

test('sandbox preview builders normalize SVG and escape script tags safely', () => {
  const svgDoc = buildSvgPreviewSrcDoc('<svg viewBox="0 0 10 10"></svg>', 'dark')
  assert.match(svgDoc, /xmlns="http:\/\/www\.w3\.org\/2000\/svg"/)
  assert.match(svgDoc, /background:#0b0f1c/)

  const htmlDoc = buildHtmlPreviewSrcDoc('<h1>Hi</h1>', 'tok-1')
  assert.match(htmlDoc, /gf-preview-console/)
  assert.match(htmlDoc, /tok-1/)

  const jsDoc = buildJsRunnerSrcDoc('console.log("</script>")', 'tok-2')
  assert.doesNotMatch(jsDoc, /console\.log\("<\/script>"\)/)
  assert.match(jsDoc, /<\\\/script>/)

  const csv = parseCsvPreview('name,score\n"Alice, Jr",98\nBob,87')
  assert.deepEqual(csv.header, ['name', 'score'])
  assert.deepEqual(csv.rows, [['Alice, Jr', '98'], ['Bob', '87']])
})
