import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  AutoComplete,
  Button,
  Descriptions,
  Form,
  Popconfirm,
  Select,
  Space,
  Switch,
  Tag,
  TreeSelect,
  Typography,
} from 'antd'
import {
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  StarFilled,
  UserAddOutlined,
} from '@ant-design/icons'
import * as DeptAPI from '@/api/system/department'
import * as UserAPI from '@/api/system/user'
import EntityDetailDrawer from '@/components/common/EntityDetailDrawer'
import { EnableStatusPill } from '@/components/common/StatusPill'
import type { OrgChartHeadcount, OrgChartMember, OrgChartNode } from '@/types'
import { message } from '@/utils/feedback'
import {
  DEFAULT_JOB_LEVELS,
  DEPT_NODE_TYPE_META,
  EMPLOYMENT_STATUS_META,
  HEADCOUNT_STATUS_META,
} from './orgChartMeta'

const { Text } = Typography

export type OrgSelection =
  | { kind: 'dept'; dept: OrgChartNode }
  | { kind: 'person'; member?: OrgChartMember; dept: OrgChartNode; isExecutive?: boolean }
  | { kind: 'headcount'; headcount: OrgChartHeadcount; dept: OrgChartNode }

type DeptTreeSelectOption = { title: string; value: number; children?: DeptTreeSelectOption[] }

interface OrgDetailDrawerProps {
  selection: OrgSelection | null
  deptTreeOptions: DeptTreeSelectOption[]
  canCreateDept: boolean
  canUpdateDept: boolean
  canDeleteDept: boolean
  canUpdateUser: boolean
  onClose: () => void
  onEditDept: (dept: OrgChartNode) => void
  onAddChildDept: (dept: OrgChartNode) => void
  onDeleteDept: (id: number) => Promise<void>
  onOpenDottedModal: (dept: OrgChartNode) => void
  onOpenHeadcountModal: (dept: OrgChartNode, editing: OrgChartHeadcount | null) => void
  onRefresh: () => void
}

