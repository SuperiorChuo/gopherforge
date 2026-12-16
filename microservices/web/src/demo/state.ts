import type {
  Department,
  DepartmentNodeType,
  EmploymentStatus,
  HeadcountStatus,
  OrgChartHeadcount,
  OrgChartMember,
  OrgChartNode,
  OrgChartResponse,
} from '@/types'
import { permissions } from './menus'
import { daysAgo } from './types'

export const roles = [
  { id: 1, name: '超级管理员', code: 'super_admin', description: '拥有全部权限', data_scope: 'all', created_at: daysAgo(90) },
  { id: 2, name: '运营管理员', code: 'ops_admin', description: '日常运营与内容管理', data_scope: 'department_tree', created_at: daysAgo(60) },
  { id: 3, name: '只读访客', code: 'viewer', description: '仅可查看', data_scope: 'self', created_at: daysAgo(30) },
]

export const rolePermissionIds: Record<number, number[]> = {
  1: permissions.map((p) => p.id),
  2: permissions.slice(0, 24).map((p) => p.id),
  3: permissions.filter((p) => p.code.endsWith(':list') || p.code === 'dashboard.view' || p.code === 'ticket:read').map((p) => p.id),
}

export interface DemoDepartment extends Department {
  node_type: DepartmentNodeType
}

export const departments: DemoDepartment[] = [
  { id: 1, name: '总部', code: 'HQ', parent_id: 0, node_type: 'company', sort: 1, status: 1, leader: '管理员', leader_user_id: 1, phone: '0755-80001000', email: 'hq@example.com', created_at: daysAgo(90) },
  { id: 2, name: '技术部', code: 'TECH', parent_id: 1, node_type: 'dept', sort: 1, status: 1, leader: '张三', leader_user_id: 2, phone: '0755-80001002', email: 'tech@example.com', created_at: daysAgo(90) },
  { id: 3, name: '运营部', code: 'OPS', parent_id: 1, node_type: 'dept', sort: 2, status: 1, leader: '李四', leader_user_id: 3, phone: '0755-80001003', email: 'ops@example.com', created_at: daysAgo(90) },
  { id: 4, name: '智能客服组', code: 'CS_TEAM', parent_id: 3, node_type: 'team', sort: 1, status: 1, leader: '李四', leader_user_id: 3, phone: '0755-80001004', email: 'cs@example.com', created_at: daysAgo(60) },
]

export function buildDeptTree(): Department[] {
  const byParent = new Map<number, DemoDepartment[]>()
  for (const d of departments) {
    const arr = byParent.get(d.parent_id) ?? []
    arr.push(d)
    byParent.set(d.parent_id, arr)
  }
  const build = (pid: number): Department[] =>
    (byParent.get(pid) ?? [])
      .slice()
      .sort((a, b) => a.sort - b.sort)
      .map((d) => {
        const children = build(d.id)
        return children.length ? { ...d, children } : { ...d }
      })
  return build(0)
}

export const sysPosts = [
  { id: 1, tenant_id: 1, code: 'ceo', name: '总经理', sort: 1, status: 1, remark: '公司负责人', created_at: daysAgo(90) },
  { id: 2, tenant_id: 1, code: 'hr', name: '运营主管', sort: 2, status: 1, remark: '运营与客户服务', created_at: daysAgo(60) },
  { id: 3, tenant_id: 1, code: 'dev', name: '研发工程师', sort: 3, status: 1, remark: '平台后端与前端研发', created_at: daysAgo(60) },
  { id: 4, tenant_id: 1, code: 'intern', name: '实习生', sort: 9, status: 0, remark: '停用示例', created_at: daysAgo(30) },
]

export interface DemoUserRow {
  id: number
  username: string
  nickname: string
  email: string
  phone: string
  status: number
  department_id: number
  job_level?: string
  employment_status?: EmploymentStatus
  org_tags?: string[]
  roles: typeof roles
  posts: Array<{ id: number; code: string; name: string; sort: number; status: number }>
  post_ids: number[]
  created_at: string
}

