import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Dropdown, Input, Popover, Select, Space, Switch, Tag, Tooltip } from 'antd'
import {
  ArrowsAltOutlined,
  FilterOutlined,
  SearchOutlined,
  ShrinkOutlined,
  StarFilled,
  TeamOutlined,
} from '@ant-design/icons'
import type { Edge, Node } from '@xyflow/react'
import {
  collectCollapsibleIds,
  findTreeMatchesWithAncestors,
  GraphCanvas,
  layoutHybridOrgTree,
} from '@/components/canvas'
import type { SystemPost } from '@/api/system/posts'
import type { OrgChartHeadcount, OrgChartNode, OrgChartResponse } from '@/types'
import { OrgDeptNode, OrgFunctionNode, OrgHeadcountNode, OrgPersonNode } from './OrgNodes'
import OrgDetailDrawer, { type OrgSelection } from './OrgDetailDrawer'
import { DottedMemberModal, HeadcountModal } from './OrgSubModals'
import {
  buildOrgHybridTree,
  type OrgCanvasNodeData,
  type OrgLegendFilter,
} from './orgChartMeta'
import './styles.css'

const ORG_NODE_TYPES = {
  orgDept: OrgDeptNode,
  orgFunction: OrgFunctionNode,
  orgPerson: OrgPersonNode,
  orgHeadcount: OrgHeadcountNode,
}

type DeptTreeSelectOption = { title: string; value: number; children?: DeptTreeSelectOption[] }

interface OrgChartViewProps {
  data: OrgChartResponse | null
  loading: boolean
  statusFilter?: number
  onStatusFilterChange: (status?: number) => void
  posts: SystemPost[]
  userOptions: { value: number; label: string }[]
  deptTreeOptions: DeptTreeSelectOption[]
  canCreateDept: boolean
  canUpdateDept: boolean
  canDeleteDept: boolean
  canUpdateUser: boolean
  onEditDept: (dept: OrgChartNode) => void
  onAddChildDept: (dept: OrgChartNode) => void
  onDeleteDept: (id: number) => Promise<void>
  onRefresh: () => void
}

function findDeptById(nodes: OrgChartNode[], id: number): OrgChartNode | null {
  for (const n of nodes) {
    if (n.id === id) return n
    const found = findDeptById(n.children ?? [], id)
    if (found) return found
  }
  return null
}

