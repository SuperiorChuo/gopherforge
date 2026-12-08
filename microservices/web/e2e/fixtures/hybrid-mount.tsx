import { createRoot } from 'react-dom/client'
import { Provider } from 'react-redux'
import { MemoryRouter } from 'react-router-dom'
import { App } from 'antd'
import { store } from '../../src/store'
import '../../src/i18n/init'
import '../../src/styles/im-desk.css'
import FeedbackBridge from '../../src/utils/feedback'
import RunDrawer from '../../src/pages/ai/agents/run-drawer'
import AiKnowledgePage from '../../src/pages/ai/knowledge'

declare global {
  interface Window {
    __hybridFixture?: { kind: 'run'; runId: number } | { kind: 'knowledge'; permissions?: string[] }
  }
}

const fixture = window.__hybridFixture
if (fixture) {
  const permissions = fixture.kind === 'knowledge'
    ? (fixture.permissions ?? ['ai:kb:write'])
    : ['ai:agent:list']
  store.dispatch({ type: 'auth/login/fulfilled', payload: { user: { permissions } } })
  const root = createRoot(document.getElementById('root')!)
  root.render(
    <Provider store={store}>
      <App>
        <FeedbackBridge />
        <MemoryRouter>
          {fixture.kind === 'run'
            ? <RunDrawer runId={fixture.runId} open onClose={() => {}} />
            : <AiKnowledgePage />}
        </MemoryRouter>
      </App>
    </Provider>,
  )
}
