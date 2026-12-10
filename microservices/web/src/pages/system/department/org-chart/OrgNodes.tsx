import { memo } from 'react'
import { useTranslation } from 'react-i18next'
import { Handle, Position, type NodeProps } from '@xyflow/react'
import {
  ApartmentOutlined,
  MinusOutlined,
  PlusOutlined,
  StarFilled,
  UserAddOutlined,
} from '@ant-design/icons'
import type { OrgCanvasNodeData } from './orgChartMeta'

interface LayoutMeta {
  collapsed: boolean
  hasChildren: boolean
  hiddenDescendantCount: number
  spineOffset: number
}

const AVATAR_GRADIENTS = [
  'linear-gradient(135deg, #6366f1, #4f46e5)',
  'linear-gradient(135deg, #0ea5e9, #2563eb)',
  'linear-gradient(135deg, #10b981, #059669)',
  'linear-gradient(135deg, #8b5cf6, #6d28d9)',
  'linear-gradient(135deg, #f59e0b, #d97706)',
  'linear-gradient(135deg, #06b6d4, #0284c7)',
]

function avatarGradient(seed: string): string {
  let h = 0
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) | 0
  return AVATAR_GRADIENTS[Math.abs(h) % AVATAR_GRADIENTS.length]
}

function initialChar(name: string): string {
  const s = name.trim()
  if (!s) return '?'
  // 中文取名末字或首字，英文取首字母大写
  return /^[\u4e00-\u9fa5]/.test(s) ? s.slice(0, 1) : s.slice(0, 1).toUpperCase()
}

function NodeHandles({ spineOffset = 16 }: { spineOffset?: number }) {
  return (
    <>
      <Handle id="top" type="target" position={Position.Top} />
      <Handle id="left" type="target" position={Position.Left} />
      <Handle id="bottom" type="source" position={Position.Bottom} />
      <Handle
        id="bottom-left"
        type="source"
        position={Position.Bottom}
        style={{ left: spineOffset, transform: 'none' }}
      />
    </>
  )
}

function CollapseButton({
  id,
  layout,
  onToggle,
}: {
  id: string
  layout?: LayoutMeta
  onToggle?: (id: string) => void
}) {
  if (!layout?.hasChildren || !onToggle) return null
  return (
    <button
      type="button"
      className={`canvas-collapse-btn ${layout.collapsed ? 'is-collapsed' : ''}`}
      onClick={(e) => {
        e.stopPropagation()
        onToggle(id)
      }}
      aria-label={layout.collapsed ? 'expand' : 'collapse'}
    >
      {layout.collapsed ? (
        <>
          <PlusOutlined style={{ fontSize: 9 }} />
          <span>{layout.hiddenDescendantCount}</span>
        </>
      ) : (
        <MinusOutlined style={{ fontSize: 9 }} />
      )}
    </button>
  )
}

export const OrgDeptNode = memo(function OrgDeptNode({ id, data, selected }: NodeProps) {
  const { t } = useTranslation()
  const payload = data as Extract<OrgCanvasNodeData, { kind: 'dept' }> & { __layout?: LayoutMeta }
  const { dept, matched, dimmed, onToggleCollapse, onQuickAddChild, __layout } = payload
  const isVirtual = dept.node_type === 'virtual_group'
  const isCompany = dept.node_type === 'company' || dept.parent_id === 0
  const isDisabled = dept.status === 0

  const leaderDisplay = dept.leader_member
    ? `${dept.leader_member.nickname?.trim() || dept.leader_member.username}${dept.leader_member.job_level ? ` · ${dept.leader_member.job_level}` : ''}`
    : dept.leader?.trim() || ''

  return (
    <div
      className={[
        'org-node',
        'org-dept-card',
        isVirtual && 'is-virtual',
        isCompany && 'is-company',
        isDisabled && 'is-disabled',
        selected && 'is-selected',
        matched && 'canvas-node-matched',
        dimmed && 'canvas-node-dimmed',
      ]
        .filter(Boolean)
        .join(' ')}
    >
      <NodeHandles spineOffset={__layout?.spineOffset} />
      <div className="org-dept-top-row">
        <div className="org-dept-name" title={dept.name}>
          {isCompany && <ApartmentOutlined className="org-dept-icon" />}
          <span>{dept.name}</span>
        </div>
        <span className={`org-count-pill ${isVirtual ? 'is-virtual' : ''}`}>
          {isVirtual
            ? dept.dotted_count > 0
              ? t('兼任 {{n}}人', { n: dept.dotted_count })
              : t('工作组')
            : t('{{n}}人', { n: dept.total_count })}
        </span>
      </div>

      <div className="org-dept-bottom-row">
        <div className="org-dept-meta-left" title={leaderDisplay || dept.code}>
          {leaderDisplay ? (
            <>
              <span
                className="org-mini-avatar"
                style={{ background: avatarGradient(leaderDisplay) }}
              >
                {initialChar(leaderDisplay)}
              </span>
              <span className="org-dept-leader-text">{leaderDisplay}</span>
            </>
          ) : (
            <span className="org-dept-code">{dept.code}</span>
          )}
        </div>
        <div className="org-dept-meta-right">
          {dept.open_hc_count > 0 && (
            <span className="org-mini-dot is-open" title={t('待招聘 {{n}}', { n: dept.open_hc_count })}>
              +{dept.open_hc_count}
            </span>
          )}
          {dept.offered_hc_count > 0 && (
            <span className="org-mini-dot is-offered" title={t('待入职 {{n}}', { n: dept.offered_hc_count })}>
              +{dept.offered_hc_count}
            </span>
          )}
        </div>
      </div>

      {onQuickAddChild && (
        <button
          type="button"
          className="org-quick-add-btn"
          title={t('新增子部门')}
          aria-label={t('新增子部门')}
          onClick={(e) => {
            e.stopPropagation()
            onQuickAddChild(dept)
          }}
        >
          <PlusOutlined style={{ fontSize: 10 }} />
        </button>
      )}
      <CollapseButton id={id} layout={__layout} onToggle={onToggleCollapse} />
    </div>
  )
})

