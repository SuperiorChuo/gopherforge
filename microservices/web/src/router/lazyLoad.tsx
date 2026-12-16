import { lazy, Suspense, type ComponentType } from 'react'
import { ensureEnShards, type EnShard } from '@/i18n/init'
import RouteFallback from './RouteFallback'

export type RouteStyleLoader = () => Promise<unknown>

export function lazyLoad(
  factory: () => Promise<{ default: ComponentType }>,
  styles: RouteStyleLoader[] = [],
  i18nShards: readonly EnShard[] = [],
) {
  const needsExtra = styles.length > 0 || i18nShards.length > 0
  const Comp = lazy(
    needsExtra
      ? async () => {
          const [page] = await Promise.all([
            factory(),
            ...styles.map((loadStyle) => loadStyle()),
            i18nShards.length ? ensureEnShards(i18nShards) : Promise.resolve(),
          ])
          return page
        }
      : factory,
  )
  return (
    <Suspense fallback={<RouteFallback />}>
      <Comp />
    </Suspense>
  )
}
