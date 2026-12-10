import { useRef, type KeyboardEvent, type ReactNode } from 'react'

export type GlassSegmentedOption<T extends string | number> =
  | T
  | {
      value: T
      label: ReactNode
      icon?: ReactNode
      'aria-label'?: string
    }

export type GlassSegmentedProps<T extends string | number> = {
  id?: string
  options: readonly GlassSegmentedOption<T>[]
  value?: T
  onChange?: (value: T) => void
  'aria-label'?: string
  size?: 'sm' | 'md' | 'lg'
  block?: boolean
  disabled?: boolean
  className?: string
  highlightClassName?: string
}

const SIZE_CLASSES: Record<'sm' | 'md' | 'lg', string> = {
  sm: 'h-7 px-3 text-xs gap-1.5 [&_svg]:size-3.5',
  md: 'h-8 px-3.5 text-[13px] gap-1.5 [&_svg]:size-4',
  lg: 'h-10 px-4 text-sm gap-2 [&_svg]:size-4',
}

/**
 * 控制台分段切换统一封装（轻量纯 CSS 光学胶囊实现，零 WebGL2 / 零 Canvas / 零首帧 DOM 快照开销）：
 * 保留完整 WAI-ARIA radiogroup 键盘无障碍导航（方向键/Home/End）与 DESIGN.md 蓝紫双强调视觉，
 * 避免 25+ 业务与监控页切页挂载时触发多画布创建与主线程阻塞。
 */
export default function GlassSegmented<T extends string | number>({
  id,
  options,
  value,
  onChange,
  'aria-label': ariaLabel = 'View switcher',
  size = 'sm',
  block = false,
  disabled = false,
  className = '',
  highlightClassName = 'bg-white shadow-xs dark:bg-indigo-600',
}: GlassSegmentedProps<T>) {
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([])

  const normalized = options.map((item) => {
    if (typeof item === 'object' && item !== null && 'value' in item) {
      return {
        raw: item.value,
        key: String(item.value),
        label: item.label,
        icon: item.icon,
        ariaLabel: item['aria-label'],
      }
    }
    return {
      raw: item,
      key: String(item),
      label: String(item),
      icon: undefined,
      ariaLabel: undefined,
    }
  })

  const valueKey = value !== undefined && value !== null ? String(value) : null
  const activeIndex = normalized.findIndex((item) => item.key === valueKey)

  const selectIndex = (index: number) => {
    if (disabled || index < 0 || index >= normalized.length) return
    const target = normalized[index]
    if (target.key !== valueKey) {
      onChange?.(target.raw)
    }
    itemRefs.current[index]?.focus()
  }

  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (disabled || normalized.length === 0) return
    const cur = activeIndex >= 0 ? activeIndex : 0
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') {
      event.preventDefault()
      selectIndex((cur + 1) % normalized.length)
    } else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') {
      event.preventDefault()
      selectIndex((cur - 1 + normalized.length) % normalized.length)
    } else if (event.key === 'Home') {
      event.preventDefault()
      selectIndex(0)
    } else if (event.key === 'End') {
      event.preventDefault()
      selectIndex(normalized.length - 1)
    }
  }

  return (
    <div
      id={id}
      role="radiogroup"
      aria-label={ariaLabel}
      aria-disabled={disabled || undefined}
      onKeyDown={handleKeyDown}
      className={[
        'glass-segmented-control relative isolate inline-flex items-center gap-1 rounded-full bg-black/[0.05] p-1 dark:bg-white/[0.08]',
        block ? 'glass-segmented-block flex w-full' : '',
        disabled ? 'pointer-events-none opacity-55 select-none' : '',
        className,
      ]
        .filter(Boolean)
        .join(' ')}
    >
      {normalized.map((item, idx) => {
        const selected = item.key === valueKey
        const tabIndex = disabled ? -1 : selected || (activeIndex === -1 && idx === 0) ? 0 : -1
        return (
          <button
            key={item.key}
            ref={(el) => {
              itemRefs.current[idx] = el
            }}
            type="button"
            role="radio"
            aria-checked={selected}
            aria-label={item.ariaLabel}
            disabled={disabled}
            tabIndex={tabIndex}
            onClick={() => {
              if (!disabled && item.key !== valueKey) {
                onChange?.(item.raw)
              }
            }}
            className={[
              'glass-segmented-item relative inline-flex cursor-pointer items-center justify-center rounded-full border-0 bg-transparent font-semibold whitespace-nowrap outline-none select-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-[#3291FF] [&_svg]:shrink-0',
              SIZE_CLASSES[size],
              selected
                ? 'is-selected text-neutral-900 dark:text-white'
                : 'text-neutral-500 hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-white',
            ].join(' ')}
          >
            {selected && (
              <span
                aria-hidden="true"
                data-glass-highlight=""
                className={`glass-segmented-pill absolute inset-0 rounded-full ${highlightClassName}`}
              />
            )}
            {item.icon && <span className="relative z-10 flex">{item.icon}</span>}
            {item.label !== undefined && item.label !== null && item.label !== '' && (
              <span className="relative z-10">{item.label}</span>
            )}
          </button>
        )
      })}
    </div>
  )
}
