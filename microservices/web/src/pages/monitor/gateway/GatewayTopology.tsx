import { memo, useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Input, Space, Tag } from 'antd'
import {
  ApiOutlined,
  CloudServerOutlined,
  GlobalOutlined,
  LockOutlined,
  SafetyOutlined,
  SearchOutlined,
} from '@ant-design/icons'
import { Handle, Position, type Edge, type Node, type NodeProps } from '@xyflow/react'
import type { GatewayOverview, GatewayPolicy, GatewayRoute } from '@/api/monitor/gateway'
import type { ServiceHealthRow } from '@/api/monitor'
import GlassSegmented from '@/components/common/GlassSegmented'
import { GraphCanvas } from '@/components/canvas'

type TopoTone = 'blue' | 'indigo' | 'green' | 'amber' | 'red' | 'purple' | 'muted'

interface HubNodeData {
  version: number
  entrypoints: string[]
  routeCount: number
  serviceCount: number
  policyCount: number
  healthyServices: number
  [key: string]: unknown
}

interface RouteGroupItem {
  route: GatewayRoute
  policy?: GatewayPolicy
  canEdit: boolean
}

interface RouteGroupNodeData {
  serviceLabel: string
  tone: TopoTone
  items: RouteGroupItem[]
  onSelectRoute: (route: GatewayRoute) => void
  [key: string]: unknown
}

interface ServiceNodeData {
  tone: TopoTone
  title: string
  fullName: string
  badge: string
  badgeColor: string
  healthyInstances: number
  instances: number
  qps?: number
  p99Ms?: number
  errorRate?: number
  [key: string]: unknown
}

function formatMetric(v: number | undefined, suffix = ''): string {
  if (v === undefined || Number.isNaN(v)) return '—'
  return `${v.toFixed(v < 1 && v > 0 ? 2 : 1)}${suffix}`
}

const GatewayHubNode = memo(function GatewayHubNode({ data }: NodeProps) {
  const { t } = useTranslation()
  const d = data as HubNodeData
  return (
    <div className="gw-hub-card">
      <Handle id="left" type="source" position={Position.Left} />
      <Handle id="right" type="source" position={Position.Right} />
      <div className="gw-hub-top">
        <span className="gw-hub-title">
          <GlobalOutlined />
          <span>{t('Traefik 网关')}</span>
        </span>
        <span className="gw-hub-ver">v{d.version}</span>
      </div>
      <div className="gw-hub-eps">
        {d.entrypoints.map((ep) => (
          <span key={ep} className="flow-card-chip">
            {ep}
          </span>
        ))}
      </div>
      <div className="gw-hub-stats">
        <div>
          <strong>{d.routeCount}</strong>
          <span>{t('路由')}</span>
        </div>
        <div>
          <strong>
            {d.healthyServices}/{d.serviceCount}
          </strong>
          <span>{t('健康服务')}</span>
        </div>
        <div>
          <strong>{d.policyCount}</strong>
          <span>{t('策略')}</span>
        </div>
      </div>
    </div>
  )
})

const RouteGroupNode = memo(function RouteGroupNode({ data }: NodeProps) {
  const { t } = useTranslation()
  const d = data as RouteGroupNodeData
  return (
    <div className={`flow-card gw-route-group is-tone-${d.tone}`}>
      <Handle id="left-in" type="target" position={Position.Left} />
      <Handle id="right-in" type="target" position={Position.Right} />
      <Handle id="left-out" type="source" position={Position.Left} />
      <Handle id="right-out" type="source" position={Position.Right} />
      <div className="gw-rg-list">
        {d.items.map(({ route, policy, canEdit }) => {
          const activePolicy = Boolean(policy?.enabled)
          const disabled = route.status !== 'enabled'
          return (
            <button
              key={route.router}
              type="button"
              className={`gw-rg-row ${canEdit ? 'is-clickable' : ''} ${disabled ? 'is-down' : ''}`}
              title={`${route.router}\n${route.rule || '—'}`}
              onClick={(e) => {
                e.stopPropagation()
                if (canEdit) d.onSelectRoute(route)
              }}
            >
              <span className="gw-rg-row-main">
                <ApiOutlined className="gw-rg-icon" />
                <span className="gw-rg-name">{route.router.replace(/@swarm$|@file$/, '')}</span>
                {route.protected && <LockOutlined className="gw-rg-lock" />}
              </span>
              <span className="gw-rg-row-right">
                {activePolicy && policy && (
                  <span className={`gw-policy-pill ${policy.maintenance ? 'is-maint' : ''}`}>
                    <SafetyOutlined />
                    {policy.maintenance
                      ? t('维护')
                      : policy.requests_per_second > 0
                        ? `${policy.requests_per_second}/s`
                        : t('策略')}
                  </span>
                )}
                <span className={`gw-status-dot ${disabled ? 'is-err' : 'is-ok'}`} />
              </span>
            </button>
          )
        })}
      </div>
    </div>
  )
})