export const users: DemoUserRow[] = [
  {
    id: 1,
    username: 'admin',
    nickname: '管理员',
    email: 'admin@example.com',
    phone: '13800000001',
    status: 1,
    department_id: 1,
    job_level: 'M4',
    employment_status: 'active',
    org_tags: ['核心决策'],
    roles: [roles[0]],
    posts: [{ id: 1, code: 'ceo', name: '总经理', sort: 1, status: 1 }],
    post_ids: [1],
    created_at: daysAgo(90),
  },
  {
    id: 2,
    username: 'zhangsan',
    nickname: '张三',
    email: 'zhangsan@example.com',
    phone: '13800000002',
    status: 1,
    department_id: 2,
    job_level: 'P7',
    employment_status: 'active',
    org_tags: ['Go', '架构'],
    roles: [roles[1]],
    posts: [{ id: 3, code: 'dev', name: '研发工程师', sort: 3, status: 1 }],
    post_ids: [3],
    created_at: daysAgo(45),
  },
  {
    id: 3,
    username: 'lisi',
    nickname: '李四',
    email: 'lisi@example.com',
    phone: '13800000003',
    status: 1,
    department_id: 3,
    job_level: 'P6',
    employment_status: 'active',
    org_tags: ['客服值班', 'SLA'],
    roles: [roles[2]],
    posts: [{ id: 2, code: 'hr', name: '运营主管', sort: 2, status: 1 }],
    post_ids: [2],
    created_at: daysAgo(20),
  },
  {
    id: 4,
    username: 'wangwu',
    nickname: '王五',
    email: 'wangwu@example.com',
    phone: '13800000004',
    status: 0,
    department_id: 2,
    job_level: 'P5',
    employment_status: 'probation',
    org_tags: ['试用期'],
    roles: [roles[2]],
    posts: [],
    post_ids: [],
    created_at: daysAgo(7),
  },
]

export const dottedMembers: Array<{
  department_id: number
  user_id: number
  relation_type: 'dotted' | 'part_time'
  role_title: string
  sort: number
}> = [
  { department_id: 4, user_id: 2, relation_type: 'dotted', role_title: '技术顾问', sort: 1 },
]

export const deptHeadcounts: OrgChartHeadcount[] = [
  { id: 1, department_id: 2, post_id: 3, post_name: '研发工程师', title: '资深分布式系统工程师', job_level: 'P7', status: 'open', candidate_name: '', remark: '负责高可用与可观测性', sort: 1 },
  { id: 2, department_id: 4, post_id: 2, post_name: '运营主管', title: 'AI 知识库运营专员', job_level: 'P6', status: 'offered', candidate_name: '赵敏', remark: '下月入职', sort: 2 },
]

function toOrgMember(
  u: DemoUserRow,
  dept: DemoDepartment,
  relationType: 'primary' | 'dotted' | 'part_time' = 'primary',
  roleTitle?: string,
  sort = 0,
): OrgChartMember {
  const primaryDept = departments.find((d) => d.id === u.department_id)
  return {
    user_id: u.id,
    username: u.username,
    nickname: u.nickname,
    email: u.email,
    phone: u.phone,
    job_level: u.job_level,
    employment_status: u.employment_status ?? 'active',
    org_tags: u.org_tags ?? [],
    status: u.status,
    primary_post_id: u.post_ids[0] ?? 0,
    primary_post_name: u.posts[0]?.name ?? '',
    post_names: u.posts.map((p) => p.name),
    relation_type: relationType,
    role_title: roleTitle,
    primary_department_id: u.department_id,
    primary_department_name: primaryDept?.name ?? '',
    is_leader: dept.leader_user_id === u.id,
    sort,
  }
}

export function buildOrgChart(): OrgChartResponse {
  const buildNode = (dept: DemoDepartment): OrgChartNode => {
    const primaryMembers = users
      .filter((u) => u.department_id === dept.id)
      .map((u, idx) => toOrgMember(u, dept, 'primary', undefined, idx + 1))
    const extraMembers = dottedMembers
      .filter((m) => m.department_id === dept.id)
      .map((m) => {
        const u = users.find((x) => x.id === m.user_id)
        return u ? toOrgMember(u, dept, m.relation_type, m.role_title, m.sort) : null
      })
      .filter((x): x is OrgChartMember => x !== null)
    const members = [...primaryMembers, ...extraMembers]
    const headcounts = deptHeadcounts.filter((h) => h.department_id === dept.id)
    const children = departments
      .filter((d) => d.parent_id === dept.id)
      .sort((a, b) => a.sort - b.sort)
      .map(buildNode)
    const directCount = primaryMembers.length
    const totalCount = directCount + children.reduce((sum, c) => sum + c.total_count, 0)
    return {
      id: dept.id,
      name: dept.name,
      code: dept.code,
      parent_id: dept.parent_id,
      node_type: dept.node_type,
      leader: dept.leader,
      leader_user_id: dept.leader_user_id,
      phone: dept.phone,
      email: dept.email,
      sort: dept.sort,
      status: dept.status,
      leader_member: members.find((m) => m.is_leader) ?? null,
      members,
      headcounts,
      direct_count: directCount,
      total_count: totalCount,
      dotted_count: extraMembers.length,
      open_hc_count: headcounts.filter((h) => h.status === 'open').length,
      offered_hc_count: headcounts.filter((h) => h.status === 'offered').length,
      children,
    }
  }

  const roots = departments.filter((d) => d.parent_id === 0).sort((a, b) => a.sort - b.sort).map(buildNode)
  const validDeptIds = new Set(departments.map((d) => d.id))
  const unassigned = users
    .filter((u) => !validDeptIds.has(u.department_id))
    .map((u, idx) => toOrgMember(u, departments[0], 'primary', undefined, idx + 1))

  return {
    tree: roots,
    unassigned_members: unassigned,
    summary: {
      departments: departments.length,
      solid_members: users.filter((u) => validDeptIds.has(u.department_id)).length,
      dotted_members: dottedMembers.length,
      probation_members: users.filter((u) => u.employment_status === 'probation').length,
      open_headcounts: deptHeadcounts.filter((h) => h.status === ('open' as HeadcountStatus)).length,
      offered_headcounts: deptHeadcounts.filter((h) => h.status === ('offered' as HeadcountStatus)).length,
    },
    truncated: false,
  }
}

