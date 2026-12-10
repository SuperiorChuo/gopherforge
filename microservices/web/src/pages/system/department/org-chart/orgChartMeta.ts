import type {
  DepartmentNodeType,
  EmploymentStatus,
  HeadcountStatus,
  OrgChartHeadcount,
  OrgChartMember,
  OrgChartNode,
} from '../../../../types/index.ts'
import type { HybridTreeInput } from '../../../../components/canvas/layouts/hybridOrgLayout.ts'

export const DEPT_NODE_TYPE_META: Record<
  DepartmentNodeType,
  { label: string; color: string; description: string }
> = {
  company: { label: '公司/总部', color: 'geekblue', description: '顶层组织根节点' },
  executive: { label: '分管高管', color: 'default', description: '以负责人卡片形态挂接多个一级部门' },
  dept: { label: '一级部门', color: 'blue', description: '浅蓝部门卡，自动汇总下级实线人数' },
  team: { label: '二级小组', color: 'cyan', description: '浅蓝小组卡，成员默认左挂垂线排布' },
  function: { label: '职能分组', color: 'magenta', description: '粉色专业/职能分组头（如 UI设计、三维模型）' },
  virtual_group: { label: '虚拟工作组', color: 'purple', description: '跨部门协作组，侧重展示兼任/虚线成员' },
}

export const EMPLOYMENT_STATUS_META: Record<
  EmploymentStatus,
  { label: string; color: string }
> = {
  active: { label: '在职', color: 'default' },
  probation: { label: '试用期', color: 'orange' },
  onboarding: { label: '待入职', color: 'green' },
  leaving: { label: '待离职', color: 'red' },
}

export const HEADCOUNT_STATUS_META: Record<
  HeadcountStatus,
  { label: string; color: string }
> = {
  open: { label: '待招聘', color: 'gold' },
  offered: { label: '待入职', color: 'green' },
  filled: { label: '已补齐', color: 'blue' },
  closed: { label: '已关闭', color: 'default' },
}

export const DEFAULT_JOB_LEVELS = ['P1', 'P2', 'P3', 'P4', 'P5', 'M1', 'M2', 'M3', 'M4']

export type OrgLegendFilter = 'all' | 'probation' | 'open' | 'offered' | 'dotted' | 'star'

export interface OrgTreeBuildOptions {
  showMembers: boolean
  groupByPost: boolean
  separateLeaderCard: boolean
  showHeadcounts: boolean
  showDotted: boolean
  legendFilter: OrgLegendFilter
  unassignedPostLabel?: string
  directMembersLabel?: string
}

export type OrgCanvasNodeData =
  | {
      kind: 'dept'
      dept: OrgChartNode
      matched?: boolean
      dimmed?: boolean
      onToggleCollapse?: (id: string) => void
      onQuickAddChild?: (dept: OrgChartNode) => void
    }
  | {
      kind: 'function'
      id: string
      title: string
      count: number
      dept: OrgChartNode
      explicitDept?: OrgChartNode
      matched?: boolean
      dimmed?: boolean
      onToggleCollapse?: (id: string) => void
    }
  | {
      kind: 'person'
      member?: OrgChartMember
      /** 若为高管节点（node_type=executive）或主管槽位，附带其所代表的部门 */
      dept: OrgChartNode
      roleVariant: 'executive' | 'leader' | 'member'
      fallbackTitle?: string
      matched?: boolean
      dimmed?: boolean
      onToggleCollapse?: (id: string) => void
    }
  | {
      kind: 'headcount'
      headcount: OrgChartHeadcount
      dept: OrgChartNode
      matched?: boolean
      dimmed?: boolean
    }

const DEPT_WIDTH = 192
const DEPT_HEIGHT = 68
const EXEC_WIDTH = 186
const EXEC_HEIGHT = 56
const FUNC_WIDTH = 182
const FUNC_HEIGHT = 34
const PERSON_WIDTH = 182
const PERSON_HEIGHT = 54
const HC_WIDTH = 182
const HC_HEIGHT = 54

function memberDisplayName(m: OrgChartMember): string {
  return m.nickname?.trim() || m.username
}

function matchesLegendForMember(m: OrgChartMember, filter: OrgLegendFilter): boolean {
  if (filter === 'all') return true
  if (filter === 'probation') return m.employment_status === 'probation'
  if (filter === 'dotted') return m.relation_type !== 'primary'
  if (filter === 'star') return m.org_tags?.includes('star') ?? false
  if (filter === 'offered') return m.employment_status === 'onboarding'
  return false
}

