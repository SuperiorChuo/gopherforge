import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button, Card, Drawer, Space, Spin, Table, Tag, Typography } from 'antd'
import { EyeOutlined, MessageOutlined, ReloadOutlined } from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import {
  getAgentSession,
  listAgentSessions,
  type AgentSession,
  type AgentSessionDetails,
} from '@/api/ai/agent'
import AiMarkdown from '@/components/common/AiMarkdown'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import { formatDateTime } from '@/utils/format'
import { runStatusMeta } from './_shared'

interface SessionsPanelProps {
  onSelectRun: (runId: number) => void
}

export default function AgentSessionsPanel({ onSelectRun }: SessionsPanelProps) {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [sessions, setSessions] = useState<AgentSession[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)

  const [detailOpen, setDetailOpen] = useState(false)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detail, setDetail] = useState<AgentSessionDetails | null>(null)

  const reqIdRef = useRef(0)

  const load = useCallback(async () => {
    const reqId = ++reqIdRef.current
    setLoading(true)
    try {
      const res = await listAgentSessions({ page, page_size: pageSize })
      if (reqId !== reqIdRef.current) return
      setSessions(res.list ?? [])
      setTotal(res.total ?? 0)
    } catch {
      // handled
    } finally {
      if (reqId === reqIdRef.current) setLoading(false)
    }
  }, [page, pageSize])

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

  const openSession = async (id: number) => {
    setDetailOpen(true)
    setDetailLoading(true)
    setDetail(null)
    try {
      const res = await getAgentSession(id)
      setDetail(res)
    } catch {
      // handled
    } finally {
      setDetailLoading(false)
    }
  }

  const columns: ColumnsType<AgentSession> = [
    {
      title: t('会话 ID'),
      dataIndex: 'id',
      width: 90,
      render: (id: number) => <a onClick={() => { void openSession(id) }}>S#{id}</a>,
    },
    {
      title: t('标题'),
      dataIndex: 'title',
      ellipsis: true,
      render: (title: string, record) => (
        <a onClick={() => { void openSession(record.id) }}>{title || t('会话 #{{id}}', { id: record.id })}</a>
      ),
    },
    {
      title: t('轮次'),
      dataIndex: 'turn_count',
      width: 90,
      render: (n: number) => <Tag color="purple">{t('{{n}} 轮', { n })}</Tag>,
    },
    {
      title: t('最近运行'),
      dataIndex: 'last_run_id',
      width: 110,
      render: (runId?: number) => (runId ? <a onClick={() => onSelectRun(runId)}>Run #{runId}</a> : '—'),
    },
    {
      title: t('更新时间'),
      dataIndex: 'updated_at',
      width: 165,
      render: (v: string) => formatDateTime(v),
    },
    {
      title: t('操作'),
      width: 110,
      render: (_, record) => (
        <Button size="small" icon={<EyeOutlined />} onClick={() => { void openSession(record.id) }}>
          {t('查看对话')}
        </Button>
      ),
    },
  ]

  return (
    <div>
      <Space style={{ marginBottom: 12 }}>
        <Button icon={<ReloadOutlined />} onClick={() => { void load() }} loading={loading}>
          {t('刷新')}
        </Button>
      </Space>

      <Table
        rowKey="id"
        size="middle"
        loading={loading}
        columns={columns}
        dataSource={sessions}
        scroll={{ x: 860 }}
        locale={{ emptyText: <GlassEmpty text={t('暂无多轮会话记录')} compact /> }}
        pagination={{
          total,
          current: page,
          pageSize,
          showSizeChanger: true,
          onChange: (p, ps) => { setPage(p); setPageSize(ps) },
        }}
      />

      <Drawer
        title={detail ? (
          <Space>
            <MessageOutlined />
            <span>{detail.session.title || t('会话 #{{id}}', { id: detail.session.id })}</span>
          </Space>
        ) : t('会话详情')}
        open={detailOpen}
        onClose={() => setDetailOpen(false)}
        size="min(720px, 100vw)"
      >
        {detailLoading && <Spin style={{ display: 'block', margin: '48px auto' }} />}
        {detail && (
          <Space direction="vertical" size={16} style={{ width: '100%' }}>
            {detail.runs.length === 0 ? (
              <GlassEmpty text={t('该会话暂无运行记录')} compact />
            ) : (
              detail.runs.map((turn, idx) => {
                const meta = runStatusMeta[turn.status]
                return (
                  <Card
                    key={turn.id}
                    size="small"
                    title={
                      <Space>
                        <Tag color="geekblue">{t('第 {{n}} 轮', { n: idx + 1 })}</Tag>
                        {meta && <StatusPill tone={meta.tone} label={meta.label} />}
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          {formatDateTime(turn.created_at)}
                        </Typography.Text>
                      </Space>
                    }
                    extra={
                      <Button size="small" type="link" onClick={() => { setDetailOpen(false); onSelectRun(turn.id) }}>
                        {t('查看 Run #{{id}}', { id: turn.id })}
                      </Button>
                    }
                  >
                    <div style={{ marginBottom: 8 }}>
                      <Typography.Text strong>{t('输入：')}</Typography.Text>
                      <Typography.Paragraph style={{ marginBottom: 8, whiteSpace: 'pre-wrap' }}>
                        {turn.input}
                      </Typography.Paragraph>
                    </div>
                    {turn.output ? (
                      <div>
                        <Typography.Text strong>{t('输出：')}</Typography.Text>
                        <AiMarkdown content={turn.output} />
                      </div>
                    ) : turn.error_message ? (
                      <Typography.Text type="danger">{turn.error_message}</Typography.Text>
                    ) : null}
                  </Card>
                )
              })
            )}
          </Space>
        )}
      </Drawer>
    </div>
  )
}
