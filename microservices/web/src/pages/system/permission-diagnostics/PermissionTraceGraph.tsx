import { memo, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { Space, Tag } from 'antd'
import {
  ApiOutlined,
  CheckCircleOutlined,
  CloseCircleOutlined,
  MenuOutlined,
  SafetyCertificateOutlined,
  TeamOutlined,
  UserOutlined,
} from '@ant-design/icons'
import { Handle, Position, type Edge, type Node, type NodeProps } from '@xyflow/react'
import type {
  PermissionDiagnosticResult,
  PermissionMenuBinding,
} from '@/api/system/permission-diagnostic'
import {
  GraphCanvas,
  layoutLayeredFlow,
  type LayeredEdgeInput,
  type LayeredNodeInput,
} from '@/components/canvas'

type TraceTone = 'blue' | 'indigo' | 'green' | 'amber' | 'red' | 'purple' | 'muted'

interface TraceNodeData {
  kind: 'user' | 'role' | 'package' | 'scope' | 'verdict' | 'resource' | 'menu'
  tone: TraceTone
  title: string
  subtitle?: string
  badge?: string
  badgeColor?: string
  chips?: string[]
  [key: string]: unknown
}

function nodeIcon(kind: TraceNodeData['kind'], tone: TraceTone) {
  switch (kind) {
    case 'user':
      return <UserOutlined />
    case 'role':
      return <TeamOutlined />
    case 'package':
    case 'scope':
      return <SafetyCertificateOutlined />
    case 'verdict':
      return tone === 'green' ? <CheckCircleOutlined /> : <CloseCircleOutlined />
    case 'resource':
      return <ApiOutlined />
    case 'menu':
      return <MenuOutlined />
  }
}

const TraceCardNode = memo(function TraceCardNode({ data }: NodeProps) {
  const payload = data as TraceNodeData
  return (
    <div className={`flow-card is-tone-${payload.tone}`}>
      <Handle id="left" type="target" position={Position.Left} />
      <Handle id="right" type="source" position={Position.Right} />
      <div className="flow-card-header">
        <span className="flow-card-title" title={payload.title}>
          <Space size={5}>
            {nodeIcon(payload.kind, payload.tone)}
            <span>{payload.title}</span>
          </Space>
        </span>
        {payload.badge && (
          <Tag color={payload.badgeColor} style={{ marginInlineEnd: 0, fontSize: 11 }}>
            {payload.badge}
          </Tag>
        )}
      </div>
      {payload.subtitle && (
        <div className="flow-card-sub" title={payload.subtitle}>
          {payload.subtitle}
        </div>
      )}
      {payload.chips && payload.chips.length > 0 && (
        <div className="flow-card-meta">
          {payload.chips.map((c) => (
            <span key={c} className="flow-card-chip">
              {c}
            </span>
          ))}
        </div>
      )}
    </div>
  )
})

const TRACE_NODE_TYPES = {
  traceNode: TraceCardNode,
}

interface PermissionTraceGraphProps {
  result: PermissionDiagnosticResult
  menus: PermissionMenuBinding[]
  menusUnavailable: boolean
  translateScope: (scope: string) => string
}

export default function PermissionTraceGraph({
  result,
  menus,
  menusUnavailable,
  translateScope,
}: PermissionTraceGraphProps) {
  const { t } = useTranslation()

  const { flowNodes, flowEdges } = useMemo(() => {
    const nodes: LayeredNodeInput<TraceNodeData>[] = []
    const edges: LayeredEdgeInput[] = []

    // Layer 0: 用户节点
    const userId = 'trace:user'
    nodes.push({
      id: userId,
      nodeType: 'traceNode',
      layer: 0,
      order: 0,
      width: 210,
      height: 76,
      data: {
        kind: 'user',
        tone: result.user.status === 1 ? 'indigo' : 'red',
        title: result.user.nickname || result.user.username,
        subtitle: result.user.username,
        badge: result.user.status === 1 ? t('启用') : t('停用'),
        badgeColor: result.user.status === 1 ? 'success' : 'error',
        chips: [
          `${t('租户 ID')}: ${result.user.tenant_id}`,
          result.user.department_id ? `${t('部门')} #${result.user.department_id}` : t('未设部门'),
        ],
      },
    })

    const roles = Array.isArray(result.roles) ? result.roles : []
    const effectivePerms = Array.isArray(result.effective_permissions) ? result.effective_permissions : []
    const deptIds = Array.isArray(result.data_scope?.department_ids) ? result.data_scope.department_ids : []
    const safeMenus = Array.isArray(menus) ? menus : []

    // Layer 2: 裁决节点（先定义 ID 供第 1 层连线）
    const verdictId = 'trace:verdict'
    nodes.push({
      id: verdictId,
      nodeType: 'traceNode',
      layer: 2,
      order: 0,
      width: 224,
      height: 80,
      data: {
        kind: 'verdict',
        tone: result.allowed ? 'green' : 'red',
        title: result.allowed ? t('允许访问') : t('拒绝访问'),
        subtitle: result.reason,
        badge: result.matched_by || undefined,
        badgeColor: result.allowed ? 'success' : 'error',
        chips: [`${t('生效权限')}: ${effectivePerms.length}`],
      },
    })

    // Layer 1: 角色 + 租户套餐 + 数据范围
    let layer1Order = 0
    if (roles.length === 0) {
      const noRoleId = 'trace:no-role'
      nodes.push({
        id: noRoleId,
        nodeType: 'traceNode',
        layer: 1,
        order: layer1Order++,
        width: 215,
        height: 58,
        data: {
          kind: 'role',
          tone: 'muted',
          title: t('该用户没有角色'),
        },
      })
      edges.push({ id: `e:${userId}->${noRoleId}`, source: userId, target: noRoleId, variant: 'muted' })
      edges.push({ id: `e:${noRoleId}->${verdictId}`, source: noRoleId, target: verdictId, variant: 'muted' })
    } else {
      for (const role of roles) {
        const rolePerms = Array.isArray(role.permissions) ? role.permissions : []
        const rid = `trace:role:${role.id}`
        nodes.push({
          id: rid,
          nodeType: 'traceNode',
          layer: 1,
          order: layer1Order++,
          width: 226,
          height: 74,
          data: {
            kind: 'role',
            tone: role.matches ? 'green' : 'muted',
            title: role.name,
            subtitle: role.match_reason || role.code,
            badge: role.matches ? t('命中') : t('未命中'),
            badgeColor: role.matches ? 'success' : undefined,
            chips: [translateScope(role.data_scope), `${rolePerms.length} perms`],
          },
        })
        edges.push({
          id: `e:${userId}->${rid}`,
          source: userId,
          target: rid,
          variant: role.matches ? 'success' : 'muted',
          animated: role.matches,
        })
        edges.push({
          id: `e:${rid}->${verdictId}`,
          source: rid,
          target: verdictId,
          label: role.matches ? t('命中') : undefined,
          variant: role.matches ? 'success' : 'muted',
          animated: role.matches,
        })
      }
    }

    // 租户套餐门禁节点
    const pkgId = 'trace:package'
    const pkgAllows = !result.package.bound || result.package.allows_permission
    nodes.push({
      id: pkgId,
      nodeType: 'traceNode',
      layer: 1,
      order: layer1Order++,
      width: 226,
      height: 70,
      data: {
        kind: 'package',
        tone: !result.package.bound ? 'muted' : pkgAllows ? 'blue' : 'amber',
        title: result.package.bound
          ? result.package.name || `${t('套餐')} #${result.package.id}`
          : t('未绑定套餐（不限）'),
        badge: result.package.bound
          ? pkgAllows
            ? t('套餐允许')
            : t('套餐受限')
          : undefined,
        badgeColor: pkgAllows ? 'success' : 'warning',
        chips: result.package.has_existing_overrun ? [t('存在存量越界权限')] : undefined,
      },
    })
    edges.push({
      id: `e:${userId}->${pkgId}`,
      source: userId,
      target: pkgId,
      variant: pkgAllows ? 'default' : 'warning',
    })
    edges.push({
      id: `e:${pkgId}->${verdictId}`,
      source: pkgId,
      target: verdictId,
      variant: pkgAllows ? 'default' : 'warning',
    })

    // 数据范围节点
    const scopeId = 'trace:scope'
    nodes.push({
      id: scopeId,
      nodeType: 'traceNode',
      layer: 1,
      order: layer1Order++,
      width: 226,
      height: 66,
      data: {
        kind: 'scope',
        tone: 'purple',
        title: `${t('数据范围')}: ${translateScope(result.data_scope?.scope ?? '')}`,
        chips: deptIds.length
          ? [t('可访问 {{n}} 个部门', { n: deptIds.length })]
          : undefined,
      },
    })
    edges.push({ id: `e:${userId}->${scopeId}`, source: userId, target: scopeId, variant: 'default' })
    edges.push({ id: `e:${scopeId}->${verdictId}`, source: scopeId, target: verdictId, variant: 'default' })

    // Layer 3: 目标资源/API
    const resourceId = 'trace:resource'
    nodes.push({
      id: resourceId,
      nodeType: 'traceNode',
      layer: 3,
      order: 0,
      width: 236,
      height: 78,
      data: {
        kind: 'resource',
        tone: result.resource.registered ? 'blue' : 'amber',
        title: result.resource.registered
          ? result.resource.name || result.requested_permission
          : t('权限码未登记为资源'),
        subtitle: result.resource.path
          ? `${result.resource.method || 'ALL'} ${result.resource.path}`
          : result.requested_permission,
        badge: result.resource.registered ? t('已登记资源') : t('未登记'),
        badgeColor: result.resource.registered ? 'success' : 'warning',
        chips: [result.requested_permission],
      },
    })
    edges.push({
      id: `e:${verdictId}->${resourceId}`,
      source: verdictId,
      target: resourceId,
      label: result.allowed ? t('放行') : t('拦截'),
      variant: result.allowed ? 'success' : 'danger',
      animated: result.allowed,
    })

    // Layer 4: 绑定菜单
    if (menusUnavailable) {
      const mId = 'trace:menu-unavailable'
      nodes.push({
        id: mId,
        nodeType: 'traceNode',
        layer: 4,
        order: 0,
        width: 204,
        height: 56,
        data: { kind: 'menu', tone: 'amber', title: t('菜单链暂不可用') },
      })
      edges.push({ id: `e:${resourceId}->${mId}`, source: resourceId, target: mId, variant: 'warning' })
    } else if (safeMenus.length === 0) {
      const mId = 'trace:menu-empty'
      nodes.push({
        id: mId,
        nodeType: 'traceNode',
        layer: 4,
        order: 0,
        width: 204,
        height: 56,
        data: { kind: 'menu', tone: 'muted', title: t('没有菜单绑定此权限') },
      })
      edges.push({ id: `e:${resourceId}->${mId}`, source: resourceId, target: mId, variant: 'muted' })
    } else {
      safeMenus.forEach((menu, idx) => {
        const mId = `trace:menu:${menu.id}`
        const chips: string[] = []
        if (menu.status !== 1) chips.push(t('停用'))
        if (menu.hidden === 1) chips.push(t('隐藏'))
        nodes.push({
          id: mId,
          nodeType: 'traceNode',
          layer: 4,
          order: idx,
          width: 214,
          height: 68,
          data: {
            kind: 'menu',
            tone: menu.status === 1 ? 'indigo' : 'red',
            title: menu.title,
            subtitle: menu.path || menu.component || '--',
            chips: chips.length ? chips : undefined,
          },
        })
        edges.push({
          id: `e:${resourceId}->${mId}`,
          source: resourceId,
          target: mId,
          variant: result.allowed && menu.status === 1 ? 'success' : 'muted',
        })
      })
    }

    const laid = layoutLayeredFlow(nodes, edges, { colGap: 88, rowGap: 16 })
    return {
      flowNodes: laid.nodes.map<Node>((n) => ({
        id: n.id,
        type: n.type,
        position: n.position,
        style: { width: n.width, height: n.height },
        data: n.data,
      })),
      flowEdges: laid.edges.map<Edge>((e) => ({ ...e })),
    }
  }, [result, menus, menusUnavailable, translateScope, t])

  return (
    <GraphCanvas
      nodes={flowNodes}
      edges={flowEdges}
      nodeTypes={TRACE_NODE_TYPES}
      height={380}
      exportFileName="permission-trace"
      fitViewKey={`${result.user.id}-${result.requested_permission}-${Array.isArray(menus) ? menus.length : 0}`}
      defaultMiniMap={false}
      toolbarLeft={
        <Space size={6}>
          <SafetyCertificateOutlined />
          <span style={{ fontWeight: 600, fontSize: 13 }}>{t('授权裁决溯源图')}</span>
        </Space>
      }
      legend={
        <>
          <span className="graph-legend-dot-item"><i style={{ background: '#6366f1' }} />{t('用户 / 菜单')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#10b981' }} />{t('命中 / 允许')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#ef4444' }} />{t('拒绝 / 停用')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#f59e0b' }} />{t('套餐受限 / 未登记')}</span>
          <span className="graph-legend-dot-item"><i style={{ border: '1.5px dashed #94a3b8', background: 'transparent' }} />{t('未命中角色')}</span>
        </>
      }
    />
  )
}
