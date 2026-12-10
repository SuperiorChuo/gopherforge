import { Capacitor } from '@capacitor/core'
import { App } from '@capacitor/app'
import { StatusBar, Style } from '@capacitor/status-bar'

export function isNativeApp(): boolean {
  return Capacitor.isNativePlatform()
}

export async function syncNativeStatusBar(mode: 'light' | 'dark'): Promise<void> {
  if (!isNativeApp()) return
  try {
    await StatusBar.setStyle({ style: mode === 'dark' ? Style.Dark : Style.Light })
    if (Capacitor.getPlatform() === 'android') {
      await StatusBar.setBackgroundColor({ color: mode === 'dark' ? '#0a0b14' : '#f8fafc' })
    }
  } catch {
    /* 部分壳环境不支持动态状态栏时静默降级 */
  }
}

export async function getNativeAppInfo(): Promise<{ name: string; version: string; build: string } | null> {
  if (!isNativeApp()) return null
  try {
    const info = await App.getInfo()
    return { name: info.name, version: info.version, build: info.build }
  } catch {
    return null
  }
}

export function attachNativeAppListeners(handlers: {
  onBackButton: () => void
  onDeepLink: (url: string) => void
}): () => void {
  if (!isNativeApp()) return () => {}
  let disposed = false
  const handles: Array<{ remove: () => Promise<void> }> = []

  void App.addListener('backButton', () => {
    if (!disposed) handlers.onBackButton()
  }).then((h) => {
    if (disposed) void h.remove()
    else handles.push(h)
  })

  void App.addListener('appUrlOpen', (ev) => {
    if (!disposed && ev?.url) handlers.onDeepLink(ev.url)
  }).then((h) => {
    if (disposed) void h.remove()
    else handles.push(h)
  })

  return () => {
    disposed = true
    handles.forEach((h) => {
      void h.remove()
    })
  }
}
