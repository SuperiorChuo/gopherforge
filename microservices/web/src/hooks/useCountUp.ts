import { useEffect, useRef, useState } from 'react'

/**
 * 数字滚动动画：从上一个值缓动到新值（easeOutCubic）。
 * - 首帧即有值（例如 SWR 缓存命中切回仪表盘/监控页）时直接展示目标值，零 RAF 与零重排。
 * - 动画期间仅在四舍五入后的整数发生变化时触发 setState，避免小数值 40+ 次空转重渲染。
 * - 尊重系统"减少动态效果"设置，此时直接跳到目标值。
 */
export function useCountUp(target: number, duration = 320): number {
  const reducedMotion =
    typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
  const [display, setDisplay] = useState(target)
  const fromRef = useRef(target)
  const lastShownRef = useRef(target)
  const rafRef = useRef(0)

  useEffect(() => {
    if (reducedMotion || fromRef.current === target) {
      fromRef.current = target
      lastShownRef.current = target
      return
    }
    const from = fromRef.current
    const start = performance.now()
    cancelAnimationFrame(rafRef.current)

    const tick = (now: number) => {
      const p = Math.min((now - start) / duration, 1)
      const eased = 1 - Math.pow(1 - p, 3)
      const value = Math.round(from + (target - from) * eased)
      if (value !== lastShownRef.current) {
        lastShownRef.current = value
        setDisplay(value)
      }
      if (p < 1) {
        rafRef.current = requestAnimationFrame(tick)
      } else {
        fromRef.current = target
      }
    }
    rafRef.current = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(rafRef.current)
  }, [target, duration, reducedMotion])

  return reducedMotion ? target : display
}
