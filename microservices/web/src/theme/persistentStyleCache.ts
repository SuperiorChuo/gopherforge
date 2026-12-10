import { createCache } from '@ant-design/cssinjs'

const ATTR_TOKEN = 'data-token-hash'
const CSS_IN_JS_INSTANCE = '__cssinjs_instance__'

type StyleCache = ReturnType<typeof createCache>

/**
 * 持久化 Ant Design CSS-in-JS 缓存，解决路由切换时组件卸载触发样式驱逐与 Stylis 重编译卡顿：
 *
 * 默认 CacheEntity 在页面卸载后，若某组件（Table/Form/Tag/Select/Pagination 等）的引用计数归零，
 * 会删除其缓存条目并移除 cssVar <style> 标签；下次切回同类页面时重新执行 mergeToken -> parseStyle
 * -> stylis.compile -> head.insertBefore，引发大量脚本阻塞与全文档样式重算。
 *
 * 这里对 `style%`（组件 CSS 规则，纯 var(--ant-*) 驱动、暗/亮主题共用）与当前主题的 `cssVar%`
 * 在首次写入时施加 +1 常驻引用，确保路由切换永不驱逐；仅在显式切换暗/亮主题时调用
 * `flushCssVars()` 清理旧主题的 `cssVar%` 缓存与对应 DOM 标签，保证主题切换零残留。
 */
export interface PersistentStyleCache {
  cache: StyleCache
  flushCssVars: () => void
}

const PINNED_PREFIXES = ['style%', 'cssVar%'] as const

function shouldPin(keyPathStr: string): boolean {
  return PINNED_PREFIXES.some((prefix) => keyPathStr.startsWith(prefix))
}

export function createPersistentStyleCache(): PersistentStyleCache {
  const cache = createCache()
  const rawOpUpdate = cache.opUpdate.bind(cache)

  cache.opUpdate = (keyPathStr, valueFn) => {
    const existed = cache.opGet(keyPathStr) !== null
    rawOpUpdate(keyPathStr, (prevValue) => {
      const nextValue = valueFn(prevValue)
      if (!existed && nextValue && Array.isArray(nextValue) && shouldPin(keyPathStr)) {
        const [times = 0, payload] = nextValue as [number, unknown]
        return [times + 1, payload] as typeof nextValue
      }
      return nextValue
    })
  }

  const flushCssVars = () => {
    const internalCache = (cache as unknown as {
      cache?: Map<string, unknown>
      updateTimes?: Map<string, number>
    })
    if (internalCache.cache) {
      for (const key of Array.from(internalCache.cache.keys())) {
        if (key.startsWith('cssVar%')) {
          internalCache.cache.delete(key)
          internalCache.updateTimes?.delete(key)
        }
      }
    }
    if (typeof document !== 'undefined') {
      const styles = document.querySelectorAll(`style[${ATTR_TOKEN}]`)
      styles.forEach((style) => {
        const owner = (style as unknown as Record<string, unknown>)[CSS_IN_JS_INSTANCE]
        if (owner === cache.instanceId) {
          style.parentNode?.removeChild(style)
        }
      })
    }
  }

  return { cache, flushCssVars }
}