const ServiceHealthNode = memo(function ServiceHealthNode({ data }: NodeProps) {
  const { t } = useTranslation()
  const d = data as ServiceNodeData
  return (
    <div className={`flow-card gw-svc-card is-tone-${d.tone}`}>
      <Handle id="left" type="target" position={Position.Left} />
      <Handle id="right" type="target" position={Position.Right} />
      <div className="flow-card-header">
        <span className="flow-card-title" title={d.fullName}>
          <Space size={5}>
            <CloudServerOutlined />
            <span>{d.title}</span>
          </Space>
        </span>
        <Tag color={d.badgeColor} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '18px' }}>
          {d.badge}
        </Tag>
      </div>
      <div className="flow-card-meta">
        <span className="flow-card-chip">
          {t('后端')} {d.healthyInstances}/{d.instances}
        </span>
        <span className="flow-card-chip">QPS {formatMetric(d.qps)}</span>
        <span className="flow-card-chip">P99 {formatMetric(d.p99Ms, 'ms')}</span>
        {d.errorRate !== undefined && d.errorRate > 0 && (
          <span className="flow-card-chip gw-chip-err">5xx {(d.errorRate * 100).toFixed(1)}%</span>
        )}
      </div>
    </div>
  )
})

const TOPO_NODE_TYPES = {
  gwHub: GatewayHubNode,
  gwRouteGroup: RouteGroupNode,
  gwService: ServiceHealthNode,
}

type TopoFilter = 'all' | 'unhealthy' | 'policy' | 'protected'

interface GatewayTopologyProps {
  overview: GatewayOverview | null
  routes: GatewayRoute[]
  health: ServiceHealthRow[]
  healthFailed: boolean
  loading: boolean
  canConfigure: boolean
  onConfigureRoute: (route: GatewayRoute) => void
}

interface ServiceCluster {
  serviceKey: string
  serviceName: string
  routes: GatewayRoute[]
  unhealthy: boolean
  degraded: boolean
  hasPolicy: boolean
  tone: TopoTone
  badge: string
  badgeColor: string
  healthyInstances: number
  instances: number
  qps?: number
  p99Ms?: number
  errorRate?: number
  rowHeight: number
}