function matchesLegendForHeadcount(hc: OrgChartHeadcount, filter: OrgLegendFilter): boolean {
  if (filter === 'all') return true
  if (filter === 'open') return hc.status === 'open'
  if (filter === 'offered') return hc.status === 'offered'
  return false
}

function buildMemberLeaf(
  dept: OrgChartNode,
  m: OrgChartMember,
  filter: OrgLegendFilter,
): HybridTreeInput<OrgCanvasNodeData> {
  const isDotted = m.relation_type !== 'primary'
  const dimmed = filter !== 'all' && !matchesLegendForMember(m, filter)
  const display = memberDisplayName(m)
  return {
    id: `member:${dept.id}:${m.user_id}:${m.relation_type}`,
    nodeType: 'orgPerson',
    width: PERSON_WIDTH,
    height: PERSON_HEIGHT,
    edgeVariant: isDotted ? 'dashed' : 'solid',
    searchText: [display, m.username, m.job_level, m.primary_post_name, dept.name, m.role_title]
      .filter(Boolean)
      .join(' '),
    data: {
      kind: 'person',
      member: m,
      dept,
      roleVariant: 'member',
      dimmed,
    },
  }
}

function buildHeadcountLeaf(
  dept: OrgChartNode,
  hc: OrgChartHeadcount,
  filter: OrgLegendFilter,
): HybridTreeInput<OrgCanvasNodeData> {
  const dimmed = filter !== 'all' && !matchesLegendForHeadcount(hc, filter)
  return {
    id: `hc:${hc.id}`,
    nodeType: 'orgHeadcount',
    width: HC_WIDTH,
    height: HC_HEIGHT,
    edgeVariant: 'solid',
    searchText: [hc.title, hc.candidate_name, hc.job_level, hc.post_name, dept.name]
      .filter(Boolean)
      .join(' '),
    data: {
      kind: 'headcount',
      headcount: hc,
      dept,
      dimmed,
    },
  }
}

/**
 * 将后端返回的 HR OrgChartNode 树转换为混合布局输入树：
 * - executive 节点渲染为灰色负责人卡，直接下挂子部门横排；
 * - function 节点渲染为粉色职能分组头，下挂成员左挂垂线；
 * - dept/team 节点渲染为浅蓝卡，若设主管且开启主管独立成卡则插入主管卡，再挂子部门或职能分组/成员；
 * - 叶子部门若开启按岗位分组且成员含岗位，自动聚成粉色职能分组（≥2 组横排如“设计组”，单组纵排如“运营组”）。
 */
