type DomSnapshotModule = typeof import('./dom-snapshot')

let mod: DomSnapshotModule | null = null
let loading: Promise<DomSnapshotModule> | null = null

/**
 * Lazily loads dom-snapshot (~38KB) on first clear-glass refraction/reflection
 * paint so tinted glass controls (MainLayout header pills, login buttons) never
 * pay its download/parse cost on first paint.
 */
export function getDomSnapshot(onReady?: () => void): DomSnapshotModule | null {
  if (mod) return mod
  if (!loading) {
    loading = import('./dom-snapshot').then((m) => {
      mod = m
      return m
    })
  }
  if (onReady) {
    void loading.then(() => onReady())
  }
  return null
}
