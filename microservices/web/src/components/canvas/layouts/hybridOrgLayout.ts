/**
 * 纯 TypeScript 混合组织树布局引擎（零 React/DOM 依赖，可直接单测）。
 *
 * 布局规则：
 * - 'horizontal'：子节点横向并排，父节点居中悬于子节点之上，边为正交 T 型折线（共享同一条水平母线 busY）。
 * - 'vertical-spine'：子节点沿父节点左下垂线纵向堆叠，边为左挂 L 型折线（复刻企业 HR 组织图末级小组列表）。
 * - 'auto'：若任意子节点自身仍包含子节点（或存在 ≥2 个分组节点），自动选 'horizontal'；否则全叶节点选 'vertical-spine'。
 */

export type HybridLayoutMode = 'horizontal' | 'vertical-spine'

export interface HybridTreeInput<T = Record<string, unknown>> {
  id: string
  nodeType: string
  width: number
  height: number
  childrenLayout?: HybridLayoutMode | 'auto'
  edgeVariant?: 'solid' | 'dashed'
  edgeLabel?: string
  searchText?: string
  data: T
  children?: HybridTreeInput<T>[]
}

export interface HybridLayoutOptions {
  /** 横排子树间距 */
  hGap?: number
  /** 横排上下层级垂直间距 */
  vGap?: number
  /** 竖排左挂垂线：垂线距父节点左边缘的偏移量 */
  spineOffset?: number
  /** 竖排左挂垂线：子节点左边缘距父节点左边缘的缩进量 */
  spineIndent?: number
  /** 竖排左挂垂线：首个子节点距父节点底部的间距 */
  spineTopGap?: number
  /** 竖排左挂垂线：相邻子节点纵向间距 */
  spineGap?: number
  /** 多个根节点之间的横向间距 */
  rootGap?: number
  /** 已折叠的节点 ID 集合（其子节点不参与布局，但在节点数据上附带 hiddenDescendantCount） */
  collapsedIds?: ReadonlySet<string>
}

export interface HybridPositionedNode<T = Record<string, unknown>> {
  id: string
  type: string
  position: { x: number; y: number }
  width: number
  height: number
  data: T & {
    __layout: {
      collapsed: boolean
      hasChildren: boolean
      hiddenDescendantCount: number
      childrenLayout: HybridLayoutMode
      parentLayout: HybridLayoutMode | 'root'
      spineOffset: number
    }
  }
}

export interface HybridPositionedEdge {
  id: string
  source: string
  target: string
  sourceHandle: string
  targetHandle: string
  type: 'hybridOrg'
  data: {
    edgeKind: 'top-down' | 'left-spine'
    variant: 'solid' | 'dashed'
    busY?: number
    label?: string
  }
}

export interface HybridLayoutResult<T = Record<string, unknown>> {
  nodes: HybridPositionedNode<T>[]
  edges: HybridPositionedEdge[]
  width: number
  height: number
}

interface MeasuredBox<T> {
  input: HybridTreeInput<T>
  /** 子树整体宽度 */
  subW: number
  /** 子树整体高度 */
  subH: number
  /** 当前节点相对子树左边界的 X 偏移 */
  nodeOffsetX: number
  /** 生效的子节点排布模式 */
  effectiveMode: HybridLayoutMode
  collapsed: boolean
  hasChildren: boolean
  hiddenDescendantCount: number
  children: MeasuredBox<T>[]
}

const DEFAULTS: Required<Omit<HybridLayoutOptions, 'collapsedIds'>> = {
  hGap: 24,
  vGap: 42,
  spineOffset: 10,
  spineIndent: 22,
  spineTopGap: 10,
  spineGap: 8,
  rootGap: 48,
}

function countAllDescendants<T>(node: HybridTreeInput<T>): number {
  const kids = node.children ?? []
  let total = kids.length
  for (const child of kids) {
    total += countAllDescendants(child)
  }
  return total
}

function resolveMode<T>(node: HybridTreeInput<T>, kids: HybridTreeInput<T>[]): HybridLayoutMode {
  if (node.childrenLayout === 'horizontal' || node.childrenLayout === 'vertical-spine') {
    return node.childrenLayout
  }
  if (kids.length === 0) return 'horizontal'
  // 任意子节点仍有子节点时，按横向树展开；否则统一走左挂垂线纵排（紧凑）
  const hasBranchChild = kids.some((k) => (k.children?.length ?? 0) > 0)
  return hasBranchChild ? 'horizontal' : 'vertical-spine'
}