export default function OrgDetailDrawer({
  selection,
  deptTreeOptions,
  canCreateDept,
  canUpdateDept,
  canDeleteDept,
  canUpdateUser,
  onClose,
  onEditDept,
  onAddChildDept,
  onDeleteDept,
  onOpenDottedModal,
  onOpenHeadcountModal,
  onRefresh,
}: OrgDetailDrawerProps) {
  const { t } = useTranslation()
  const [userForm] = Form.useForm()
  const [savingUser, setSavingUser] = useState(false)

  const selectedMember = selection?.kind === 'person' ? selection.member : undefined

  useEffect(() => {
    if (!selectedMember) return
    userForm.setFieldsValue({
      department_id: selectedMember.primary_department_id || undefined,
      job_level: selectedMember.job_level || '',
      employment_status: selectedMember.employment_status || 'active',
      is_star: selectedMember.org_tags?.includes('star') ?? false,
    })
  }, [selectedMember, userForm])

  const handleRemoveDotted = async (deptId: number, userId: number) => {
    try {
      await DeptAPI.deleteDottedMember(deptId, userId)
      message.success(t('已移除兼任成员'))
      onRefresh()
    } catch {
      // 拦截器提示
    }
  }

  const handleDeleteHeadcount = async (deptId: number, hcId: number) => {
    try {
      await DeptAPI.deleteDepartmentHeadcount(deptId, hcId)
      message.success(t('编制坑位已删除'))
      if (selection?.kind === 'headcount' && selection.headcount.id === hcId) {
        onClose()
      }
      onRefresh()
    } catch {
      // 拦截器提示
    }
  }

  const handleSaveUserOrgMeta = async () => {
    if (!selectedMember) return
    const values = await userForm.validateFields().catch(() => null)
    if (!values) return
    setSavingUser(true)
    try {
      const existingTags = (selectedMember.org_tags ?? []).filter((tag) => tag !== 'star')
      const nextTags = values.is_star ? [...existingTags, 'star'] : existingTags
      await UserAPI.updateUser(selectedMember.user_id, {
        department_id: values.department_id ?? 0,
        job_level: values.job_level ?? '',
        employment_status: values.employment_status ?? 'active',
        org_tags: nextTags,
      })
      message.success(t('人员组织信息已更新'))
      onRefresh()
    } catch {
      // 拦截器提示
    } finally {
      setSavingUser(false)
    }
  }

  const drawerTitle = (() => {
    if (!selection) return ''
    if (selection.kind === 'dept') return selection.dept.name
    if (selection.kind === 'headcount') return selection.headcount.title
    if (selection.member) return selection.member.nickname?.trim() || selection.member.username
    return selection.dept.name
  })()

  return (
    <EntityDetailDrawer
      open={!!selection}
      title={drawerTitle}
      width="min(520px, 100vw)"
      onClose={onClose}
    >
      {selection?.kind === 'dept' && (
        <div>
          <Space wrap style={{ marginBottom: 14 }}>
            {canUpdateDept && (
              <Button icon={<EditOutlined />} onClick={() => onEditDept(selection.dept)}>
                {t('编辑部门')}
              </Button>
            )}
            {canCreateDept && (
              <Button type="primary" icon={<PlusOutlined />} onClick={() => onAddChildDept(selection.dept)}>
                {t('新增子部门')}
              </Button>
            )}
            {canDeleteDept && (
              <Popconfirm
                title={t('确认删除该部门?')}
                onConfirm={() => {
                  void onDeleteDept(selection.dept.id).then(() => onClose())
                }}
              >
                <Button danger icon={<DeleteOutlined />}>
                  {t('删除')}
                </Button>
              </Popconfirm>
            )}
          </Space>

          <Descriptions column={2} size="small" bordered>
            <Descriptions.Item label={t('编码')}>
              <span className="cell-mono">{selection.dept.code}</span>
            </Descriptions.Item>
            <Descriptions.Item label={t('节点类型')}>
              <Tag color={DEPT_NODE_TYPE_META[selection.dept.node_type]?.color}>
                {t(DEPT_NODE_TYPE_META[selection.dept.node_type]?.label ?? '一级部门')}
              </Tag>
            </Descriptions.Item>
            <Descriptions.Item label={t('部门主管')}>
              {selection.dept.leader_member
                ? `${selection.dept.leader_member.nickname || selection.dept.leader_member.username} ${selection.dept.leader_member.job_level || ''}`.trim()
                : selection.dept.leader || '—'}
            </Descriptions.Item>
            <Descriptions.Item label={t('状态')}>
              <EnableStatusPill value={selection.dept.status} />
            </Descriptions.Item>
            <Descriptions.Item label={t('实线人数')}>
              {t('直属 {{direct}} / 汇总 {{total}}', {
                direct: selection.dept.direct_count,
                total: selection.dept.total_count,
              })}
            </Descriptions.Item>
            <Descriptions.Item label={t('兼任 / 编制')}>
              {t('兼任 {{dotted}} · 待招 {{open}} · 待入职 {{offered}}', {
                dotted: selection.dept.dotted_count,
                open: selection.dept.open_hc_count,
                offered: selection.dept.offered_hc_count,
              })}
            </Descriptions.Item>
          </Descriptions>

          <div className="org-drawer-section">
            <div className="org-drawer-section-head">
              <Text strong>
                {t('直属与兼任成员')} ({selection.dept.members.length})
              </Text>
              {canUpdateDept && (
                <Button
                  size="small"
                  icon={<UserAddOutlined />}
                  onClick={() => onOpenDottedModal(selection.dept)}
                >
                  {t('添加兼任')}
                </Button>
              )}
            </div>
            {selection.dept.members.length === 0 ? (
              <Text type="secondary">{t('暂无直属或兼任成员')}</Text>
            ) : (
              selection.dept.members.map((m) => (
                <div key={`${m.user_id}-${m.relation_type}`} className="org-drawer-item">
                  <div>
                    <Space size={6} wrap>
                      <Text strong>{m.nickname || m.username}</Text>
                      {m.job_level && <Tag>{m.job_level}</Tag>}
                      {m.is_leader && <Tag color="blue">{t('主管')}</Tag>}
                      {m.relation_type !== 'primary' && (
                        <Tag color="purple">
                          {m.relation_type === 'part_time' ? t('兼任') : t('虚线')}
                        </Tag>
                      )}
                      {m.employment_status !== 'active' && (
                        <Tag color={EMPLOYMENT_STATUS_META[m.employment_status]?.color}>
                          {t(EMPLOYMENT_STATUS_META[m.employment_status]?.label ?? m.employment_status)}
                        </Tag>
                      )}
                      {m.org_tags?.includes('star') && (
                        <StarFilled style={{ color: '#22c55e', fontSize: 13 }} />
                      )}
                    </Space>
                    <div style={{ fontSize: 12, opacity: 0.72, marginTop: 2 }}>
                      {[
                        m.primary_post_name,
                        m.role_title,
                        m.relation_type !== 'primary' && m.primary_department_name
                          ? `${t('主部门')}: ${m.primary_department_name}`
                          : '',
                      ]
                        .filter(Boolean)
                        .join(' · ') || m.username}
                    </div>
                  </div>
                  {m.relation_type !== 'primary' && canUpdateDept && (
                    <Popconfirm
                      title={t('确认移除该兼任关系?')}
                      onConfirm={() => void handleRemoveDotted(selection.dept.id, m.user_id)}
                    >
                      <Button size="small" type="text" danger icon={<DeleteOutlined />} />
                    </Popconfirm>
                  )}
                </div>
              ))
            )}
          </div>

          <div className="org-drawer-section">
            <div className="org-drawer-section-head">
              <Text strong>
                {t('编制坑位 (HC)')} ({selection.dept.headcounts.length})
              </Text>
              {canUpdateDept && (
                <Button
                  size="small"
                  type="primary"
                  ghost
                  icon={<PlusOutlined />}
                  onClick={() => onOpenHeadcountModal(selection.dept, null)}
                >
                  {t('新增待招/待入职')}
                </Button>
              )}
            </div>
            {selection.dept.headcounts.length === 0 ? (
              <Text type="secondary">{t('暂无编制坑位')}</Text>
            ) : (
              selection.dept.headcounts.map((hc) => (
                <div key={hc.id} className="org-drawer-item">
                  <div>
                    <Space size={6} wrap>
                      <Text strong>{hc.title}</Text>
                      {hc.job_level && <Tag>{hc.job_level}</Tag>}
                      <Tag color={HEADCOUNT_STATUS_META[hc.status]?.color}>
                        {t(HEADCOUNT_STATUS_META[hc.status]?.label ?? hc.status)}
                      </Tag>
                    </Space>
                    <div style={{ fontSize: 12, opacity: 0.72, marginTop: 2 }}>
                      {[hc.post_name, hc.candidate_name, hc.remark].filter(Boolean).join(' · ') || '—'}
                    </div>
                  </div>
                  {canUpdateDept && (
                    <Space size={4}>
                      <Button
                        size="small"
                        type="text"
                        icon={<EditOutlined />}
                        onClick={() => onOpenHeadcountModal(selection.dept, hc)}
                      />
                      <Popconfirm
                        title={t('确认删除该编制坑位?')}
                        onConfirm={() => void handleDeleteHeadcount(selection.dept.id, hc.id)}
                      >
                        <Button size="small" type="text" danger icon={<DeleteOutlined />} />
                      </Popconfirm>
                    </Space>
                  )}
                </div>
              ))
            )}
          </div>
        </div>
      )}

      {selection?.kind === 'person' && (
        <div>
          {selection.isExecutive && canUpdateDept && (
            <Space style={{ marginBottom: 14 }}>
              <Button icon={<EditOutlined />} onClick={() => onEditDept(selection.dept)}>
                {t('编辑分管节点')}
              </Button>
              {canCreateDept && (
                <Button type="primary" icon={<PlusOutlined />} onClick={() => onAddChildDept(selection.dept)}>
                  {t('新增下辖部门')}
                </Button>
              )}
            </Space>
          )}
          {selectedMember ? (
            <>
              <Descriptions column={2} size="small" bordered>
                <Descriptions.Item label={t('账号')}>{selectedMember.username}</Descriptions.Item>
                <Descriptions.Item label={t('姓名')}>
                  {selectedMember.nickname || '—'}
                </Descriptions.Item>
                <Descriptions.Item label={t('当前所在节点')}>{selection.dept.name}</Descriptions.Item>
                <Descriptions.Item label={t('归属关系')}>
                  {selectedMember.relation_type === 'primary'
                    ? t('主部门实线')
                    : selectedMember.relation_type === 'part_time'
                      ? t('跨部门兼任')
                      : t('虚线汇报')}
                </Descriptions.Item>
                <Descriptions.Item label={t('岗位')} span={2}>
                  {selectedMember.post_names?.length
                    ? selectedMember.post_names.map((p) => <Tag key={p}>{p}</Tag>)
                    : '—'}
                </Descriptions.Item>
                <Descriptions.Item label={t('邮箱')}>{selectedMember.email || '—'}</Descriptions.Item>
                <Descriptions.Item label={t('手机号')}>{selectedMember.phone || '—'}</Descriptions.Item>
              </Descriptions>

              {canUpdateUser && (
                <div className="org-drawer-section">
                  <div className="org-drawer-section-head">
                    <Text strong>{t('快捷维护组织属性')}</Text>
                  </div>
                  <Form form={userForm} layout="vertical">
                    <Form.Item name="department_id" label={t('主部门')}>
                      <TreeSelect
                        treeData={deptTreeOptions}
                        allowClear
                        showSearch
                        treeDefaultExpandAll
                        treeNodeFilterProp="title"
                        placeholder={t('选择主部门')}
                      />
                    </Form.Item>
                    <Form.Item name="job_level" label={t('职级')}>
                      <AutoComplete
                        allowClear
                        placeholder={t('如 P3 / M1')}
                        options={DEFAULT_JOB_LEVELS.map((lv) => ({ value: lv }))}
                      />
                    </Form.Item>
                    <Form.Item name="employment_status" label={t('在职状态')}>
                      <Select
                        options={Object.entries(EMPLOYMENT_STATUS_META).map(([value, meta]) => ({
                          value,
                          label: t(meta.label),
                        }))}
                      />
                    </Form.Item>
                    <Form.Item name="is_star" label={t('右上角绿星标（骨干/重点标识）')} valuePropName="checked">
                      <Switch />
                    </Form.Item>
                    <Button
                      type="primary"
                      loading={savingUser}
                      onClick={() => void handleSaveUserOrgMeta()}
                    >
                      {t('保存组织属性')}
                    </Button>
                  </Form>
                </div>
              )}

              {selectedMember.relation_type !== 'primary' && canUpdateDept && (
                <div className="org-drawer-section">
                  <Popconfirm
                    title={t('确认从该部门移除此兼任关系?')}
                    onConfirm={() => {
                      void handleRemoveDotted(selection.dept.id, selectedMember.user_id).then(() => onClose())
                    }}
                  >
                    <Button danger icon={<DeleteOutlined />}>
                      {t('移除此兼任关系')}
                    </Button>
                  </Popconfirm>
                </div>
              )}
            </>
          ) : (
            <Descriptions column={1} size="small" bordered>
              <Descriptions.Item label={t('负责人（备注名）')}>
                {selection.dept.leader || selection.dept.name}
              </Descriptions.Item>
              <Descriptions.Item label={t('所属节点')}>{selection.dept.name}</Descriptions.Item>
            </Descriptions>
          )}
        </div>
      )}

      {selection?.kind === 'headcount' && (
        <div>
          <Descriptions column={2} size="small" bordered>
            <Descriptions.Item label={t('坑位名称')} span={2}>
              {selection.headcount.title}
            </Descriptions.Item>
            <Descriptions.Item label={t('所属部门')}>{selection.dept.name}</Descriptions.Item>
            <Descriptions.Item label={t('目标职级')}>
              {selection.headcount.job_level || '—'}
            </Descriptions.Item>
            <Descriptions.Item label={t('状态')}>
              <Tag color={HEADCOUNT_STATUS_META[selection.headcount.status]?.color}>
                {t(HEADCOUNT_STATUS_META[selection.headcount.status]?.label ?? selection.headcount.status)}
              </Tag>
            </Descriptions.Item>
            <Descriptions.Item label={t('岗位分组')}>
              {selection.headcount.post_name || '—'}
            </Descriptions.Item>
            <Descriptions.Item label={t('候选人姓名')} span={2}>
              {selection.headcount.candidate_name || '—'}
            </Descriptions.Item>
            <Descriptions.Item label={t('备注')} span={2}>
              {selection.headcount.remark || '—'}
            </Descriptions.Item>
          </Descriptions>
          {canUpdateDept && (
            <Space style={{ marginTop: 16 }}>
              <Button
                type="primary"
                icon={<EditOutlined />}
                onClick={() => onOpenHeadcountModal(selection.dept, selection.headcount)}
              >
                {t('编辑坑位')}
              </Button>
              <Popconfirm
                title={t('确认删除该编制坑位?')}
                onConfirm={() => void handleDeleteHeadcount(selection.dept.id, selection.headcount.id)}
              >
                <Button danger icon={<DeleteOutlined />}>
                  {t('删除坑位')}
                </Button>
              </Popconfirm>
            </Space>
          )}
        </div>
      )}
    </EntityDetailDrawer>
  )
}
