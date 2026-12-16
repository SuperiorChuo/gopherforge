import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Input, Modal, Select, Space, Table, Tag, Typography } from 'antd'
import { CheckOutlined, CloseOutlined, EyeOutlined, ReloadOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  approveAgentRun,
  listAgentApprovals,
  rejectAgentRun,
  type AgentApprovalListItem,
  type AgentApprovalStatus,
} from '@/api/ai/agent'
import GlassEmpty from '@/components/common/GlassEmpty'
import { formatDateTime } from '@/utils/format'
import { message } from '@/utils/feedback'

interface ApprovalsPanelProps {
  canApprove: boolean
  onSelectRun: (runId: number) => void
  onChanged?: () => void
  onPendingCountChange?: (count: number) => void
}

const statusColorMap: Record<AgentApprovalStatus, string> = {
  pending: 'gold',
  approved: 'success',
  rejected: 'error',
  cancelled: 'default',
}

export default function AgentApprovalsPanel({
  canApprove,
  onSelectRun,
  onChanged,
  onPendingCountChange,
}: ApprovalsPanelProps) {
  const { t } = useTranslation()
  const [statusFilter, setStatusFilter] = useState<AgentApprovalStatus | ''>('pending')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [items, setItems] = useState<AgentApprovalListItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)

  const [decisionTarget, setDecisionTarget] = useState<{ item: AgentApprovalListItem; approve: boolean } | null>(null)
  const [reason, setReason] = useState('')
  const [submitting, setSubmitting] = useState(false)

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await listAgentApprovals({
        status: statusFilter || undefined,
        page,
        page_size: pageSize,
      })
      if (reqId !== reqIdRef.current) return
      setItems(res.list ?? [])
      setTotal(res.total ?? 0)
      if (statusFilter === 'pending') {
        onPendingCountChange?.(res.total ?? 0)
      }
    } catch {
      // handled
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [statusFilter, page, pageSize, onPendingCountChange])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void load()
    })
    return () => {
      alive = false
      reqIdRef.current += 1
    }
  }, [load])

  const submitDecision = async () => {
    if (!decisionTarget) return
    setSubmitting(true)
    try {
      const payload = { approval_id: decisionTarget.item.id, reason: reason.trim() || undefined }
      if (decisionTarget.approve) {
        await approveAgentRun(decisionTarget.item.run_id, payload)
        message.success(t('审批已通过，Agent 将继续执行'))
      } else {
        await rejectAgentRun(decisionTarget.item.run_id, payload)
        message.success(t('已拒绝本次工具调用'))
      }
      setDecisionTarget(null)
      setReason('')
      void load()
      onChanged?.()
    } catch {
      // handled
    } finally {
      setSubmitting(false)
    }
  }

  const columns: ColumnsType<AgentApprovalListItem> = [
    {
      title: 'Run',
      dataIndex: 'run_id',
      width: 80,
      render: (id: number) => <a onClick={() => onSelectRun(id)}>#{id}</a>,
    },
    { title: 'Agent', dataIndex: 'agent_name', width: 150, ellipsis: true },
    {
      title: t('待批工具'),
      dataIndex: 'tool_name',
      width: 170,
      render: (v: string) => <Typography.Text code>{v}</Typography.Text>,
    },
    {
      title: t('任务与入参'),
      dataIndex: 'run_input',
      ellipsis: true,
      render: (input: string, record) => (
        <div>
          <div style={{ fontSize: 13 }}>{input}</div>
          <Typography.Text type="secondary" code style={{ fontSize: 11 }}>
            {typeof record.arguments === 'string' ? record.arguments : JSON.stringify(record.arguments)}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 96,
      render: (s: AgentApprovalStatus) => (
        <Tag color={statusColorMap[s]}>
          {s === 'pending' ? t('待审批') : s === 'approved' ? t('已批准') : s === 'rejected' ? t('已拒绝') : t('已取消')}
        </Tag>
      ),
    },
    {
      title: t('提交时间'),
      dataIndex: 'created_at',
      width: 160,
      render: (v: string) => formatDateTime(v),
    },
    {
      title: t('操作'),
      width: 200,
      fixed: 'right',
      render: (_, record) => (
        <Space size={4}>
          <Button size="small" icon={<EyeOutlined />} onClick={() => onSelectRun(record.run_id)}>
            {t('详情')}
          </Button>
          {record.status === 'pending' && canApprove && (
            <>
              <Button
                size="small"
                type="primary"
                icon={<CheckOutlined />}
                onClick={() => { setReason(''); setDecisionTarget({ item: record, approve: true }) }}
              >
                {t('批准')}
              </Button>
              <Button
                size="small"
                danger
                icon={<CloseOutlined />}
                onClick={() => { setReason(''); setDecisionTarget({ item: record, approve: false }) }}
              >
                {t('拒绝')}
              </Button>
            </>
          )}
        </Space>
      ),
    },
  ]

  return (
    <div>
      <Space style={{ marginBottom: 12 }} wrap>
        <Select<AgentApprovalStatus | ''>
          style={{ width: 150 }}
          value={statusFilter}
          onChange={(v) => { setStatusFilter(v); setPage(1) }}
          options={[
            { value: 'pending', label: t('仅看待审批') },
            { value: 'approved', label: t('已批准') },
            { value: 'rejected', label: t('已拒绝') },
            { value: '', label: t('全部审批单') },
          ]}
        />
        <Button icon={<ReloadOutlined />} onClick={() => { void load() }} loading={loading}>
          {t('刷新')}
        </Button>
      </Space>

      <Table
        rowKey="id"
        size="middle"
        loading={loading}
        columns={columns}
        dataSource={items}
        scroll={{ x: 1000 }}
        locale={{ emptyText: <GlassEmpty text={t('当前暂无待审批的工具调用')} compact /> }}
        pagination={{
          total,
          current: page,
          pageSize,
          showSizeChanger: true,
          onChange: (p, ps) => { setPage(p); setPageSize(ps) },
        }}
      />

      <Modal
        title={decisionTarget?.approve ? t('确认批准工具调用') : t('确认拒绝工具调用')}
        open={decisionTarget !== null}
        onCancel={() => setDecisionTarget(null)}
        onOk={() => { void submitDecision() }}
        confirmLoading={submitting}
        okText={decisionTarget?.approve ? t('批准并继续') : t('确认拒绝')}
        okButtonProps={decisionTarget?.approve ? undefined : { danger: true }}
        destroyOnHidden
      >
        {decisionTarget && (
          <Space direction="vertical" size={12} style={{ width: '100%', marginTop: 8 }}>
            <div>
              <Typography.Text type="secondary">{t('工具：')}</Typography.Text>
              <Typography.Text code>{decisionTarget.item.tool_name}</Typography.Text>
            </div>
            <pre
              style={{
                margin: 0,
                padding: 10,
                borderRadius: 6,
                maxHeight: 200,
                overflow: 'auto',
                fontSize: 12,
                background: 'var(--surface-subtle, rgba(148,163,184,0.08))',
              }}
            >
              {JSON.stringify(decisionTarget.item.arguments, null, 2)}
            </pre>
            <Input.TextArea
              rows={3}
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              maxLength={500}
              placeholder={t('填写审批意见或拒绝原因（可选）…')}
            />
          </Space>
        )}
      </Modal>
    </div>
  )
}