function measure<T>(
  node: HybridTreeInput<T>,
  cfg: Required<Omit<HybridLayoutOptions, 'collapsedIds'>>,
  collapsedIds: ReadonlySet<string>,
): MeasuredBox<T> {
  const rawKids = node.children ?? []
  const hasChildren = rawKids.length > 0
  const collapsed = hasChildren && collapsedIds.has(node.id)
  const hiddenDescendantCount = collapsed ? countAllDescendants(node) : 0
  const visibleKids = collapsed ? [] : rawKids
  const effectiveMode = resolveMode(node, visibleKids)

  if (visibleKids.length === 0) {
    return {
      input: node,
      subW: node.width,
      subH: node.height,
      nodeOffsetX: 0,
      effectiveMode,
      collapsed,
      hasChildren,
      hiddenDescendantCount,
      children: [],
    }
  }

  const measuredKids = visibleKids.map((k) => measure(k, cfg, collapsedIds))

  if (effectiveMode === 'vertical-spine') {
    let maxChildW = 0
    let stackH = cfg.spineTopGap
    for (let i = 0; i < measuredKids.length; i++) {
      const child = measuredKids[i]
      if (child.subW > maxChildW) maxChildW = child.subW
      stackH += child.subH + (i < measuredKids.length - 1 ? cfg.spineGap : 0)
    }
    const subW = Math.max(node.width, cfg.spineIndent + maxChildW)
    return {
      input: node,
      subW,
      subH: node.height + stackH,
      nodeOffsetX: 0,
      effectiveMode,
      collapsed,
      hasChildren,
      hiddenDescendantCount,
      children: measuredKids,
    }
  }

  // horizontal 模式
  let childrenTotalW = 0
  let maxChildH = 0
  for (let i = 0; i < measuredKids.length; i++) {
    const child = measuredKids[i]
    childrenTotalW += child.subW + (i < measuredKids.length - 1 ? cfg.hGap : 0)
    if (child.subH > maxChildH) maxChildH = child.subH
  }

  const subW = Math.max(node.width, childrenTotalW)
  // 父节点居中对齐到「首子节点中心 ~ 末子节点中心」中点，使折线最对称
  const firstChild = measuredKids[0]
  const lastChild = measuredKids[measuredKids.length - 1]
  const childrenStartX = (subW - childrenTotalW) / 2
  const firstAnchorX = childrenStartX + firstChild.nodeOffsetX + firstChild.input.width / 2
  const lastAnchorX =
    childrenStartX +
    childrenTotalW -
    lastChild.subW +
    lastChild.nodeOffsetX +
    lastChild.input.width / 2
  const idealCenterX = (firstAnchorX + lastAnchorX) / 2
  const clampedOffsetX = Math.max(0, Math.min(subW - node.width, idealCenterX - node.width / 2))

  return {
    input: node,
    subW,
    subH: node.height + cfg.vGap + maxChildH,
    nodeOffsetX: clampedOffsetX,
    effectiveMode,
    collapsed,
    hasChildren,
    hiddenDescendantCount,
    children: measuredKids,
  }
}

function place<T>(
  box: MeasuredBox<T>,
  originX: number,
  originY: number,
  parentLayout: HybridLayoutMode | 'root',
  cfg: Required<Omit<HybridLayoutOptions, 'collapsedIds'>>,
  nodes: HybridPositionedNode<T>[],
  edges: HybridPositionedEdge[],
): void {
  const nodeX = Math.round(originX + box.nodeOffsetX)
  const nodeY = Math.round(originY)

  nodes.push({
    id: box.input.id,
    type: box.input.nodeType,
    position: { x: nodeX, y: nodeY },
    width: box.input.width,
    height: box.input.height,
    data: {
      ...box.input.data,
      __layout: {
        collapsed: box.collapsed,
        hasChildren: box.hasChildren,
        hiddenDescendantCount: box.hiddenDescendantCount,
        childrenLayout: box.effectiveMode,
        parentLayout,
        spineOffset: cfg.spineOffset,
      },
    },
  })

  if (box.children.length === 0) return

  if (box.effectiveMode === 'vertical-spine') {
    let curY = nodeY + box.input.height + cfg.spineTopGap
    const childOriginX = nodeX + cfg.spineIndent
    for (const child of box.children) {
      place(child, childOriginX, curY, 'vertical-spine', cfg, nodes, edges)
      edges.push({
        id: `e:${box.input.id}->${child.input.id}`,
        source: box.input.id,
        target: child.input.id,
        sourceHandle: 'bottom-left',
        targetHandle: 'left',
        type: 'hybridOrg',
        data: {
          edgeKind: 'left-spine',
          variant: child.input.edgeVariant ?? 'solid',
          label: child.input.edgeLabel,
        },
      })
      curY += child.subH + cfg.spineGap
    }
    return
  }

  // horizontal 排布
  let childrenTotalW = 0
  for (let i = 0; i < box.children.length; i++) {
    childrenTotalW += box.children[i].subW + (i < box.children.length - 1 ? cfg.hGap : 0)
  }
  let curX = originX + (box.subW - childrenTotalW) / 2
  const childY = nodeY + box.input.height + cfg.vGap
  const busY = Math.round(nodeY + box.input.height + cfg.vGap / 2)

  for (const child of box.children) {
    place(child, curX, childY, 'horizontal', cfg, nodes, edges)
    edges.push({
      id: `e:${box.input.id}->${child.input.id}`,
      source: box.input.id,
      target: child.input.id,
      sourceHandle: 'bottom',
      targetHandle: 'top',
      type: 'hybridOrg',
      data: {
        edgeKind: 'top-down',
        variant: child.input.edgeVariant ?? 'solid',
        busY,
        label: child.input.edgeLabel,
      },
    })
    curX += child.subW + cfg.hGap
  }
}

