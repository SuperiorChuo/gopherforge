import type { FullResult, Reporter, Suite, TestCase } from '@playwright/test/reporter'

export const requiredCases = [
  'detail-race', 'detail-switch', 'model-retry', 'detail-retry', 'detail-late-failure',
  'read-only-controls', 'events-tail', 'events-retry', 'network-isolation',
]
export const requiredProjects = ['chromium-desktop', 'chromium-mobile']

export default class AgentComponentsReporter implements Reporter {
  private tests: TestCase[] = []

  onBegin(_config: unknown, suite: Suite) { this.tests = suite.allTests() }

  async onEnd(result: FullResult): Promise<{ status: FullResult['status'] }> {
    const expected = new Set(requiredProjects.flatMap(project => requiredCases.map(id => `${project}::${id}`)))
    const seen = new Set<string>()
    let passed = 0
    for (const test of this.tests) {
      const id = /^\[([^\]]+)\]/.exec(test.title)?.[1]
      const key = `${test.parent.project()?.name}::${id}`
      if (!expected.has(key) || seen.has(key)) continue
      seen.add(key)
      if (test.expectedStatus === 'passed' && test.results.length === 1 && test.results[0].status === 'passed') passed++
    }
    const complete = result.status === 'passed' && this.tests.length === expected.size
      && seen.size === expected.size && passed === expected.size
    console.log(`Agent component results: ${passed}/${expected.size} required cases passed; verification=${complete ? 'PASSED' : 'FAILED'}`)
    return { status: complete ? 'passed' : result.status === 'passed' ? 'failed' : result.status }
  }
}
