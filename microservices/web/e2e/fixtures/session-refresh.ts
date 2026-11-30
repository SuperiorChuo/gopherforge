import type { Page, Route } from '@playwright/test'

// Separate page startup from the timed refresh assertions. Both tabs must already
// have an expired request in flight when the fixture sends the two 401 responses.
export function holdExpiredRequests() {
  const pages = new Set<Page>()
  const arrived = Promise.withResolvers<void>()
  const release = Promise.withResolvers<void>()
  return {
    bothRequested: arrived.promise,
    release: release.resolve,
    hold(route: Route) {
      pages.add(route.request().frame().page())
      if (pages.size === 2) arrived.resolve()
      return release.promise
    },
  }
}