export default function GatewayTopology({
  overview,
  routes,
  health,
  healthFailed,
  loading,
  canConfigure,
  onConfigureRoute,
}: GatewayTopologyProps) {
  const { t } = useTranslation()
  const [keyword, setKeyword] = useState('')
  const [filterMode, setFilterMode] = useState<TopoFilter>('all')

  const policyByRouter = useMemo(() => {
    const map = new Map<string, GatewayPolicy>()
    for (const p of overview?.policies ?? []) map.set(p.router, p)
    return map
  }, [overview?.policies])

  const healthByName = useMemo(() => {
    const map = new Map<string, ServiceHealthRow>()
    for (const h of health) map.set(h.name, h)
    return map
  }, [health])

  const filteredRoutes = useMemo(() => {
    const q = keyword.trim().toLowerCase()
    return routes.filter((r) => {
      if (q && !`${r.router} ${r.rule} ${r.service}`.toLowerCase().includes(q)) return false
      const policy = policyByRouter.get(r.router)
      const probe = healthByName.get(r.service.split('@')[0])
      const isUnhealthy =
        r.status !== 'enabled' ||
        (r.instances > 0 && r.healthy_instances < r.instances) ||
        (probe !== undefined && !healthFailed && !probe.ok)
      if (filterMode === 'unhealthy') return isUnhealthy
      if (filterMode === 'policy') return Boolean(policy?.enabled)
      if (filterMode === 'protected') return r.protected
      return true
    })
  }, [routes, keyword, filterMode, policyByRouter, healthByName, healthFailed])

  const handleSelectRoute = useCallback(
    (route: GatewayRoute) => {
      if (!canConfigure) return
      if (route.protected && !policyByRouter.has(route.router)) return
      onConfigureRoute(route)
    },
    [canConfigure, onConfigureRoute, policyByRouter],
  )

  const { flowNodes, flowEdges } = useMemo(() => {
    if (!filteredRoutes.length) return { flowNodes: [] as Node[], flowEdges: [] as Edge[] }

    // 按上游微服务归组，消除 18 行细长竖塔和 36 条蜘蛛网连线
    const grouped = new Map<string, GatewayRoute[]>()
    const epSet = new Set<string>()
    for (const r of filteredRoutes) {
      for (const ep of r.entrypoints ?? []) epSet.add(ep)
      const svcKey = r.service || 'unknown'
      const list = grouped.get(svcKey) ?? []
      list.push(r)
      grouped.set(svcKey, list)
    }

    const clusters: ServiceCluster[] = Array.from(grouped.entries()).map(([serviceKey, svcRoutes]) => {
      const sortedRoutes = [...svcRoutes].sort((a, b) => a.router.localeCompare(b.router))
      const serviceName = serviceKey.split('@')[0] || serviceKey
      const probe = healthByName.get(serviceName)
      const metric = overview?.metrics?.[serviceKey]
      const sample = sortedRoutes[0]
      const probeDown = Boolean(probe && !healthFailed && !probe.ok)
      const backendDown = sample.instances > 0 && sample.healthy_instances === 0
      const routeDown = sortedRoutes.some((r) => r.status !== 'enabled')
      const backendDegraded = sample.instances > 0 && sample.healthy_instances < sample.instances
      const unhealthy = probeDown || backendDown || routeDown
      const degraded = !unhealthy && backendDegraded
      const hasPolicy = sortedRoutes.some((r) => Boolean(policyByRouter.get(r.router)?.enabled))
      const tone: TopoTone = unhealthy ? 'red' : degraded ? 'amber' : 'green'
      const badge = probeDown
        ? t('探活异常')
        : backendDown
          ? t('无健康实例')
          : routeDown
            ? t('路由异常')
            : degraded
              ? t('部分降级')
              : t('健康')
      const badgeColor = tone === 'red' ? 'error' : tone === 'amber' ? 'warning' : 'success'
      const rgH = Math.max(66, 16 + sortedRoutes.length * 30)
      return {
        serviceKey,
        serviceName,
        routes: sortedRoutes,
        unhealthy,
        degraded,
        hasPolicy,
        tone,
        badge,
        badgeColor,
        healthyInstances: sample.healthy_instances,
        instances: sample.instances,
        qps: metric?.qps,
        p99Ms: metric?.p99_ms,
        errorRate: metric?.error_rate,
        rowHeight: Math.max(rgH, 74),
      }
    })

    // 异常服务优先排在最上方，其余按名称稳定排序
    clusters.sort((a, b) => {
      if (a.unhealthy !== b.unhealthy) return a.unhealthy ? -1 : 1
      if (a.degraded !== b.degraded) return a.degraded ? -1 : 1
      return a.serviceName.localeCompare(b.serviceName)
    })

    const HUB_W = 208
    const HUB_H = 112
    const RG_W = 228
    const SVC_W = 240
    const SVC_H = 72
    const GAP_HUB_RG = 66
    const GAP_RG_SVC = 58
    const ROW_GAP = 16

    const nodes: Node[] = []
    const edges: Edge[] = []

    const healthyServices = clusters.filter((c) => !c.unhealthy).length
    const activePolicies = filteredRoutes.filter((r) => policyByRouter.get(r.router)?.enabled).length
    const entrypoints = epSet.size ? Array.from(epSet).sort() : ['web']

    // >4 个微服务时启用中心枢纽对称蝴蝶布局；≤4 个时用单向三列布局，均保持宽屏 0.85~1.0x 清晰可读
    const useButterfly = clusters.length > 4
    const leftClusters: ServiceCluster[] = []
    const rightClusters: ServiceCluster[] = []

    if (useButterfly) {
      let leftH = 0
      let rightH = 0
      for (const c of clusters) {
        if (leftH <= rightH) {
          leftClusters.push(c)
          leftH += c.rowHeight + ROW_GAP
        } else {
          rightClusters.push(c)
          rightH += c.rowHeight + ROW_GAP
        }
      }
    } else {
      rightClusters.push(...clusters)
    }

    const totalHeight = (list: ServiceCluster[]) =>
      list.reduce((sum, c, idx) => sum + c.rowHeight + (idx < list.length - 1 ? ROW_GAP : 0), 0)

    const leftTotalH = totalHeight(leftClusters)
    const rightTotalH = totalHeight(rightClusters)
    const maxH = Math.max(HUB_H, leftTotalH, rightTotalH)

    const hubX = useButterfly ? SVC_W + GAP_RG_SVC + RG_W + GAP_HUB_RG : 0
    const hubY = Math.round((maxH - HUB_H) / 2)

    nodes.push({
      id: 'gw:hub',
      type: 'gwHub',
      position: { x: hubX, y: hubY },
      style: { width: HUB_W, height: HUB_H },
      data: {
        version: overview?.state.applied_version ?? 0,
        entrypoints,
        routeCount: filteredRoutes.length,
        serviceCount: clusters.length,
        policyCount: activePolicies,
        healthyServices,
      } satisfies HubNodeData,
    })

    const placeWing = (list: ServiceCluster[], side: 'left' | 'right', wingTotalH: number) => {
      let curY = Math.round((maxH - wingTotalH) / 2)
      const rgX = side === 'left' ? hubX - GAP_HUB_RG - RG_W : hubX + HUB_W + GAP_HUB_RG
      const svcX = side === 'left' ? rgX - GAP_RG_SVC - SVC_W : rgX + RG_W + GAP_RG_SVC

      for (const c of list) {
        const rgId = `rg:${c.serviceKey}`
        const svcId = `svc:${c.serviceKey}`
        const rgH = Math.max(66, 16 + c.routes.length * 30)
        const rgY = Math.round(curY + (c.rowHeight - rgH) / 2)
        const svcY = Math.round(curY + (c.rowHeight - SVC_H) / 2)

        const rgTone: TopoTone = c.unhealthy ? 'red' : c.hasPolicy ? 'purple' : 'blue'

        nodes.push({
          id: rgId,
          type: 'gwRouteGroup',
          position: { x: rgX, y: rgY },
          style: { width: RG_W, height: rgH },
          data: {
            serviceLabel: c.serviceName,
            tone: rgTone,
            items: c.routes.map((route) => ({
              route,
              policy: policyByRouter.get(route.router),
              canEdit: canConfigure && (!route.protected || policyByRouter.has(route.router)),
            })),
            onSelectRoute: handleSelectRoute,
          } satisfies RouteGroupNodeData,
        })

        nodes.push({
          id: svcId,
          type: 'gwService',
          position: { x: svcX, y: svcY },
          style: { width: SVC_W, height: SVC_H },
          data: {
            tone: c.tone,
            title: c.serviceName,
            fullName: c.serviceKey,
            badge: c.badge,
            badgeColor: c.badgeColor,
            healthyInstances: c.healthyInstances,
            instances: c.instances,
            qps: c.qps,
            p99Ms: c.p99Ms,
            errorRate: c.errorRate,
          } satisfies ServiceNodeData,
        })

        const edgeVariant = c.unhealthy ? 'danger' : c.degraded ? 'warning' : 'success'
        const hasTraffic = !c.unhealthy && (c.qps ?? 0) > 0

        edges.push({
          id: `e:hub->${rgId}`,
          source: 'gw:hub',
          sourceHandle: side === 'left' ? 'left' : 'right',
          target: rgId,
          targetHandle: side === 'left' ? 'right-in' : 'left-in',
          type: 'hybridOrg',
          animated: hasTraffic,
          data: {
            edgeKind: 'horizontal-smooth',
            variant: c.unhealthy ? 'danger' : 'default',
          },
        })

        edges.push({
          id: `e:${rgId}->${svcId}`,
          source: rgId,
          sourceHandle: side === 'left' ? 'left-out' : 'right-out',
          target: svcId,
          targetHandle: side === 'left' ? 'right' : 'left',
          type: 'hybridOrg',
          animated: hasTraffic,
          data: {
            edgeKind: 'horizontal-smooth',
            variant: edgeVariant,
          },
        })

        curY += c.rowHeight + ROW_GAP
      }
    }

    if (leftClusters.length) placeWing(leftClusters, 'left', leftTotalH)
    if (rightClusters.length) placeWing(rightClusters, 'right', rightTotalH)

    return { flowNodes: nodes, flowEdges: edges }
  }, [
    filteredRoutes,
    healthByName,
    overview,
    healthFailed,
    policyByRouter,
    canConfigure,
    handleSelectRoute,
    t,
  ])

  return (
    <GraphCanvas
      nodes={flowNodes}
      edges={flowEdges}
      nodeTypes={TOPO_NODE_TYPES}
      loading={loading}
      emptyText={t('当前筛选条件下无路由拓扑')}
      height="calc(100vh - 280px)"
      exportFileName="gateway-topology"
      fitViewKey={`${filteredRoutes.length}-${filterMode}`}
      toolbarLeft={
        <Space size={6} wrap>
          <Input
            size="small"
            allowClear
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            placeholder={t('过滤路由 / 服务 / 规则')}
            prefix={<SearchOutlined style={{ opacity: 0.55 }} />}
            style={{ width: 205 }}
          />
          <GlassSegmented
            size="sm"
            aria-label={t('拓扑筛选')}
            value={filterMode}
            onChange={(v) => setFilterMode(v as TopoFilter)}
            options={[
              { label: t('全部'), value: 'all' },
              { label: t('异常/降级'), value: 'unhealthy' },
              { label: t('已配策略'), value: 'policy' },
              { label: t('受保护'), value: 'protected' },
            ]}
          />
        </Space>
      }
      legend={
        <>
          <span className="graph-legend-dot-item"><i style={{ background: '#6366f1' }} />{t('网关枢纽')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#0ea5e9' }} />{t('路由组')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#8b5cf6' }} />{t('含访问策略')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#10b981' }} />{t('健康服务')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#f59e0b' }} />{t('降级')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#ef4444' }} />{t('异常/宕机')}</span>
        </>
      }
    />
  )
}