export const tenants = [
  { id: 1, code: 'default', name: '默认租户', status: 1, plan: 'pro', max_users: 200, package_id: 2 as number | null, created_at: daysAgo(90), updated_at: daysAgo(3) },
  { id: 2, code: 'acme', name: '极光科技（演示租户）', status: 1, plan: 'starter', max_users: 50, package_id: 1 as number | null, created_at: daysAgo(40), updated_at: daysAgo(5) },
]

export type DemoTenantPackage = {
  id: number
  name: string
  permission_codes: string[]
  storage_quota_mb: number
  status: number
  remark: string
  created_at: string
  updated_at: string
}

export const tenantPackages: DemoTenantPackage[] = [
  { id: 1, name: '基础版', permission_codes: ['system:user:list', 'system:role:list', 'system:dict:list'], storage_quota_mb: 1024, status: 1, remark: '仅基础系统管理能力', created_at: daysAgo(60), updated_at: daysAgo(10) },
  { id: 2, name: '专业版', permission_codes: ['system:user:list', 'system:role:list', 'system:menu:list', 'system:dict:list', 'system:notice:list', 'bpm:definition:list', 'ticket:read', 'im:agent:access', 'cc:read'], storage_quota_mb: 10240, status: 1, remark: '含审批中心与全渠道客服', created_at: daysAgo(40), updated_at: daysAgo(5) },
  { id: 3, name: '停用示例', permission_codes: ['system:user:list'], storage_quota_mb: 512, status: 0, remark: '停用套餐示例', created_at: daysAgo(20), updated_at: daysAgo(20) },
]

export const settings: Array<{ setting_key: string; value_json: Record<string, unknown>; updated_at?: string }> = [
  { setting_key: 'site.basic', value_json: { site_name: 'GopherForge 演示站', icp: '', logo_url: '' }, updated_at: daysAgo(9) },
  {
    setting_key: 'security.policy',
    value_json: {
      login_limit_max_failures: 5,
      login_limit_window_minutes: 15,
      login_limit_lock_minutes: 30,
      login_ip_shield_max_failures: 30,
      login_ip_shield_window_minutes: 10,
      login_ip_shield_block_minutes: 10,
      login_alert_enabled: true,
    },
    updated_at: daysAgo(5),
  },
  { setting_key: 'security.webauthn', value_json: { enabled: true }, updated_at: daysAgo(5) },
]

export type DemoSettingSnapshot = {
  id: number
  scope: string
  name: string
  remark: string
  snapshot_json: Record<string, Record<string, unknown>>
  item_count: number
  created_by: number
  created_by_name: string
  created_at: string
}

export const settingSnapshots: DemoSettingSnapshot[] = [
  {
    id: 1,
    scope: 'platform',
    name: '上线前基线 v2.2',
    remark: '演示模式默认配置基线',
    snapshot_json: {
      'site.basic': { site_name: 'GopherForge 演示站', icp: '', logo_url: '' },
    },
    item_count: 1,
    created_by: 1,
    created_by_name: '演示管理员',
    created_at: daysAgo(3),
  },
]

export const tenantSettings: Array<{ setting_key: string; value_json: Record<string, unknown>; updated_at?: string }> = []

export const onlineUsers = [
  { user_id: 1, username: 'admin', nickname: '管理员', ip: '203.0.113.10', location: '广东 深圳', browser: 'Chrome 126', os: 'macOS 14', login_time: daysAgo(0, 9), token_id: 'demo-token-1' },
  { user_id: 2, username: 'zhangsan', nickname: '张三', ip: '203.0.113.11', location: '北京', browser: 'Edge 125', os: 'Windows 11', login_time: daysAgo(0, 10), token_id: 'demo-token-2' },
]

export const demoUser = () => ({
  id: 1,
  tenant_id: 1,
  is_platform_admin: true,
  username: 'admin',
  nickname: '演示管理员',
  email: 'admin@example.com',
  phone: '13800000001',
  avatar: '',
  status: 1,
  roles: [{ id: 1, name: '超级管理员', code: 'super_admin' }],
  permissions: permissions.map((p) => p.code),
  totp_enabled: false,
  department_id: 1,
  created_at: daysAgo(90),
})
