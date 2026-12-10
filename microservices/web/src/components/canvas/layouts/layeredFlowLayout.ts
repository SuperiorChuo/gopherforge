/**
 * 纯 TypeScript 左→右分层有向图布局引擎（零 React/DOM 依赖，可直接单测）。
 *
 * 适用于：
 * - 呼叫中心 IVR 语音导航路由图（接入号 → 主菜单 → 子菜单/转接/收号/挂断，含环路保护）
 * - 权限诊断授权溯源图（用户 → 角色/套餐/数据范围 → 裁决 → 资源API → 绑定菜单）
 * - 网关路由与微服务健康拓扑（入口 → 路由规则 → 策略中间件 → 上游微服务）
 */

export type LayeredEdgeVariant = 'default' | 'success' | 'danger' | 'warning' | 'muted' | 'dashed'

export interface LayeredNodeInput<T = Record<string, unknown>> {
  id: string
  nodeType: string
  /** 显式列号（从 0 起）；省略时按拓扑入度自动计算并带环路保护 */
  layer?: number
  /** 同层内稳定排序权重 */
  order?: number
  width: number
  height: number
  searchText?: string
  data: T
}

export interface LayeredEdgeInput {
  id: string
  source: string
  target: string
  label?: string
  variant?: LayeredEdgeVariant
  animated?: boolean
}

export interface LayeredLayoutOptions {
  /** 列间横向间距 */
  colGap?: number
  /** 同列节点纵向间距 */
  rowGap?: number
}

export interface LayeredPositionedNode<T = Record<string, unknown>> {
  id: string
  type: string
  position: { x: number; y: number }
  width: number
  height: number
  layer: number
  data: T
}

export interface LayeredPositionedEdge {
  id: string
  source: string
  target: string
  sourceHandle: string
  targetHandle: string
  type: 'hybridOrg'
  animated?: boolean
  data: {
    edgeKind: 'horizontal-smooth' | 'back-loop'
    variant: LayeredEdgeVariant
    label?: string
  }
}

export interface LayeredLayoutResult<T = Record<string, unknown>> {
  nodes: LayeredPositionedNode<T>[]
  edges: LayeredPositionedEdge[]
  width: number
  height: number
}

/**
 * 为未指定 layer 的节点按 Kahn/BFS 分配列层级；若存在环（例如 IVR 子菜单回指主菜单），
 * 回边不会死循环，并会被标记为 back-loop 虚线回环。
 */
function assignLayers<T>(
  nodes: LayeredNodeInput<T>[],
  edges: LayeredEdgeInput[],
): Map<string, number> {
  const layerMap = new Map<string, number>()
  const nodeIds = new Set(nodes.map((n) => n.id))
  const inDegree = new Map<string, number>()
  const outgoing = new Map<string, string[]>()

  for (const n of nodes) {
    inDegree.set(n.id, 0)
    outgoing.set(n.id, [])
    if (typeof n.layer === 'number') {
      layerMap.set(n.id, Math.max(0, Math.floor(n.layer)))
    }
  }

  for (const e of edges) {
    if (!nodeIds.has(e.source) || !nodeIds.has(e.target) || e.source === e.target) continue
    outgoing.get(e.source)!.push(e.target)
    inDegree.set(e.target, (inDegree.get(e.target) ?? 0) + 1)
  }

  // 所有节点已显式给 layer 时直接返回
  if (layerMap.size === nodes.length) return layerMap

  // 先用 DFS 识别并剔除环回边，避免环路把起点层号反复推高
  const color = new Map<string, 0 | 1 | 2>()
  const backEdges = new Set<string>()
  const dfsOrder: string[] = []

  // 起点优先：显式 layer 最小的节点、入度最小的节点在前
  const sortedStarts = [...nodes].sort((a, b) => {
    const la = a.layer ?? Number.MAX_SAFE_INTEGER
    const lb = b.layer ?? Number.MAX_SAFE_INTEGER
    if (la !== lb) return la - lb
    return (inDegree.get(a.id) ?? 0) - (inDegree.get(b.id) ?? 0)
  })

  const dfs = (u: string) => {
    color.set(u, 1)
    for (const v of outgoing.get(u) ?? []) {
      const c = color.get(v) ?? 0
      if (c === 1) {
        backEdges.add(`${u}\u0000${v}`)
      } else if (c === 0) {
        dfs(v)
      }
    }
    color.set(u, 2)
    dfsOrder.push(u)
  }

  for (const n of sortedStarts) {
    if ((color.get(n.id) ?? 0) === 0) dfs(n.id)
  }

  // 在无环 DAG 上按拓扑逆序（dfsOrder.reverse）做单遍最长路分层
  const topo = dfsOrder.reverse()
  const explicit = new Set(nodes.filter((n) => typeof n.layer === 'number').map((n) => n.id))
  for (const u of topo) {
    if (!layerMap.has(u)) layerMap.set(u, 0)
    const curLayer = layerMap.get(u)!
    for (const v of outgoing.get(u) ?? []) {
      if (backEdges.has(`${u}\u0000${v}`) || explicit.has(v)) continue
      const candidate = curLayer + 1
      if ((layerMap.get(v) ?? -1) < candidate) {
        layerMap.set(v, candidate)
      }
    }
  }

  for (const n of nodes) {
    if (!layerMap.has(n.id)) layerMap.set(n.id, 0)
  }
  return layerMap
}