export default function OrgChartView({
  data,
  loading,
  statusFilter,
  onStatusFilterChange,
  posts,
  userOptions,
  deptTreeOptions,
  canCreateDept,
  canUpdateDept,
  canDeleteDept,
  canUpdateUser,
  onEditDept,
  onAddChildDept,
  onDeleteDept,
  onRefresh,
}: OrgChartViewProps) {
  const { t } = useTranslation()
  const [searchText, setSearchText] = useState('')
  const [showMembers, setShowMembers] = useState(true)
  const [groupByPost, setGroupByPost] = useState(true)
  // 默认主管内嵌于部门卡第二行，结构更紧凑不重复；可在「视图选项」中切换为独立主管卡
  const [separateLeaderCard, setSeparateLeaderCard] = useState(false)
  const [showHeadcounts, setShowHeadcounts] = useState(true)
  const [showDotted, setShowDotted] = useState(true)
  const [legendFilter, setLegendFilter] = useState<OrgLegendFilter>('all')
  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set())
  const [selection, setSelection] = useState<OrgSelection | null>(null)
  const [focusNodeId, setFocusNodeId] = useState<string | null>(null)
  const [focusNonce, setFocusNonce] = useState(0)
  const [dottedModalDept, setDottedModalDept] = useState<OrgChartNode | null>(null)
  const [hcModalState, setHcModalState] = useState<{
    dept: OrgChartNode
    editing: OrgChartHeadcount | null
  } | null>(null)

  const toggleCollapse = useCallback((id: string) => {
    setCollapsedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }, [])

  const syncedSelection = useMemo<OrgSelection | null>(() => {
    if (!selection || !data) return selection
    const latestDept = findDeptById(data.tree, selection.dept.id)
    if (!latestDept) return null
    if (selection.kind === 'dept') return { kind: 'dept', dept: latestDept }
    if (selection.kind === 'headcount') {
      const latestHc = latestDept.headcounts.find((h) => h.id === selection.headcount.id)
      return latestHc ? { kind: 'headcount', headcount: latestHc, dept: latestDept } : null
    }
    if (selection.member) {
      const uid = selection.member.user_id
      const rel = selection.member.relation_type
      const found =
        (latestDept.leader_member?.user_id === uid && rel === 'primary'
          ? latestDept.leader_member
          : latestDept.members.find((m) => m.user_id === uid && m.relation_type === rel)) ??
        latestDept.members.find((m) => m.user_id === uid)
      return { kind: 'person', member: found, dept: latestDept, isExecutive: selection.isExecutive }
    }
    return { kind: 'person', dept: latestDept, isExecutive: selection.isExecutive }
  }, [selection, data])

  const rawTree = useMemo(
    () =>
      buildOrgHybridTree(data?.tree ?? [], {
        showMembers,
        groupByPost,
        separateLeaderCard,
        showHeadcounts,
        showDotted,
        legendFilter,
        unassignedPostLabel: t('通用成员'),
        directMembersLabel: t('直属成员'),
      }),
    [data?.tree, showMembers, groupByPost, separateLeaderCard, showHeadcounts, showDotted, legendFilter, t],
  )

  const searchResult = useMemo(
    () => findTreeMatchesWithAncestors(rawTree, searchText),
    [rawTree, searchText],
  )
  const matchedSet = useMemo(() => new Set(searchResult.matchedIds), [searchResult.matchedIds])

  const handleSearchLocate = useCallback(() => {
    if (!searchResult.matchedIds.length) return
    if (searchResult.ancestorIds.length) {
      setCollapsedIds((prev) => {
        const next = new Set(prev)
        for (const anc of searchResult.ancestorIds) next.delete(anc)
        return next
      })
    }
    setFocusNodeId(searchResult.matchedIds[0])
    setFocusNonce((n) => n + 1)
  }, [searchResult])

  const { flowNodes, flowEdges } = useMemo(() => {
    const laid = layoutHybridOrgTree(rawTree, {
      collapsedIds,
      hGap: 28,
      vGap: 48,
      spineOffset: 16,
      spineIndent: 28,
      spineTopGap: 12,
      spineGap: 10,
    })
    const nodes: Node[] = laid.nodes.map((n) => {
      const d = n.data
      const matched = matchedSet.has(n.id)
      let nodeData: Record<string, unknown>
      if (d.kind === 'dept') {
        nodeData = {
          ...d,
          matched,
          onToggleCollapse: toggleCollapse,
          onQuickAddChild: canCreateDept ? onAddChildDept : undefined,
          __layout: d.__layout,
        }
      } else if (d.kind === 'function' || d.kind === 'person') {
        nodeData = {
          ...d,
          matched,
          onToggleCollapse: toggleCollapse,
          __layout: d.__layout,
        }
      } else {
        nodeData = {
          ...d,
          matched,
          __layout: d.__layout,
        }
      }
      return {
        id: n.id,
        type: n.type,
        position: n.position,
        style: { width: n.width, height: n.height },
        data: nodeData,
      }
    })
    const edges: Edge[] = laid.edges.map((e) => ({ ...e }))
    return { flowNodes: nodes, flowEdges: edges }
  }, [rawTree, collapsedIds, matchedSet, toggleCollapse, canCreateDept, onAddChildDept])

  const handleNodeClick = useCallback((_: React.MouseEvent, node: Node) => {
    const payload = node.data as OrgCanvasNodeData
    if (payload.kind === 'dept') {
      setSelection({ kind: 'dept', dept: payload.dept })
    } else if (payload.kind === 'function') {
      setSelection({ kind: 'dept', dept: payload.explicitDept ?? payload.dept })
    } else if (payload.kind === 'person') {
      setSelection({
        kind: 'person',
        member: payload.member,
        dept: payload.dept,
        isExecutive: payload.roleVariant === 'executive',
      })
    } else if (payload.kind === 'headcount') {
      setSelection({ kind: 'headcount', headcount: payload.headcount, dept: payload.dept })
    }
  }, [])

  const summary = data?.summary

  const displaySettingsMenu = (
    <div style={{ padding: '6px 4px', display: 'flex', flexDirection: 'column', gap: 10, minWidth: 210 }}>
      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
        <span>{t('显示成员卡片')}</span>
        <Switch size="small" checked={showMembers} onChange={setShowMembers} />
      </Space>
      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
        <span>{t('按岗位聚成粉色职能组')}</span>
        <Switch size="small" checked={groupByPost} onChange={setGroupByPost} disabled={!showMembers} />
      </Space>
      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
        <span>{t('部门主管独立成卡')}</span>
        <Switch size="small" checked={separateLeaderCard} onChange={setSeparateLeaderCard} />
      </Space>
      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
        <span>{t('显示兼任/虚线成员')}</span>
        <Switch size="small" checked={showDotted} onChange={setShowDotted} disabled={!showMembers} />
      </Space>
      <Space style={{ justifyContent: 'space-between', width: '100%' }}>
        <span>{t('显示待招聘/待入职坑位')}</span>
        <Switch size="small" checked={showHeadcounts} onChange={setShowHeadcounts} />
      </Space>
    </div>
  )

  const legendBar = (
    <>
      <button
        type="button"
        className={`org-legend-pill ${legendFilter === 'all' ? 'is-active' : ''}`}
        onClick={() => setLegendFilter('all')}
      >
        <span className="org-legend-dot is-dept" />
        <span>{t('全部')}</span>
      </button>
      <button
        type="button"
        className={`org-legend-pill ${legendFilter === 'probation' ? 'is-active' : ''}`}
        onClick={() => setLegendFilter((f) => (f === 'probation' ? 'all' : 'probation'))}
      >
        <span className="org-legend-dot is-probation" />
        <span>{t('试用期')}</span>
      </button>
      <button
        type="button"
        className={`org-legend-pill ${legendFilter === 'open' ? 'is-active' : ''}`}
        onClick={() => setLegendFilter((f) => (f === 'open' ? 'all' : 'open'))}
      >
        <span className="org-legend-dot is-open" />
        <span>{t('待招聘')}</span>
      </button>
      <button
        type="button"
        className={`org-legend-pill ${legendFilter === 'offered' ? 'is-active' : ''}`}
        onClick={() => setLegendFilter((f) => (f === 'offered' ? 'all' : 'offered'))}
      >
        <span className="org-legend-dot is-offered" />
        <span>{t('待入职')}</span>
      </button>
      <button
        type="button"
        className={`org-legend-pill ${legendFilter === 'dotted' ? 'is-active' : ''}`}
        onClick={() => setLegendFilter((f) => (f === 'dotted' ? 'all' : 'dotted'))}
      >
        <span className="org-legend-dot is-dotted" />
        <span>{t('兼任/虚线')}</span>
      </button>
      <button
        type="button"
        className={`org-legend-pill ${legendFilter === 'star' ? 'is-active' : ''}`}
        onClick={() => setLegendFilter((f) => (f === 'star' ? 'all' : 'star'))}
      >
        <StarFilled style={{ color: '#10b981', fontSize: 11 }} />
        <span>{t('星标骨干')}</span>
      </button>
    </>
  )

  return (
    <div className="org-chart-page-wrap">
      {data?.truncated && (
        <Alert
          type="warning"
          showIcon
          title={t('组织规模超过单次视图上限，已按安全阈值截断展示')}
        />
      )}

      <GraphCanvas
        nodes={flowNodes}
        edges={flowEdges}
        nodeTypes={ORG_NODE_TYPES}
        onNodeClick={handleNodeClick}
        loading={loading}
        emptyText={t('暂无组织架构数据')}
        height="calc(100vh - 208px)"
        exportFileName="org-chart"
        fitViewKey={`${data?.tree.length ?? 0}-${showMembers}-${groupByPost}-${separateLeaderCard}-${statusFilter ?? 'all'}`}
        focusNodeId={focusNodeId}
        focusNonce={focusNonce}
        legend={legendBar}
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
              onPressEnter={handleSearchLocate}
              placeholder={t('定位部门 / 姓名 / 职级 / 岗位')}
              prefix={<SearchOutlined style={{ opacity: 0.55 }} />}
              style={{ width: 215 }}
            />
            {searchText.trim() && (
              <Button size="small" type="link" onClick={handleSearchLocate} style={{ paddingInline: 4 }}>
                {t('命中 {{n}} 项', { n: searchResult.matchedIds.length })}
              </Button>
            )}
            <Select
              size="small"
              allowClear
              value={statusFilter}
              onChange={(v) => onStatusFilterChange(v)}
              placeholder={t('状态')}
              style={{ width: 88 }}
              options={[
                { value: 1, label: t('启用') },
                { value: 0, label: t('禁用') },
              ]}
            />
            <span className="graph-hud-divider" />
            <Tooltip title={t('全部展开')}>
              <Button
                size="small"
                type="text"
                icon={<ArrowsAltOutlined />}
                onClick={() => setCollapsedIds(new Set())}
              />
            </Tooltip>
            <Tooltip title={t('仅看顶层')}>
              <Button
                size="small"
                type="text"
                icon={<ShrinkOutlined />}
                onClick={() => setCollapsedIds(new Set(collectCollapsibleIds(rawTree)))}
              />
            </Tooltip>
            <Dropdown
              trigger={['click']}
              popupRender={() => (
                <div
                  style={{
                    background: 'var(--surface-elevated)',
                    border: '1px solid var(--border-hairline)',
                    borderRadius: 10,
                    padding: '8px 12px',
                    boxShadow: '0 8px 24px rgba(0, 0, 0, 0.24)',
                  }}
                >
                  {displaySettingsMenu}
                </div>
              )}
            >
              <Button size="small" type="text" icon={<FilterOutlined />}>
                {t('视图选项')}
              </Button>
            </Dropdown>
          </Space>
        }
        toolbarRight={
          summary ? (
            <div className="org-hud-metrics">
              <span className="org-hud-metric">
                <span>{t('部门/分组')}</span>
                <strong>{summary.departments}</strong>
              </span>
              <span className="org-hud-metric">
                <span>{t('在编实线')}</span>
                <strong>{summary.solid_members}</strong>
              </span>
              {summary.dotted_members > 0 && (
                <span className="org-hud-metric">
                  <span>{t('兼任')}</span>
                  <strong>{summary.dotted_members}</strong>
                </span>
              )}
              {summary.open_headcounts > 0 && (
                <span className="org-hud-metric is-open">
                  <span>{t('待招聘')}</span>
                  <strong>{summary.open_headcounts}</strong>
                </span>
              )}
              {summary.offered_headcounts > 0 && (
                <span className="org-hud-metric is-offered">
                  <span>{t('待入职')}</span>
                  <strong>{summary.offered_headcounts}</strong>
                </span>
              )}
              {(data?.unassigned_members?.length ?? 0) > 0 && (
                <Popover
                  title={t('未归属部门成员')}
                  trigger="click"
                  content={
                    <div style={{ maxWidth: 320, maxHeight: 260, overflowY: 'auto' }}>
                      {data!.unassigned_members.map((u) => (
                        <div key={u.user_id} style={{ padding: '4px 0', display: 'flex', justifyContent: 'space-between', gap: 12 }}>
                          <span>{u.nickname || u.username}</span>
                          <Tag>{u.job_level || u.primary_post_name || t('未分配')}</Tag>
                        </div>
                      ))}
                    </div>
                  }
                >
                  <Button size="small" type="text" icon={<TeamOutlined />}>
                    {t('未归属部门')} ({data!.unassigned_members.length})
                  </Button>
                </Popover>
              )}
            </div>
          ) : undefined
        }
      />

      <OrgDetailDrawer
        selection={syncedSelection}
        deptTreeOptions={deptTreeOptions}
        canCreateDept={canCreateDept}
        canUpdateDept={canUpdateDept}
        canDeleteDept={canDeleteDept}
        canUpdateUser={canUpdateUser}
        onClose={() => setSelection(null)}
        onEditDept={onEditDept}
        onAddChildDept={onAddChildDept}
        onDeleteDept={onDeleteDept}
        onOpenDottedModal={(dept) => setDottedModalDept(dept)}
        onOpenHeadcountModal={(dept, editing) => setHcModalState({ dept, editing })}
        onRefresh={onRefresh}
      />

      <DottedMemberModal
        open={!!dottedModalDept}
        dept={dottedModalDept}
        userOptions={userOptions}
        onClose={() => setDottedModalDept(null)}
        onSaved={onRefresh}
      />

      <HeadcountModal
        open={!!hcModalState}
        dept={hcModalState?.dept ?? null}
        editing={hcModalState?.editing ?? null}
        posts={posts}
        onClose={() => setHcModalState(null)}
        onSaved={onRefresh}
      />
    </div>
  )
}
