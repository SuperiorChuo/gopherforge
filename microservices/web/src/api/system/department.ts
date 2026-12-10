import request from '@/utils/request'
import type {
  PageRequest,
  PageResponse,
  Department,
  OrgChartResponse,
  OrgChartHeadcount,
  HeadcountStatus,
} from '@/types'

type DepartmentListParams = PageRequest & { keyword?: string; status?: number }
// leader_user_id（部门主管，BPM dept_leader 规则数据源）与 node_type（组织节点类型）随 Department 透传
type DepartmentCreateData = Omit<Department, 'id' | 'created_at' | 'children'>
type DepartmentUpdateData = Partial<DepartmentCreateData>

export interface DottedMemberPayload {
  user_id: number
  relation_type?: 'dotted' | 'part_time'
  role_title?: string
  sort?: number
}

export interface HeadcountCreatePayload {
  post_id?: number
  title: string
  job_level?: string
  status?: HeadcountStatus
  candidate_name?: string
  remark?: string
  sort?: number
}

export type HeadcountUpdatePayload = Partial<HeadcountCreatePayload>

export const getDepartmentList = (params: DepartmentListParams) =>
  request.get<unknown, PageResponse<Department>>('/api/v1/departments', { params })

export const getDepartmentTree = () =>
  request.get<unknown, Department[]>('/api/v1/departments/tree')

export const getDepartmentOrgChart = (params?: { status?: number; include_disabled?: boolean }) =>
  request.get<unknown, OrgChartResponse>('/api/v1/departments/org-chart', { params })

export const createDepartment = (data: DepartmentCreateData) =>
  request.post<unknown, Department>('/api/v1/departments', data)

export const updateDepartment = (id: number, data: DepartmentUpdateData) =>
  request.put<unknown, Department>(`/api/v1/departments/${id}`, data)

export const deleteDepartment = (id: number) =>
  request.delete<unknown, void>(`/api/v1/departments/${id}`)

export const upsertDottedMember = (deptId: number, data: DottedMemberPayload) =>
  request.post<unknown, void>(`/api/v1/departments/${deptId}/members`, data)

export const deleteDottedMember = (deptId: number, userId: number) =>
  request.delete<unknown, void>(`/api/v1/departments/${deptId}/members/${userId}`)

export const listDepartmentHeadcounts = (deptId: number) =>
  request.get<unknown, OrgChartHeadcount[]>(`/api/v1/departments/${deptId}/headcounts`)

export const createDepartmentHeadcount = (deptId: number, data: HeadcountCreatePayload) =>
  request.post<unknown, OrgChartHeadcount>(`/api/v1/departments/${deptId}/headcounts`, data)

export const updateDepartmentHeadcount = (deptId: number, hcId: number, data: HeadcountUpdatePayload) =>
  request.put<unknown, OrgChartHeadcount>(`/api/v1/departments/${deptId}/headcounts/${hcId}`, data)

export const deleteDepartmentHeadcount = (deptId: number, hcId: number) =>
  request.delete<unknown, void>(`/api/v1/departments/${deptId}/headcounts/${hcId}`)