export const OrgFunctionNode = memo(function OrgFunctionNode({ id, data, selected }: NodeProps) {
  const payload = data as Extract<OrgCanvasNodeData, { kind: 'function' }> & { __layout?: LayoutMeta }
  const { title, count, matched, dimmed, onToggleCollapse, __layout } = payload

  return (
    <div
      className={[
        'org-node',
        'org-function-card',
        selected && 'is-selected',
        matched && 'canvas-node-matched',
        dimmed && 'canvas-node-dimmed',
      ]
        .filter(Boolean)
        .join(' ')}
    >
      <NodeHandles spineOffset={__layout?.spineOffset} />
      <span className="org-function-dot" />
      <span className="org-function-title" title={title}>
        {title}
      </span>
      {count > 0 && <span className="org-function-count">{count}</span>}
      <CollapseButton id={id} layout={__layout} onToggle={onToggleCollapse} />
    </div>
  )
})

export const OrgPersonNode = memo(function OrgPersonNode({ id, data, selected }: NodeProps) {
  const { t } = useTranslation()
  const payload = data as Extract<OrgCanvasNodeData, { kind: 'person' }> & { __layout?: LayoutMeta }
  const { member, roleVariant, fallbackTitle, matched, dimmed, onToggleCollapse, __layout } = payload

  const displayName = member ? member.nickname?.trim() || member.username : fallbackTitle || '—'
  const jobLevel = member?.job_level || ''
  const isDotted = member ? member.relation_type !== 'primary' : false
  const empStatus = member?.employment_status || 'active'
  const hasStar = Boolean(member?.org_tags?.includes('star'))

  const secondaryLine =
    member?.role_title?.trim() ||
    member?.primary_post_name?.trim() ||
    (isDotted && member?.primary_department_name
      ? `${t('主部门')}: ${member.primary_department_name}`
      : '') ||
    (roleVariant === 'executive'
      ? t('分管高管')
      : roleVariant === 'leader'
        ? t('部门主管')
        : member?.username || '')

  return (
    <div
      className={[
        'org-node',
        'org-person-card',
        roleVariant === 'executive' && 'is-executive',
        roleVariant === 'leader' && 'is-leader',
        isDotted && 'is-dotted',
        !isDotted && empStatus === 'probation' && 'is-probation',
        !isDotted && empStatus === 'onboarding' && 'is-onboarding',
        !isDotted && empStatus === 'leaving' && 'is-leaving',
        selected && 'is-selected',
        matched && 'canvas-node-matched',
        dimmed && 'canvas-node-dimmed',
      ]
        .filter(Boolean)
        .join(' ')}
    >
      <NodeHandles spineOffset={__layout?.spineOffset} />
      {hasStar && (
        <span className="org-star-badge" title={t('核心/星标成员')}>
          <StarFilled />
        </span>
      )}
      <div
        className="org-person-avatar"
        style={{ background: avatarGradient(member?.username || displayName) }}
      >
        {initialChar(displayName)}
      </div>
      <div className="org-person-body">
        <div className="org-person-head">
          <span className="org-person-name" title={displayName}>
            {displayName}
          </span>
          <div className="org-person-badges">
            {isDotted && (
              <span className="org-dotted-pill" title={t('兼任 / 虚线汇报')}>
                {t('兼')}
              </span>
            )}
            {jobLevel && <span className="org-level-pill">{jobLevel}</span>}
          </div>
        </div>
        {secondaryLine && (
          <div className="org-person-sub" title={secondaryLine}>
            {secondaryLine}
          </div>
        )}
      </div>
      <CollapseButton id={id} layout={__layout} onToggle={onToggleCollapse} />
    </div>
  )
})

export const OrgHeadcountNode = memo(function OrgHeadcountNode({ data, selected }: NodeProps) {
  const { t } = useTranslation()
  const payload = data as Extract<OrgCanvasNodeData, { kind: 'headcount' }> & { __layout?: LayoutMeta }
  const { headcount, matched, dimmed, __layout } = payload
  const isOffered = headcount.status === 'offered'
  const titleText = isOffered && headcount.candidate_name ? headcount.candidate_name : headcount.title

  return (
    <div
      className={[
        'org-node',
        'org-hc-card',
        isOffered ? 'is-offered' : 'is-open',
        selected && 'is-selected',
        matched && 'canvas-node-matched',
        dimmed && 'canvas-node-dimmed',
      ]
        .filter(Boolean)
        .join(' ')}
    >
      <NodeHandles spineOffset={__layout?.spineOffset} />
      <div className={`org-hc-avatar ${isOffered ? 'is-offered' : 'is-open'}`}>
        <UserAddOutlined style={{ fontSize: 13 }} />
      </div>
      <div className="org-person-body">
        <div className="org-person-head">
          <span className="org-person-name" title={titleText}>
            {titleText}
          </span>
          {headcount.job_level && <span className="org-level-pill">{headcount.job_level}</span>}
        </div>
        <div className="org-hc-sub">
          <span className={`org-hc-status-tag ${isOffered ? 'is-offered' : 'is-open'}`}>
            {isOffered ? t('待入职') : t('待招聘')}
          </span>
          {isOffered && headcount.title && (
            <span className="org-hc-role" title={headcount.title}>
              {headcount.title}
            </span>
          )}
        </div>
      </div>
    </div>
  )
})
