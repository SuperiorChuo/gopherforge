import { memo, useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Input, Space, Tooltip } from 'antd'
import {
  ArrowsAltOutlined,
  EyeInvisibleOutlined,
  FileTextOutlined,
  FolderOutlined,
  MinusOutlined,
  PlusOutlined,
  SearchOutlined,
  ShrinkOutlined,
} from '@ant-design/icons'
import { Handle, Position, type Edge, type Node, type NodeProps } from '@xyflow/react'
import {
  collectCollapsibleIds,
  findTreeMatchesWithAncestors,
  GraphCanvas,
  layoutHybridOrgTree,
  type HybridTreeInput,
} from '@/components/canvas'
import type { Menu } from '@/types'

interface MenuMapNodeData {
  menu: Menu
  isFolder: boolean
  matched?: boolean
  onToggleCollapse?: (id: string) => void
  __layout?: {
    collapsed: boolean
    hasChildren: boolean
    hiddenDescendantCount: number
    spineOffset: number
  }
  [key: string]: unknown
}

const MenuMapNode = memo(function MenuMapNode({ id, data }: NodeProps) {
  const { t } = useTranslation()
  const payload = data as MenuMapNodeData
  const { menu, isFolder, matched, onToggleCollapse, __layout } = payload
  const isHidden = menu.hidden === 1
  const isDisabled = menu.status === 0
  const permCount = menu.permissions?.length ?? 0

  const tone = isDisabled ? 'red' : isHidden ? 'muted' : isFolder ? 'indigo' : 'blue'

  return (
    <div
      className={[
        'flow-card',
        `is-tone-${tone}`,
        matched && 'canvas-node-matched',
      ]
        .filter(Boolean)
        .join(' ')}
      style={{ position: 'relative' }}
    >
      <Handle id="top" type="target" position={Position.Top} />
      <Handle id="left" type="target" position={Position.Left} />
      <Handle id="bottom" type="source" position={Position.Bottom} />
      <Handle
        id="bottom-left"
        type="source"
        position={Position.Bottom}
        style={{ left: __layout?.spineOffset ?? 10, transform: 'none' }}
      />
      <div className="flow-card-header">
        <span className="flow-card-title" title={menu.title || menu.name}>
          <Space size={5}>
            {isFolder ? <FolderOutlined /> : <FileTextOutlined />}
            <span>{menu.title || menu.name}</span>
          </Space>
        </span>
        {isHidden && <EyeInvisibleOutlined style={{ fontSize: 12, opacity: 0.7 }} />}
      </div>
      <div className="flow-card-sub" title={menu.path}>
        {menu.path || '/'}
      </div>
      <div className="flow-card-meta">
        {permCount > 0 && <span className="flow-card-chip">{t('{{n}} 权限', { n: permCount })}</span>}
        {isHidden && <span className="flow-card-chip">{t('隐藏')}</span>}
        {isDisabled && <span className="flow-card-chip">{t('禁用')}</span>}
      </div>
      {__layout?.hasChildren && onToggleCollapse && (
        <button
          type="button"
          className={`canvas-collapse-btn ${__layout.collapsed ? 'is-collapsed' : ''}`}
          onClick={(e) => {
            e.stopPropagation()
            onToggleCollapse(id)
          }}
          aria-label={__layout.collapsed ? 'expand' : 'collapse'}
        >
          {__layout.collapsed ? (
            <>
              <PlusOutlined style={{ fontSize: 9 }} />
              <span>{__layout.hiddenDescendantCount}</span>
            </>
          ) : (
            <MinusOutlined style={{ fontSize: 9 }} />
          )}
        </button>
      )}
    </div>
  )
})

const MENU_MAP_NODE_TYPES = {
  menuNode: MenuMapNode,
}

function countMenus(list: Menu[]): number {
  let total = 0
  for (const m of list) total += 1 + (m.children?.length ? countMenus(m.children) : 0)
  return total
}

function toMenuHybridTree(nodes: Menu[]): HybridTreeInput<MenuMapNodeData>[] {
  return nodes.map((m) => {
    const kids = m.children ?? []
    const isFolder = kids.length > 0
    const hasSubFolder = kids.some((k) => (k.children?.length ?? 0) > 0)
    return {
      id: `menu:${m.id}`,
      nodeType: 'menuNode',
      width: isFolder ? 186 : 176,
      height: isFolder ? 66 : 52,
      childrenLayout: hasSubFolder ? 'horizontal' : 'vertical-spine',
      edgeVariant: m.hidden === 1 ? 'dashed' : 'solid',
      searchText: [m.title, m.name, m.path, m.component].filter(Boolean).join(' '),
      data: {
        menu: m,
        isFolder,
      },
      children: isFolder ? toMenuHybridTree(kids) : [],
    }
  })
}

interface MenuSiteMapGraphProps {
  tree: Menu[]
  loading?: boolean
  canEdit: boolean
  onSelectMenu: (menu: Menu) => void
}

