import type { ReactNode } from 'react'
import { GlassTabs, type GlassTabOption } from '@/components/liquid-glass'
import { useThemeMode } from '@/theme/ThemeContext'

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

/**
 * 控制台分段切换统一封装：基于 liquid-glass GlassTabs，
 * 自动按主题重挂（避免暗/亮切换测色滞后），支持 Form.Item 受控注入与禁用态，
 * 并遵循 DESIGN.md 蓝紫双强调与紧凑尺寸规范。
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
  const { mode } = useThemeMode()

  const normalized: Array<{ raw: T; key: string; option: GlassTabOption<string> }> = options.map((item) => {
    if (typeof item === 'object' && item !== null && 'value' in item) {
      const key = String(item.value)
      return {
        raw: item.value,
        key,
        option: {
          value: key,
          label: item.label,
          icon: item.icon,
          'aria-label': item['aria-label'],
        },
      }
    }
    const key = String(item)
    return {
      raw: item,
      key,
      option: {
        value: key,
        label: key,
      },
    }
  })

  const valueKey = value !== undefined && value !== null ? String(value) : null

  const tabs = (
    <GlassTabs<string>
      key={mode}
      aria-label={ariaLabel}
      size={size}
      value={valueKey}
      onValueChange={(nextKey) => {
        if (disabled) return
        const match = normalized.find((n) => n.key === nextKey)
        if (match) onChange?.(match.raw)
      }}
      highlightClassName={highlightClassName}
      options={normalized.map((n) => n.option)}
      className={[
        'glass-segmented-control',
        block ? 'glass-segmented-block flex w-full' : '',
        disabled ? 'pointer-events-none opacity-55 select-none' : '',
        className,
      ]
        .filter(Boolean)
        .join(' ')}
    />
  )

  if (!id && !disabled) return tabs

  return (
    <span
      id={id}
      aria-disabled={disabled || undefined}
      onKeyDownCapture={
        disabled
          ? (event) => {
              event.preventDefault()
              event.stopPropagation()
            }
          : undefined
      }
      className={block ? 'block w-full' : 'inline-flex max-w-full'}
    >
      {tabs}
    </span>
  )
}
