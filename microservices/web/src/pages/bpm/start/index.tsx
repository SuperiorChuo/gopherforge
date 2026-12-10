import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, Col, Divider, Form, Modal, Row, Select, Space, Tag, Typography } from 'antd'
import { FormOutlined, ReloadOutlined, SendOutlined } from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import { message } from '@/utils/feedback'
import {
  listStartableDefinitions,
  startFormInstance,
  type AnyNode,
  type ApprovalNode,
  type BpmDefinition,
} from '@/api/bpm'
import BpmDynamicForm from '@/components/bpm/BpmDynamicForm'
import { formValuesToSnapshot } from '@/components/bpm/bpmFormUtils'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import { useUserNameMap } from '@/hooks/useUserNameMap'

const { Text } = Typography

function collectSelfSelectNodes(root?: AnyNode | null): ApprovalNode[] {
  const out: ApprovalNode[] = []
  const seen = new Set<string>()
  const walk = (node?: AnyNode | null) => {
    if (!node || seen.has(node.id)) return
    seen.add(node.id)
    if (node.type === 'approval' && node.assignee?.type === 'self_select') {
      out.push(node)
    }
    if (node.type === 'condition' && Array.isArray(node.branches)) {
      for (const b of node.branches) {
        walk(b.next)
      }
    }
    walk(node.next)
  }
  walk(root)
  return out
}

/**
 * 通用发起页（表单构建器 M1）：流程表单模式的统一发起入口——浏览可发起
 * 流程 → 动态渲染表单 → 提交。业务表单（CRM 合同等）仍从业务页入口发起。
 */
export default function BpmStartPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const userMap = useUserNameMap()
  const userOptions = useMemo(
    () => Object.entries(userMap).map(([id, name]) => ({ value: Number(id), label: name })),
    [userMap],
  )
  const [list, setList] = useState<BpmDefinition[]>([])
  const [loading, setLoading] = useState(false)
  const [current, setCurrent] = useState<BpmDefinition | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [form] = Form.useForm()
  const selfSelectNodes = useMemo(
    () => collectSelfSelectNodes(current?.node_tree?.start),
    [current],
  )

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setList(await listStartableDefinitions())
    } catch {
      // 拦截器统一提示
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void load()
    })
    return () => {
      active = false
    }
  }, [load])

  const submit = async () => {
    if (!current) return
    const values = await form.validateFields()
    const selectedAssignees: Record<string, number[]> = {}
    const formValues = { ...values }
    for (const node of selfSelectNodes) {
      const fieldKey = `__self_select_${node.id}`
      const picked = formValues[fieldKey]
      delete formValues[fieldKey]
      if (Array.isArray(picked) && picked.length > 0) {
        selectedAssignees[node.id] = picked.map(Number)
      }
    }
    const variables =
      Object.keys(selectedAssignees).length > 0
        ? { selected_assignees: selectedAssignees }
        : undefined
    setSubmitting(true)
    try {
      await startFormInstance(
        current.key,
        formValuesToSnapshot(current.form_schema, formValues),
        undefined,
        variables,
      )
      message.success(t('已发起，可在「我发起的」查看进度'))
      setCurrent(null)
      navigate('/bpm/instances')
    } catch {
      // 拦截器统一提示（服务端按 Schema 权威校验）
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="page-list bpm-start-page">
      <Card className="list-main-card" variant="borderless">
        <TableToolbar
          title="发起申请"
          total={list.length}
          icon={<FormOutlined />}
          gradient="linear-gradient(135deg, #22d3ee, #0284c7)"
          glow="rgba(34, 211, 238, 0.3)"
          description="选择流程填写表单即可发起；进度在「我发起的」跟踪"
          extra={
            <Button icon={<ReloadOutlined />} onClick={() => void load()}>
              {t('刷新')}
            </Button>
          }
        />
        {list.length === 0 && !loading ? (
          <GlassEmpty text="暂无可发起的流程（需管理员在流程定义中配置表单并发布）" />
        ) : (
          <Row gutter={[16, 16]}>
            {list.map((d) => (
              <Col key={d.id} xs={24} sm={12} lg={8} xl={6}>
                <div
                  role="button"
                  tabIndex={0}
                  onClick={() => {
                    form.resetFields()
                    setCurrent(d)
                  }}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault()
                      form.resetFields()
                      setCurrent(d)
                    }
                  }}
                  style={{
                    height: '100%',
                    border: '1px solid var(--border-hairline)',
                    borderRadius: 12,
                    padding: '14px 16px',
                    background: 'var(--surface-subtle)',
                    cursor: 'pointer',
                    transition: 'border-color 0.2s ease, transform 0.2s ease',
                  }}
                >
                  <Space orientation="vertical" size={6} style={{ width: '100%' }}>
                    <Space size={8}>
                      <FormOutlined style={{ color: 'var(--c-purple)' }} />
                      <Text strong>{d.name}</Text>
                    </Space>
                    <Text type="secondary" style={{ fontSize: 12 }} className="cell-mono">
                      {d.key} · v{d.version}
                    </Text>
                    <Space size={4} wrap>
                      <Tag color="purple">{t('{{n}} 个字段', { n: d.form_schema?.fields?.length ?? 0 })}</Tag>
                      {d.remark ? (
                        <Text type="secondary" style={{ fontSize: 12 }} ellipsis>
                          {d.remark}
                        </Text>
                      ) : null}
                    </Space>
                  </Space>
                </div>
              </Col>
            ))}
          </Row>
        )}
      </Card>

      <Modal
        title={current ? t('发起：{{name}}', { name: current.name }) : t('发起')}
        open={!!current}
        onCancel={() => setCurrent(null)}
        okText={t('提交')}
        okButtonProps={{ icon: <SendOutlined />, loading: submitting }}
        onOk={() => void submit()}
        destroyOnHidden
        width={520}
      >
        <Form form={form} layout="vertical" style={{ marginTop: 8 }}>
          <BpmDynamicForm schema={current?.form_schema} />
          {selfSelectNodes.length > 0 ? (
            <>
              <Divider plain style={{ margin: '12px 0' }}>
                {t('自选审批人')}
              </Divider>
              {selfSelectNodes.map((node) => (
                <Form.Item
                  key={node.id}
                  name={`__self_select_${node.id}`}
                  label={node.name || t('审批节点')}
                  rules={[{ required: true, message: t('请为「{{name}}」选择审批人', { name: node.name || node.id }) }]}
                >
                  <Select
                    mode="multiple"
                    showSearch
                    optionFilterProp="label"
                    placeholder={t('请选择审批人')}
                    options={userOptions}
                  />
                </Form.Item>
              ))}
            </>
          ) : null}
        </Form>
      </Modal>
    </div>
  )
}
