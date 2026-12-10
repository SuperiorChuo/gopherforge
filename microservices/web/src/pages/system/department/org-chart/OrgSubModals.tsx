import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AutoComplete, Col, Form, Input, InputNumber, Modal, Row, Select } from 'antd'
import type { SystemPost } from '@/api/system/posts'
import * as DeptAPI from '@/api/system/department'
import type { OrgChartHeadcount, OrgChartNode } from '@/types'
import { message } from '@/utils/feedback'
import { DEFAULT_JOB_LEVELS, HEADCOUNT_STATUS_META } from './orgChartMeta'

interface DottedMemberModalProps {
  open: boolean
  dept: OrgChartNode | null
  userOptions: { value: number; label: string }[]
  onClose: () => void
  onSaved: () => void
}

export function DottedMemberModal({
  open,
  dept,
  userOptions,
  onClose,
  onSaved,
}: DottedMemberModalProps) {
  const { t } = useTranslation()
  const [form] = Form.useForm()
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (open) {
      form.resetFields()
      form.setFieldsValue({ relation_type: 'dotted', sort: 0 })
    }
  }, [open, form])

  const handleOk = async () => {
    if (!dept) return
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      await DeptAPI.upsertDottedMember(dept.id, values)
      message.success(t('兼任成员已添加'))
      onClose()
      onSaved()
    } catch {
      // 后端错误提示由 request 拦截器统一弹出
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Modal
      title={t('添加兼任/虚线成员 · {{name}}', { name: dept?.name ?? '' })}
      open={open}
      onCancel={onClose}
      onOk={() => void handleOk()}
      confirmLoading={submitting}
      destroyOnHidden
      width={480}
    >
      <Form form={form} layout="vertical" style={{ marginTop: 12 }}>
        <Form.Item
          name="user_id"
          label={t('选择人员')}
          rules={[{ required: true, message: t('请选择人员') }]}
        >
          <Select
            showSearch
            optionFilterProp="label"
            placeholder={t('搜索并选择兼任人员（不能为该部门主归属成员）')}
            options={userOptions}
          />
        </Form.Item>
        <Row gutter={12}>
          <Col span={12}>
            <Form.Item name="relation_type" label={t('归属关系')}>
              <Select
                options={[
                  { value: 'dotted', label: t('虚线汇报') },
                  { value: 'part_time', label: t('跨部门兼任') },
                ]}
              />
            </Form.Item>
          </Col>
          <Col span={12}>
            <Form.Item name="sort" label={t('排序')}>
              <InputNumber style={{ width: '100%' }} min={0} />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item name="role_title" label={t('兼任角色说明')}>
          <Input maxLength={64} placeholder={t('如：技术代表 / 项目PM（可选）')} />
        </Form.Item>
      </Form>
    </Modal>
  )
}

interface HeadcountModalProps {
  open: boolean
  dept: OrgChartNode | null
  editing: OrgChartHeadcount | null
  posts: SystemPost[]
  onClose: () => void
  onSaved: () => void
}

export function HeadcountModal({
  open,
  dept,
  editing,
  posts,
  onClose,
  onSaved,
}: HeadcountModalProps) {
  const { t } = useTranslation()
  const [form] = Form.useForm()
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    if (!open) return
    if (editing) {
      form.setFieldsValue({
        title: editing.title,
        post_id: editing.post_id || undefined,
        job_level: editing.job_level,
        status: editing.status,
        candidate_name: editing.candidate_name,
        remark: editing.remark,
        sort: editing.sort,
      })
    } else {
      form.resetFields()
      form.setFieldsValue({ status: 'open', sort: 0 })
    }
  }, [open, editing, form])

  const handleOk = async () => {
    if (!dept) return
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setSubmitting(true)
    try {
      const payload = { ...values, post_id: values.post_id ?? 0 }
      if (editing) {
        await DeptAPI.updateDepartmentHeadcount(dept.id, editing.id, payload)
        message.success(t('编制坑位已更新'))
      } else {
        await DeptAPI.createDepartmentHeadcount(dept.id, payload)
        message.success(t('编制坑位已创建'))
      }
      onClose()
      onSaved()
    } catch {
      // 后端错误提示由 request 拦截器统一弹出
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Modal
      title={
        editing
          ? t('编辑编制坑位 · {{name}}', { name: dept?.name ?? '' })
          : t('新增编制坑位 · {{name}}', { name: dept?.name ?? '' })
      }
      open={open}
      onCancel={onClose}
      onOk={() => void handleOk()}
      confirmLoading={submitting}
      destroyOnHidden
      width={520}
    >
      <Form form={form} layout="vertical" style={{ marginTop: 12 }}>
        <Row gutter={12}>
          <Col span={14}>
            <Form.Item
              name="title"
              label={t('岗位/坑位名称')}
              rules={[{ required: true, message: t('请输入坑位名称') }]}
            >
              <Input maxLength={100} placeholder={t('如：资深前端工程师')} />
            </Form.Item>
          </Col>
          <Col span={10}>
            <Form.Item name="job_level" label={t('目标职级')}>
              <AutoComplete
                allowClear
                placeholder={t('如 P3 / M1')}
                options={DEFAULT_JOB_LEVELS.map((lv) => ({ value: lv }))}
              />
            </Form.Item>
          </Col>
        </Row>
        <Row gutter={12}>
          <Col span={12}>
            <Form.Item name="status" label={t('坑位状态')}>
              <Select
                options={Object.entries(HEADCOUNT_STATUS_META).map(([value, meta]) => ({
                  value,
                  label: t(meta.label),
                }))}
              />
            </Form.Item>
          </Col>
          <Col span={12}>
            <Form.Item name="post_id" label={t('归属岗位分组')}>
              <Select
                allowClear
                showSearch
                optionFilterProp="label"
                placeholder={t('可选，用于粉色职能归类')}
                options={posts.map((p) => ({ value: p.id, label: p.name }))}
              />
            </Form.Item>
          </Col>
        </Row>
        <Row gutter={12}>
          <Col span={14}>
            <Form.Item name="candidate_name" label={t('候选人姓名')}>
              <Input maxLength={64} placeholder={t('待入职时填写候选人姓名（可选）')} />
            </Form.Item>
          </Col>
          <Col span={10}>
            <Form.Item name="sort" label={t('排序')}>
              <InputNumber style={{ width: '100%' }} min={0} />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item name="remark" label={t('备注')}>
          <Input.TextArea rows={2} maxLength={255} placeholder={t('招聘进度或预计入职时间（可选）')} />
        </Form.Item>
      </Form>
    </Modal>
  )
}