export function layoutLayeredFlow<T = Record<string, unknown>>(
  inputNodes: LayeredNodeInput<T>[],
  inputEdges: LayeredEdgeInput[],
  options: LayeredLayoutOptions = {},
): LayeredLayoutResult<T> {
  if (!inputNodes.length) {
    return { nodes: [], edges: [], width: 0, height: 0 }
  }

  const colGap = options.colGap ?? 96
  const rowGap = options.rowGap ?? 20
  const layerMap = assignLayers(inputNodes, inputEdges)

  // 按层聚合
  const columns = new Map<number, LayeredNodeInput<T>[]>()
  for (const n of inputNodes) {
    const layer = layerMap.get(n.id) ?? 0
    const list = columns.get(layer) ?? []
    list.push(n)
    columns.set(layer, list)
  }

  const sortedLayers = Array.from(columns.keys()).sort((a, b) => a - b)

  // 入边映射用于重心法减少边交叉
  const incomingSources = new Map<string, string[]>()
  for (const e of inputEdges) {
    if (e.source === e.target) continue
    const list = incomingSources.get(e.target) ?? []
    list.push(e.source)
    incomingSources.set(e.target, list)
  }

  // 计算每列宽度与重心排序后的临时高度
  const colWidths = new Map<number, number>()
  const colHeights = new Map<number, number>()
  const tempCenterY = new Map<string, number>()

  for (const layer of sortedLayers) {
    const colNodes = columns.get(layer)!
    colNodes.sort((a, b) => {
      // 显式 order 优先；否则按入边前驱重心排序
      if (a.order !== undefined && b.order !== undefined && a.order !== b.order) {
        return a.order - b.order
      }
      const aSources = (incomingSources.get(a.id) ?? []).filter((s) => tempCenterY.has(s))
      const bSources = (incomingSources.get(b.id) ?? []).filter((s) => tempCenterY.has(s))
      if (aSources.length > 0 && bSources.length > 0) {
        const aAvg = aSources.reduce((sum, s) => sum + (tempCenterY.get(s) ?? 0), 0) / aSources.length
        const bAvg = bSources.reduce((sum, s) => sum + (tempCenterY.get(s) ?? 0), 0) / bSources.length
        if (Math.abs(aAvg - bAvg) > 1) return aAvg - bAvg
      }
      return (a.order ?? 0) - (b.order ?? 0)
    })

    let maxW = 0
    let totalH = 0
    for (let i = 0; i < colNodes.length; i++) {
      const n = colNodes[i]
      if (n.width > maxW) maxW = n.width
      tempCenterY.set(n.id, totalH + n.height / 2)
      totalH += n.height + (i < colNodes.length - 1 ? rowGap : 0)
    }
    colWidths.set(layer, maxW)
    colHeights.set(layer, totalH)
  }

  const maxColHeight = Math.max(...Array.from(colHeights.values()), 0)

  // 生成最终节点坐标（短列相对最高列垂直居中）
  const positionedNodes: LayeredPositionedNode<T>[] = []
  let curX = 0
  for (let cIdx = 0; cIdx < sortedLayers.length; cIdx++) {
    const layer = sortedLayers[cIdx]
    const colNodes = columns.get(layer)!
    const colW = colWidths.get(layer) ?? 0
    const colH = colHeights.get(layer) ?? 0
    let curY = Math.max(0, (maxColHeight - colH) / 2)

    for (const n of colNodes) {
      positionedNodes.push({
        id: n.id,
        type: n.nodeType,
        position: { x: Math.round(curX), y: Math.round(curY) },
        width: n.width,
        height: n.height,
        layer,
        data: n.data,
      })
      curY += n.height + rowGap
    }
    curX += colW + (cIdx < sortedLayers.length - 1 ? colGap : 0)
  }

  const validIds = new Set(inputNodes.map((n) => n.id))
  const positionedEdges: LayeredPositionedEdge[] = inputEdges
    .filter((e) => validIds.has(e.source) && validIds.has(e.target))
    .map((e) => {
      const srcLayer = layerMap.get(e.source) ?? 0
      const tgtLayer = layerMap.get(e.target) ?? 0
      const isBackLoop = tgtLayer <= srcLayer
      return {
        id: e.id,
        source: e.source,
        target: e.target,
        sourceHandle: isBackLoop ? 'bottom' : 'right',
        targetHandle: isBackLoop ? 'bottom' : 'left',
        type: 'hybridOrg',
        animated: e.animated,
        data: {
          edgeKind: isBackLoop ? 'back-loop' : 'horizontal-smooth',
          variant: isBackLoop ? 'dashed' : (e.variant ?? 'default'),
          label: e.label,
        },
      }
    })

  return {
    nodes: positionedNodes,
    edges: positionedEdges,
    width: Math.round(curX),
    height: Math.round(maxColHeight),
  }
}
