import { createRoot } from 'react-dom/client'
import { Provider } from 'react-redux'
import { store } from '../../src/store'
import '../../src/i18n/init'
import AgentKernelPage from '../../src/pages/ai/agents'
import RunEvents from '../../src/pages/ai/agents/run-events'
import type { AgentRunDetails } from '../../src/api/ai/agent'

declare global {
  interface Window {
    __agentFixture: { kind: 'detail'; permissions: string[] } | { kind: 'events'; details: AgentRunDetails }
    renderEvents: (details: AgentRunDetails) => void
  }
}

const root = createRoot(document.getElementById('root')!)
const fixture = window.__agentFixture
if (fixture.kind === 'events') {
  window.renderEvents = details => root.render(<RunEvents details={details} />)
  window.renderEvents(fixture.details)
} else {
  store.dispatch({ type: 'auth/login/fulfilled', payload: { user: { permissions: fixture.permissions } } })
  root.render(<Provider store={store}><AgentKernelPage /></Provider>)
}
