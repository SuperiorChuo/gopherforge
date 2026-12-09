import type { HTMLAttributes, ReactNode } from 'react'
import { Tabs, type TabsProps } from 'antd'

export type TabbedPageShellProps = Omit<TabsProps, 'className'> & {
  className?: string
  tabsClassName?: string
  header?: ReactNode
  wrapperProps?: Omit<HTMLAttributes<HTMLDivElement>, 'className' | 'children'>
}

/**
 * DESIGN.md 四大标准原型之一：多页签模块统一外壳。
 * 避免用 ListPageShell / 外层 Card 再包裹 Tabs 造成卡片套卡片，各 TabPane 内部各自承载清爽的平层内容。
 */
export default function TabbedPageShell({
  className,
  tabsClassName,
  header,
  wrapperProps,
  ...tabsProps
}: TabbedPageShellProps) {
  return (
    <div
      {...wrapperProps}
      className={['page-list', 'tabbed-page-shell', className].filter(Boolean).join(' ')}
    >
      {header}
      <Tabs
        {...tabsProps}
        className={['page-tabs', tabsClassName].filter(Boolean).join(' ')}
      />
    </div>
  )
}
