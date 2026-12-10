import { memo, useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Select, Space, Tag } from 'antd'
import {
  ApartmentOutlined,
  ForkOutlined,
  NumberOutlined,
  PhoneOutlined,
  RetweetOutlined,
  RollbackOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons'
import { Handle, Position, type Edge, type Node, type NodeProps } from '@xyflow/react'
import type { FsIVR, FsIVREntry } from '@/api/cc'
import {
  GraphCanvas,
  layoutLayeredFlow,
  type LayeredEdgeInput,
  type LayeredEdgeVariant,
  type LayeredNodeInput,
} from '@/components/canvas'

type IvrCardTone = 'blue' | 'indigo' | 'green' | 'amber' | 'red' | 'purple' | 'muted'

interface IvrNodeData {
  kind: 'menu' | 'action'
  tone: IvrCardTone
  title: string
  subtitle?: string
  badge?: string
  chips?: string[]
  actionKind?: FsIVREntry['action'] | 'missing'
  ivr?: FsIVR
  [key: string]: unknown
}

function actionIcon(kind?: FsIVREntry['action'] | 'missing') {
  switch (kind) {
    case 'transfer':
      return <PhoneOutlined />
    case 'submenu':
      return <ApartmentOutlined />
    case 'collect':
      return <NumberOutlined />
    case 'replay':
      return <RetweetOutlined />
    case 'back':
      return <RollbackOutlined />
    case 'hangup':
      return <StopOutlined />
    case 'missing':
      return <WarningOutlined />
    default:
      return <ForkOutlined />
  }
}

const IvrFlowNode = memo(function IvrFlowNode({ data }: NodeProps) {
  const payload = data as IvrNodeData
  return (
    <div className={`flow-card is-tone-${payload.tone}`}>
      <Handle id="left" type="target" position={Position.Left} />
      <Handle id="right" type="source" position={Position.Right} />
      <Handle id="bottom" type="source" position={Position.Bottom} />
      <Handle id="bottom-target" type="target" position={Position.Bottom} />
      <div className="flow-card-header">
        <span className="flow-card-title" title={payload.title}>
          <Space size={5}>
            {payload.kind === 'menu' ? <ForkOutlined /> : actionIcon(payload.actionKind)}
            <span>{payload.title}</span>
          </Space>
        </span>
        {payload.badge && (
          <Tag color={payload.kind === 'menu' ? 'geekblue' : undefined} style={{ marginInlineEnd: 0, fontSize: 11 }}>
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

const IVR_NODE_TYPES = {
  ivrNode: IvrFlowNode,
}

function parseCollectTarget(target?: string): { min: string; max: string; next: string } {
  const parts = (target ?? '').split(':')
  if (parts.length < 5) return { min: '1', max: '6', next: '?' }
  return { min: parts[0] || '1', max: parts[1] || '6', next: parts[4] || '?' }
}

interface IvrFlowGraphProps {
  list: FsIVR[]
  loading?: boolean
  onSelectIvr: (ivr: FsIVR) => void
}

export default function IvrFlowGraph({ list, loading = false, onSelectIvr }: IvrFlowGraphProps) {
  const { t } = useTranslation()
  const [rootFilter, setRootFilter] = useState<string>('__all__')

  const { roots, byName } = useMemo(() => {
    const map = new Map(list.map((m) => [m.name, m]))
    const referenced = new Set<string>()
    for (const m of list) {
      for (const e of m.entry_list ?? []) {
        if (e.action === 'submenu' && e.target) referenced.add(e.target)
      }
    }
    const r = list.filter((m) => !referenced.has(m.name))
    return { roots: r.length ? r : list, byName: map }
  }, [list])

  const { flowNodes, flowEdges } = useMemo(() => {
    if (!list.length) return { flowNodes: [] as Node[], flowEdges: [] as Edge[] }

    // 按选定入口收集可达 IVR 集合
    const includedMenus = new Set<string>()
    const collectReachable = (name: string) => {
      if (includedMenus.has(name) || !byName.has(name)) return
      includedMenus.add(name)
      const menu = byName.get(name)!
      for (const e of menu.entry_list ?? []) {
        if (e.action === 'submenu' && e.target) collectReachable(e.target)
      }
    }

    if (rootFilter !== '__all__' && byName.has(rootFilter)) {
      collectReachable(rootFilter)
    } else {
      for (const m of list) includedMenus.add(m.name)
    }

    const inputNodes: LayeredNodeInput<IvrNodeData>[] = []
    const inputEdges: LayeredEdgeInput[] = []
    const rootSet = new Set(roots.map((r) => r.name))

    let menuOrder = 0
    for (const m of list) {
      if (!includedMenus.has(m.name)) continue
      const isRoot = rootSet.has(m.name) || m.name === rootFilter
      inputNodes.push({
        id: `ivr:${m.name}`,
        nodeType: 'ivrNode',
        layer: isRoot ? 0 : undefined,
        order: menuOrder++,
        width: 224,
        height: 76,
        data: {
          kind: 'menu',
          tone: isRoot ? 'indigo' : 'purple',
          title: m.name,
          badge: m.access_number,
          subtitle: m.greeting ? `${t('提示音')}: ${m.greeting}` : t('默认提示音'),
          chips: [
            t('{{n}} 个按键', { n: (m.entry_list ?? []).length }),
            `${Math.round((m.timeout_ms || 8000) / 1000)}s`,
          ],
          ivr: m,
        },
      })
    }

    let leafIdx = 0
    for (const m of list) {
      if (!includedMenus.has(m.name)) continue
      const srcId = `ivr:${m.name}`
      for (const e of m.entry_list ?? []) {
        const keyLabel = `${t('按')} ${e.digits}`
        if (e.action === 'submenu' && e.target && includedMenus.has(e.target)) {
          inputEdges.push({
            id: `e:${m.name}:${e.digits}->ivr:${e.target}`,
            source: srcId,
            target: `ivr:${e.target}`,
            label: keyLabel,
            variant: 'default',
          })
          continue
        }

        const leafId = `leaf:${m.name}:${e.digits}:${leafIdx++}`
        let tone: IvrCardTone = 'blue'
        let edgeVariant: LayeredEdgeVariant = 'default'
        let title = ''
        let subtitle = ''
        let actionKind: FsIVREntry['action'] | 'missing' = e.action

        if (e.action === 'submenu') {
          tone = 'amber'
          edgeVariant = 'warning'
          actionKind = 'missing'
          title = e.target || '?'
          subtitle = t('未找到目标子菜单')
        } else if (e.action === 'transfer') {
          tone = 'blue'
          edgeVariant = 'success'
          title = `${t('转接')} ${e.target || '—'}`
          subtitle = t('分机 / 队列 / 响铃组')
        } else if (e.action === 'collect') {
          const parsed = parseCollectTarget(e.target)
          tone = 'purple'
          title = `${t('收号转')} ${parsed.next}`
          subtitle = t('{{min}}-{{max}} 位按键输入', { min: parsed.min, max: parsed.max })
        } else if (e.action === 'replay') {
          tone = 'muted'
          edgeVariant = 'muted'
          title = t('重播欢迎语')
        } else if (e.action === 'back') {
          tone = 'amber'
          edgeVariant = 'warning'
          title = t('返回上级')
        } else {
          tone = 'red'
          edgeVariant = 'danger'
          title = t('挂断')
        }

        inputNodes.push({
          id: leafId,
          nodeType: 'ivrNode',
          width: 186,
          height: subtitle ? 64 : 48,
          order: leafIdx,
          data: {
            kind: 'action',
            tone,
            title,
            subtitle: subtitle || undefined,
            actionKind,
          },
        })
        inputEdges.push({
          id: `e:${srcId}->${leafId}`,
          source: srcId,
          target: leafId,
          label: keyLabel,
          variant: edgeVariant,
        })
      }
    }

    const laid = layoutLayeredFlow(inputNodes, inputEdges, { colGap: 92, rowGap: 18 })
    const nodes: Node[] = laid.nodes.map((n) => ({
      id: n.id,
      type: n.type,
      position: n.position,
      style: { width: n.width, height: n.height },
      data: n.data,
    }))
    const edges: Edge[] = laid.edges.map((e) => ({
      ...e,
      targetHandle: e.data.edgeKind === 'back-loop' ? 'bottom-target' : e.targetHandle,
    }))
    return { flowNodes: nodes, flowEdges: edges }
  }, [list, byName, roots, rootFilter, t])

  const handleNodeClick = useCallback(
    (_: React.MouseEvent, node: Node) => {
      const payload = node.data as IvrNodeData
      if (payload.kind === 'menu' && payload.ivr) {
        onSelectIvr(payload.ivr)
      }
    },
    [onSelectIvr],
  )

  return (
    <GraphCanvas
      nodes={flowNodes}
      edges={flowEdges}
      nodeTypes={IVR_NODE_TYPES}
      onNodeClick={handleNodeClick}
      loading={loading}
      emptyText={t('暂无导航')}
      height={460}
      exportFileName="ivr-routing"
      fitViewKey={`${list.length}-${rootFilter}`}
      defaultMiniMap={false}
      toolbarLeft={
        <Space size={8} wrap>
          <Select
            size="small"
            value={rootFilter}
            onChange={setRootFilter}
            style={{ width: 210 }}
            options={[
              { value: '__all__', label: t('全部 IVR 入口 ({{n}})', { n: list.length }) },
              ...roots.map((r) => ({
                value: r.name,
                label: `${r.name} (${r.access_number})`,
              })),
            ]}
          />
          <span style={{ fontSize: 12, opacity: 0.72 }}>{t('点击任意 IVR 菜单节点可直接编辑')}</span>
        </Space>
      }
      legend={
        <>
          <span className="graph-legend-dot-item"><i style={{ background: '#6366f1' }} />{t('主入口 IVR')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#8b5cf6' }} />{t('子菜单 / 收号')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#0ea5e9' }} />{t('转接落点')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#f59e0b' }} />{t('返回 / 异常')}</span>
          <span className="graph-legend-dot-item"><i style={{ background: '#ef4444' }} />{t('挂断')}</span>
        </>
      }
    />
  )
}
