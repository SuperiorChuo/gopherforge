import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import Reporter, { requiredCases, requiredProjects } from '../e2e/agent-components.reporter.ts'

function cases() {
  return requiredProjects.flatMap(project => requiredCases.map(id => ({
    title: `[${id}] fixture`, parent: { project: () => ({ name: project }) },
    expectedStatus: 'passed', results: [{ status: 'passed' }],
  })))
}
async function verdict(tests, status = 'passed') {
  const reporter = new Reporter()
  reporter.onBegin({}, { allTests: () => tests })
  return (await reporter.onEnd({ status })).status
}

test('Agent browser verification requires every case on both viewports', async () => {
  assert.equal(await verdict(cases()), 'passed')
  assert.equal(await verdict([]), 'failed')
  assert.equal(await verdict(cases().slice(1)), 'failed')
  assert.equal(await verdict(cases().filter(t => t.parent.project().name === requiredProjects[0])), 'failed')
})

test('skipped, expected failures, retries and duplicate identities cannot pass', async () => {
  for (const mutate of [
    list => { list[0].results[0].status = 'skipped' },
    list => { list[0].expectedStatus = 'failed' },
    list => { list[0].results = [{ status: 'failed' }, { status: 'passed' }] },
    list => { list[0] = list[1] },
    list => { list[0].title = '[unknown] fixture' },
  ]) {
    const list = cases()
    mutate(list)
    assert.equal(await verdict(list), 'failed')
  }
})

test('the reporter cannot mask an overall failure or interruption', async () => {
  for (const status of ['failed', 'interrupted', 'timedout']) assert.equal(await verdict(cases(), status), status)
})

test('ordinary CI runs the dedicated browser command and preserves failure evidence', async () => {
  const workflow = readFileSync(new URL('../../../.github/workflows/ci.yml', import.meta.url), 'utf8')
  const match = /^  agent-components:\n([\s\S]*?)(?=^  [\w-]+:|(?![\s\S]))/m.exec(workflow)
  assert.ok(match, 'missing Agent component job')
  const block = match[1]
  for (const required of ['npm ci', 'playwright install --with-deps chromium', 'npm run test:agent-components',
    'if: always()', 'include-hidden-files: true', '.agent-components/runs/']) {
    assert.ok(block.includes(required), required)
  }
  assert.doesNotMatch(block, /continue-on-error:|^    if:/m)
})