export default function MenuSiteMapGraph({
  tree,
  loading = false,
  canEdit,
  onSelectMenu,
}: MenuSiteMapGraphProps) {
  const { t } = useTranslation()
  const [searchText, setSearchText] = useState('')
  const [focusNodeId, setFocusNodeId] = useState<string | null>(null)
  const [focusNonce, setFocusNonce] = useState(0)

  const rawTree = useMemo(() => toMenuHybridTree(tree), [tree])
  // 菜单节点较多（>24）时默认先收起一级目录，首屏清晰展示全部一级模块，点「+N」按需展开
  const defaultCollapsed = useMemo(() => {
    if (countMenus(tree) <= 24) return new Set<string>()
    return new Set(tree.filter((m) => (m.children?.length ?? 0) > 0).map((m) => `menu:${m.id}`))
  }, [tree])
  const [userCollapsed, setUserCollapsed] = useState<Set<string> | null>(null)
  const collapsedIds = userCollapsed ?? defaultCollapsed

  const toggleCollapse = useCallback(
    (id: string) => {
      setUserCollapsed((prev) => {
        const base = prev ?? defaultCollapsed
        const next = new Set(base)
        if (next.has(id)) next.delete(id)
        else next.add(id)
        return next
      })
    },
    [defaultCollapsed],
  )

  const searchResult = useMemo(
    () => findTreeMatchesWithAncestors(rawTree, searchText),
    [rawTree, searchText],
  )
  const matchedSet = useMemo(() => new Set(searchResult.matchedIds), [searchResult.matchedIds])

  const handleLocate = useCallback(() => {
    if (!searchResult.matchedIds.length) return
    if (searchResult.ancestorIds.length) {
      setUserCollapsed((prev) => {
        const next = new Set(prev ?? defaultCollapsed)
        for (const anc of searchResult.ancestorIds) next.delete(anc)
        return next
      })
    }
    setFocusNodeId(searchResult.matchedIds[0])
    setFocusNonce((n) => n + 1)
  }, [searchResult, defaultCollapsed])

  const { flowNodes, flowEdges } = useMemo(() => {
    const laid = layoutHybridOrgTree(rawTree, { collapsedIds, hGap: 26, vGap: 46, spineOffset: 16, spineIndent: 28 })
    return {
      flowNodes: laid.nodes.map<Node>((n) => ({
        id: n.id,
        type: n.type,
        position: n.position,
        style: { width: n.width, height: n.height },
        data: {
          ...n.data,
          matched: matchedSet.has(n.id),
          onToggleCollapse: toggleCollapse,
        },
      })),
      flowEdges: laid.edges.map<Edge>((e) => ({ ...e })),
    }
  }, [rawTree, collapsedIds, matchedSet, toggleCollapse])

  const handleNodeClick = useCallback(
    (_: React.MouseEvent, node: Node) => {
      if (!canEdit) return
      const payload = node.data as MenuMapNodeData
      onSelectMenu(payload.menu)
    },
    [canEdit, onSelectMenu],
  )

  return (
    <GraphCanvas
      nodes={flowNodes}
      edges={flowEdges}
      nodeTypes={MENU_MAP_NODE_TYPES}
      onNodeClick={handleNodeClick}
      loading={loading}
      emptyText={t('暂无菜单')}
      height="calc(100vh - 220px)"
      exportFileName="menu-sitemap"
      fitViewKey={tree.length}
      focusNodeId={focusNodeId}
      focusNonce={focusNonce}
      toolbarLeft={
        <Space size={6} wrap>
          <Input
            size="small"
            allowClear
            value={searchText}
            onChange={(e) => {
              const v = e.target.value
              setSearchText(v)
              if (!v.trim()) setFocusNodeId(null)
            }}
            onPressEnter={handleLocate}
            placeholder={t('定位菜单名称 / 路由路径')}
            prefix={<SearchOutlined style={{ opacity: 0.55 }} />}
            style={{ width: 215 }}
          />
          {searchText.trim() && (
            <Button size="small" type="link" onClick={handleLocate} style={{ paddingInline: 4 }}>
              {t('命中 {{n}} 项', { n: searchResult.matchedIds.length })}
            </Button>
          )}
          <span className="graph-hud-divider" />
          <Tooltip title={t('全部展开')}>
            <Button size="small" type="text" icon={<ArrowsAltOutlined />} onClick={() => setUserCollapsed(new Set())} />
          </Tooltip>
          <Tooltip title={t('仅看顶层目录')}>
            <Button
              size="small"
              type="text"
              icon={<ShrinkOutlined />}
              onClick={() => setUserCollapsed(new Set(collectCollapsibleIds(rawTree)))}
            />
          </Tooltip>
        </Space>
      }
      legend={
        <>
          <span className="graph-legend-dot-item"><i style={{ background: '#6366f1' }} />{t('目录节点')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#0ea5e9' }} />{t('页面路由')}</span>
          <span className="graph-legend-dot-item"><i style={{ border: '1.5px dashed #94a3b8', background: 'transparent' }} />{t('隐藏路由（虚线）')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#ef4444' }} />{t('禁用状态')}</span>
        </>
      }
    />
  )
}