/** 计算多棵混合组织树的完整节点坐标与连线。 */
export function layoutHybridOrgTree<T = Record<string, unknown>>(
  roots: HybridTreeInput<T>[],
  options: HybridLayoutOptions = {},
): HybridLayoutResult<T> {
  if (!roots.length) {
    return { nodes: [], edges: [], width: 0, height: 0 }
  }
  const cfg = {
    hGap: options.hGap ?? DEFAULTS.hGap,
    vGap: options.vGap ?? DEFAULTS.vGap,
    spineOffset: options.spineOffset ?? DEFAULTS.spineOffset,
    spineIndent: options.spineIndent ?? DEFAULTS.spineIndent,
    spineTopGap: options.spineTopGap ?? DEFAULTS.spineTopGap,
    spineGap: options.spineGap ?? DEFAULTS.spineGap,
    rootGap: options.rootGap ?? DEFAULTS.rootGap,
  }
  const collapsedIds = options.collapsedIds ?? new Set<string>()
  const measuredRoots = roots.map((r) => measure(r, cfg, collapsedIds))

  const nodes: HybridPositionedNode<T>[] = []
  const edges: HybridPositionedEdge[] = []
  let curX = 0
  let maxH = 0

  for (let i = 0; i < measuredRoots.length; i++) {
    const box = measuredRoots[i]
    place(box, curX, 0, 'root', cfg, nodes, edges)
    curX += box.subW + (i < measuredRoots.length - 1 ? cfg.rootGap : 0)
    if (box.subH > maxH) maxH = box.subH
  }

  return {
    nodes,
    edges,
    width: Math.round(curX),
    height: Math.round(maxH),
  }
}

/**
 * 搜索匹配节点并返回命中的节点 ID 及其所有祖先节点 ID（用于自动展开折叠路径）。
 */
export function findTreeMatchesWithAncestors<T>(
  roots: HybridTreeInput<T>[],
  keyword: string,
): { matchedIds: string[]; ancestorIds: string[] } {
  const q = keyword.trim().toLowerCase()
  if (!q) return { matchedIds: [], ancestorIds: [] }

  const matchedIds: string[] = []
  const ancestorSet = new Set<string>()

  const dfs = (node: HybridTreeInput<T>, path: string[]) => {
    const hay = (node.searchText ?? '').toLowerCase()
    if (hay.includes(q)) {
      matchedIds.push(node.id)
      for (const anc of path) ancestorSet.add(anc)
    }
    const nextPath = [...path, node.id]
    for (const child of node.children ?? []) {
      dfs(child, nextPath)
    }
  }

  for (const root of roots) dfs(root, [])
  return { matchedIds, ancestorIds: Array.from(ancestorSet) }
}

/** 收集树中所有包含子节点的节点 ID（支持全部收起/展开）。 */
export function collectCollapsibleIds<T>(roots: HybridTreeInput<T>[]): string[] {
  const ids: string[] = []
  const walk = (node: HybridTreeInput<T>) => {
    if (node.children?.length) {
      ids.push(node.id)
      for (const child of node.children) walk(child)
    }
  }
  for (const root of roots) walk(root)
  return ids
}