export function buildOrgHybridTree(
  roots: OrgChartNode[],
  opts: OrgTreeBuildOptions,
): HybridTreeInput<OrgCanvasNodeData>[] {
  const buildLeavesForDept = (
    dept: OrgChartNode,
    excludeLeaderUserId: number | null,
    excludeLeaderName?: string | null,
  ): { items: HybridTreeInput<OrgCanvasNodeData>[]; layoutHint: 'horizontal' | 'vertical-spine' } => {
    const normalizedExclude = excludeLeaderName?.trim().toLowerCase() || ''
    const members = opts.showMembers
      ? (dept.members ?? []).filter((m) => {
          if (excludeLeaderUserId && m.user_id === excludeLeaderUserId) return false
          if (
            normalizedExclude &&
            (m.username.toLowerCase() === normalizedExclude ||
              (m.nickname ?? '').trim().toLowerCase() === normalizedExclude)
          ) {
            return false
          }
          if (!opts.showDotted && m.relation_type !== 'primary') return false
          return true
        })
      : []

    const activeHeadcounts = opts.showHeadcounts
      ? (dept.headcounts ?? []).filter((hc) => hc.status === 'open' || hc.status === 'offered')
      : []

    if (!members.length && !activeHeadcounts.length) {
      return { items: [], layoutHint: 'vertical-spine' }
    }

    // 若部门本身已是显式 function 节点，或关闭按岗位分组，则成员与 HC 直接左挂垂线堆叠
    const hasSubDepts = (dept.children?.length ?? 0) > 0
    if (!opts.groupByPost || dept.node_type === 'function' || hasSubDepts) {
      const items = [
        ...members.map((m) => buildMemberLeaf(dept, m, opts.legendFilter)),
        ...activeHeadcounts.map((hc) => buildHeadcountLeaf(dept, hc, opts.legendFilter)),
      ]
      return { items, layoutHint: 'vertical-spine' }
    }

    // 叶子部门按主岗位聚合成粉色职能分组
    const groupOrder: string[] = []
    const groupMap = new Map<string, HybridTreeInput<OrgCanvasNodeData>[]>()
    let hasNamedPost = false

    const pushToGroup = (groupKey: string, leaf: HybridTreeInput<OrgCanvasNodeData>) => {
      if (!groupMap.has(groupKey)) {
        groupOrder.push(groupKey)
        groupMap.set(groupKey, [])
      }
      groupMap.get(groupKey)!.push(leaf)
    }

    const fallbackLabel = opts.unassignedPostLabel ?? '通用成员'
    for (const m of members) {
      const postName = m.primary_post_name?.trim()
      if (postName) hasNamedPost = true
      pushToGroup(postName || fallbackLabel, buildMemberLeaf(dept, m, opts.legendFilter))
    }
    for (const hc of activeHeadcounts) {
      const postName = hc.post_name?.trim()
      if (postName) hasNamedPost = true
      pushToGroup(postName || fallbackLabel, buildHeadcountLeaf(dept, hc, opts.legendFilter))
    }

    // 如果整个部门的成员都没配岗位，不强行包一层空粉色分组，直接左挂垂线展示
    if (!hasNamedPost) {
      const items = [
        ...members.map((m) => buildMemberLeaf(dept, m, opts.legendFilter)),
        ...activeHeadcounts.map((hc) => buildHeadcountLeaf(dept, hc, opts.legendFilter)),
      ]
      return { items, layoutHint: 'vertical-spine' }
    }

    const functionNodes: HybridTreeInput<OrgCanvasNodeData>[] = groupOrder.map((groupTitle, idx) => {
      const kids = groupMap.get(groupTitle)!
      const fnId = `fn:${dept.id}:${idx}:${groupTitle}`
      return {
        id: fnId,
        nodeType: 'orgFunction',
        width: FUNC_WIDTH,
        height: FUNC_HEIGHT,
        childrenLayout: 'vertical-spine',
        searchText: `${groupTitle} ${dept.name}`,
        data: {
          kind: 'function',
          id: fnId,
          title: groupTitle,
          count: kids.length,
          dept,
          dimmed: opts.legendFilter !== 'all' && kids.every((k) => Boolean(k.data.dimmed)),
        },
        children: kids,
      }
    })

    // 2 个及以上粉色职能组横排（复刻“设计组 → 三维模型 / 平面设计”），单个组纵排（复刻“运营组 → 社群客服”）
    return {
      items: functionNodes,
      layoutHint: functionNodes.length >= 2 ? 'horizontal' : 'vertical-spine',
    }
  }

  const convert = (dept: OrgChartNode): HybridTreeInput<OrgCanvasNodeData> => {
    const deptId = `dept:${dept.id}`
    const childDepts = (dept.children ?? []).map(convert)

    // 情况 1：分管高管节点（红框“黄政文M3”、右侧“杜宝珠M3”）
    if (dept.node_type === 'executive') {
      const leader = dept.leader_member ?? undefined
      const { items: directLeaves } = buildLeavesForDept(dept, leader?.user_id ?? null)
      const allChildren = [...childDepts, ...directLeaves]
      const titleText = leader ? memberDisplayName(leader) : dept.leader || dept.name
      const dimmed =
        opts.legendFilter !== 'all' &&
        (!leader || !matchesLegendForMember(leader, opts.legendFilter))

      return {
        id: deptId,
        nodeType: 'orgPerson',
        width: EXEC_WIDTH,
        height: EXEC_HEIGHT,
        childrenLayout: childDepts.length > 0 ? 'horizontal' : 'vertical-spine',
        searchText: [dept.name, dept.code, titleText, leader?.job_level].filter(Boolean).join(' '),
        data: {
          kind: 'person',
          member: leader,
          dept,
          roleVariant: 'executive',
          fallbackTitle: titleText,
          dimmed,
        },
        children: allChildren,
      }
    }

    // 情况 2：显式职能分组节点（粉色卡片）
    if (dept.node_type === 'function') {
      const { items: directLeaves } = buildLeavesForDept(dept, null)
      const allChildren = [...childDepts, ...directLeaves]
      return {
        id: deptId,
        nodeType: 'orgFunction',
        width: FUNC_WIDTH,
        height: FUNC_HEIGHT,
        childrenLayout: childDepts.length > 0 ? 'horizontal' : 'vertical-spine',
        searchText: [dept.name, dept.code].filter(Boolean).join(' '),
        data: {
          kind: 'function',
          id: deptId,
          title: dept.name,
          count: dept.total_count + dept.dotted_count,
          dept,
          explicitDept: dept,
        },
        children: allChildren,
      }
    }

    // 情况 3：标准公司/部门/小组/虚拟工作组（浅蓝卡片）
    const hasSeparateLeader =
      opts.separateLeaderCard &&
      Boolean(dept.leader_member || (dept.leader && dept.leader.trim().length > 0))
    const hasInlineLeaderWithChildren =
      !hasSeparateLeader &&
      childDepts.length > 0 &&
      Boolean(dept.leader_member || (dept.leader && dept.leader.trim().length > 0))
    const excludeLeaderId =
      (hasSeparateLeader || hasInlineLeaderWithChildren) && dept.leader_member
        ? dept.leader_member.user_id
        : null
    const excludeLeaderName =
      (hasSeparateLeader || hasInlineLeaderWithChildren) && !dept.leader_member
        ? (dept.leader ?? null)
        : null
    const { items: leafItems, layoutHint } = buildLeavesForDept(
      dept,
      excludeLeaderId,
      excludeLeaderName,
    )

    let subChildren: HybridTreeInput<OrgCanvasNodeData>[] = []
    let subLayout: 'horizontal' | 'vertical-spine' = 'horizontal'

    if (childDepts.length > 0 && leafItems.length > 0) {
      // 同时有子部门和直属非主管成员：直属成员收进一个粉色/轻量分组列，和子部门并排避免冲突
      const directGroupId = `fn:${dept.id}:direct`
      const directGroup: HybridTreeInput<OrgCanvasNodeData> = {
        id: directGroupId,
        nodeType: 'orgFunction',
        width: FUNC_WIDTH,
        height: FUNC_HEIGHT,
        childrenLayout: 'vertical-spine',
        searchText: `${dept.name} ${opts.directMembersLabel ?? '直属成员'}`,
        data: {
          kind: 'function',
          id: directGroupId,
          title: opts.directMembersLabel ?? '直属成员',
          count: leafItems.length,
          dept,
        },
        children: leafItems,
      }
      subChildren = [...childDepts, directGroup]
      subLayout = 'horizontal'
    } else if (childDepts.length > 0) {
      subChildren = childDepts
      subLayout = 'horizontal'
    } else {
      subChildren = leafItems
      subLayout = layoutHint
    }

    // 若开启“主管独立成卡”，在部门卡正下方插入主管灰卡，由主管卡承接所有子节点
    if (hasSeparateLeader) {
      const lm = dept.leader_member ?? undefined
      const leaderId = `leader:${dept.id}`
      const leaderName = lm ? memberDisplayName(lm) : dept.leader || ''
      const leaderDimmed =
        opts.legendFilter !== 'all' && (!lm || !matchesLegendForMember(lm, opts.legendFilter))
      const leaderNode: HybridTreeInput<OrgCanvasNodeData> = {
        id: leaderId,
        nodeType: 'orgPerson',
        width: EXEC_WIDTH,
        height: EXEC_HEIGHT,
        childrenLayout: subLayout,
        searchText: [leaderName, lm?.username, lm?.job_level, dept.name].filter(Boolean).join(' '),
        data: {
          kind: 'person',
          member: lm,
          dept,
          roleVariant: 'leader',
          fallbackTitle: leaderName,
          dimmed: leaderDimmed,
        },
        children: subChildren,
      }
      return {
        id: deptId,
        nodeType: 'orgDept',
        width: DEPT_WIDTH,
        height: DEPT_HEIGHT,
        childrenLayout: 'horizontal',
        searchText: [dept.name, dept.code, leaderName].filter(Boolean).join(' '),
        data: {
          kind: 'dept',
          dept,
        },
        children: [leaderNode],
      }
    }

    return {
      id: deptId,
      nodeType: 'orgDept',
      width: DEPT_WIDTH,
      height: DEPT_HEIGHT,
      childrenLayout: subLayout,
      searchText: [dept.name, dept.code, dept.leader, dept.leader_member?.nickname]
        .filter(Boolean)
        .join(' '),
      data: {
        kind: 'dept',
        dept,
      },
      children: subChildren,
    }
  }

  return roots.map(convert)
}
