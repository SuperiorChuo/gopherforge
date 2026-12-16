import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Button, Form, Rate, Select, Space, Table, Tag, Typography, Modal, Input,
  Grid,
} from 'antd'
import {
  StarOutlined, ReloadOutlined, FileTextOutlined, MessageOutlined, SafetyCertificateOutlined,
} from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import type { ColumnsType } from 'antd/es/table'
import {
  listLowRatings,
  listQAReports,
  type ImLowRatedRow,
  type ImQAReportRow,
} from '@/api/im'
import { createTicket } from '@/api/ticket'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import { useTableQuery } from '@/hooks/useTableQuery'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import GlassSegmented from '@/components/common/GlassSegmented'
import { useUrlParams } from '@/hooks/useUrlParams'
import { displayUserName, useUserNameMap } from '@/hooks/useUserNameMap'
import { formatDateTime } from '@/utils/format'
import { message } from '@/utils/feedback'
import { parseQAReport } from '../desk/helpers'

interface Params {
  tab?: string
  max_score?: string
  risk_level?: string
  days?: string
  page: number
  page_size: number
}

export default function ImLowRatingsPage() {
  const navigate = useNavigate()
  const { t } = useTranslation()
  const userMap = useUserNameMap()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md
  const [params, setParams] = useUrlParams<Params>({
    tab: 'csat',
    page: 1,
    page_size: 20,
    max_score: '3',
    days: '30',
  })
  const activeTab = params.tab === 'qa' ? 'qa' : 'csat'
  const [searchForm] = Form.useForm()
  const [ticketOpen, setTicketOpen] = useState(false)
  const [ticketRow, setTicketRow] = useState<ImLowRatedRow | ImQAReportRow | null>(null)
  const [ticketNote, setTicketNote] = useState('')
  const [ticketSaving, setTicketSaving] = useState(false)

  const [qaList, setQaList] = useState<ImQAReportRow[]>([])
  const [qaTotal, setQaTotal] = useState(0)
  const [qaLoading, setQaLoading] = useState(false)

  const fetcher = useCallback(async (p: Params) => {
    const res = await listLowRatings({
      page: p.page,
      page_size: p.page_size,
      max_score: Number(p.max_score || 3),
      days: Number(p.days || 30),
    })
    return { list: res?.list ?? [], total: res?.total ?? 0 }
  }, [])
  const { list, total, loading, reload } = useTableQuery({
    params,
    fetcher,
    onError: useCallback(() => {
      message.error(t('加载失败'))
    }, [t]),
  })

  const qaReqIdRef = useRef(0)

  const loadQA = useCallback(async () => {
    const reqId = ++qaReqIdRef.current
    setQaLoading(true)
    try {
      const res = await listQAReports({
        page: params.page,
        page_size: params.page_size,
        risk_level: params.risk_level || undefined,
        days: Number(params.days || 30),
      })
      if (reqId !== qaReqIdRef.current) return
      setQaList(res?.list ?? [])
      setQaTotal(res?.total ?? 0)
    } catch {
      if (reqId === qaReqIdRef.current) message.error(t('加载 AI 质检报告失败'))
    } finally {
      if (reqId === qaReqIdRef.current) setQaLoading(false)
    }
  }, [params.days, params.page, params.page_size, params.risk_level, t])

  useEffect(() => {
    if (activeTab !== 'qa') return
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadQA()
    })
    return () => {
      alive = false
      qaReqIdRef.current += 1
    }
  }, [activeTab, loadQA])

  const openTicket = (row: ImLowRatedRow | ImQAReportRow) => {
    setTicketRow(row)
    const qa = parseQAReport(row.qa_report)
    if (activeTab === 'qa' && qa) {
      setTicketNote(
        t('AI 质检得分 {{score}}/100（风险：{{risk}}）\n问题：{{issues}}\n评语：{{summary}}\n会话 ID：{{pid}}', {
          score: qa.score,
          risk: qa.risk_level,
          issues: qa.issues?.join('；') || t('无'),
          summary: qa.summary || '—',
          pid: row.public_id,
        }),
      )
    } else {
      const score = row.rating_score ?? 0
      const comment = row.rating_comment || t('无文字评价')
      setTicketNote(
        t('访客评分 {{n}}/5\n评价：{{a}}\n会话摘要：{{b}}\n会话 ID：{{c}}', {
          n: score,
          a: comment,
          b: row.summary || row.last_message_preview || '—',
          c: row.public_id,
        }),
      )
    }
    setTicketOpen(true)
  }

  const submitTicket = async () => {
    if (!ticketRow) return
    setTicketSaving(true)
    try {
      const score = ticketRow.rating_score ?? 0
      const isHighRisk = ticketRow.qa_risk_level === 'high' || (score > 0 && score <= 2)
      const tk = await createTicket({
        title:
          activeTab === 'qa'
            ? t('IM AI 质检整改 {{score}}分 · {{m}}', {
                score: ticketRow.qa_score ?? 0,
                m: ticketRow.public_id.slice(0, 8),
              })
            : t('IM 低分复盘 ★{{n}} · {{m}}', { n: score, m: ticketRow.public_id.slice(0, 8) }),
        description: ticketNote,
        source: 'im',
        priority: isHighRisk ? 'high' : 'normal',
        conversation_public_id: ticketRow.public_id,
        im_visitor_id: ticketRow.visitor_id,
      })
      message.success(t('已建工单 {{n}}', { n: tk.ticket_no || tk.id }))
      setTicketOpen(false)
      navigate(`/ticket?id=${tk.id}`)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('建单失败'))
    } finally {
      setTicketSaving(false)
    }
  }

  const csatColumns: ColumnsType<ImLowRatedRow> = [
    {
      title: t('评分'),
      dataIndex: 'rating_score',
      width: 140,
      render: (s?: number) =>
        s ? (
          <Space size={4}>
            <Rate disabled value={s} style={{ fontSize: 14 }} />
            <Tag color={s <= 2 ? 'red' : 'orange'}>{s}</Tag>
          </Space>
        ) : (
          '—'
        ),
    },
    {
      title: t('评价'),
      dataIndex: 'rating_comment',
      ellipsis: true,
      render: (c?: string) => c || <Typography.Text type="secondary">{t('无文字')}</Typography.Text>,
    },
    {
      title: t('坐席'),
      dataIndex: 'agent_display_name',
      width: 120,
      render: (n: string | undefined, row) =>
        n || (row.agent_user_id ? displayUserName(userMap, row.agent_user_id) : '—'),
    },
    {
      title: t('预览 / 小结'),
      key: 'preview',
      ellipsis: true,
      render: (_, row) => row.summary || row.last_message_preview || '—',
    },
    {
      title: t('关闭时间'),
      dataIndex: 'closed_at',
      width: 170,
      render: (tt?: string) => (tt ? formatDateTime(tt) : '—'),
    },
    {
      title: t('会话'),
      dataIndex: 'public_id',
      width: 100,
      render: (id: string) => (
        <Typography.Text code style={{ fontSize: 12 }}>
          {id.slice(0, 8)}
        </Typography.Text>
      ),
    },
    {
      title: t('操作'),
      width: compactActions ? 48 : 88,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, row) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={2}
          actions={[
            { key: 'open', label: t('打开'), icon: <MessageOutlined />, onClick: () => navigate(`/im/desk?cid=${row.public_id}`) },
            { key: 'ticket', label: t('转工单'), icon: <FileTextOutlined />, onClick: () => openTicket(row) },
          ]}
        />
      ),
    },
  ]

  const qaColumns: ColumnsType<ImQAReportRow> = [
    {
      title: t('AI 质检分'),
      dataIndex: 'qa_score',
      width: 130,
      render: (s?: number, row?: ImQAReportRow) => (
        <Space size={4}>
          <Tag
            variant="filled"
            color={row?.qa_risk_level === 'high' ? 'red' : row?.qa_risk_level === 'medium' ? 'orange' : 'green'}
          >
            {s ?? '—'} {t('分')}
          </Tag>
          {row?.qa_risk_level ? (
            <Tag variant="filled" color={row.qa_risk_level === 'high' ? 'red' : row.qa_risk_level === 'medium' ? 'orange' : 'default'}>
              {row.qa_risk_level === 'high'
                ? t('高风险')
                : row.qa_risk_level === 'medium'
                  ? t('中风险')
                  : t('低风险')}
            </Tag>
          ) : null}
        </Space>
      ),
    },
    {
      title: t('维度得分'),
      key: 'dims',
      width: 190,
      render: (_, row) => {
        const qa = parseQAReport(row.qa_report)
        if (!qa) return '—'
        return (
          <Space size={4} wrap>
            <Tag variant="filled">{t('礼貌')} {qa.politeness}</Tag>
            <Tag variant="filled">{t('解决')} {qa.resolution}</Tag>
            <Tag variant="filled">{t('合规')} {qa.compliance}</Tag>
          </Space>
        )
      },
    },
    {
      title: t('质检发现与评语'),
      key: 'qa_summary',
      render: (_, row) => {
        const qa = parseQAReport(row.qa_report)
        if (!qa) return '—'
        return (
          <Space orientation="vertical" size={2}>
            <Typography.Text style={{ fontSize: 13 }}>{qa.summary}</Typography.Text>
            {qa.issues?.length ? (
              <Space size={4} wrap>
                {qa.issues.map((iss, idx) => (
                  <Tag key={idx} color="orange" variant="filled">{iss}</Tag>
                ))}
              </Space>
            ) : null}
          </Space>
        )
      },
    },
    {
      title: t('访客 / 坐席'),
      width: 140,
      render: (_, row) => (
        <Space orientation="vertical" size={0}>
          <Typography.Text style={{ fontSize: 12.5 }}>{row.visitor_name || `#${row.visitor_id}`}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {row.agent_display_name || (row.agent_user_id ? displayUserName(userMap, row.agent_user_id) : t('机器人'))}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('会话'),
      dataIndex: 'public_id',
      width: 100,
      render: (id: string) => (
        <Typography.Text code style={{ fontSize: 12 }}>
          {id.slice(0, 8)}
        </Typography.Text>
      ),
    },
    {
      title: t('操作'),
      width: compactActions ? 48 : 88,
      align: 'center' as const,
      fixed: 'right' as const,
      render: (_, row) => (
        <TableRowActions
          menuOnly={compactActions}
          maxInline={2}
          actions={[
            { key: 'open', label: t('打开'), icon: <MessageOutlined />, onClick: () => navigate(`/im/desk?cid=${row.public_id}`) },
            { key: 'ticket', label: t('转工单'), icon: <FileTextOutlined />, onClick: () => openTicket(row) },
          ]}
        />
      ),
    },
  ]

  return (
    <ListPageShell
      className="im-low-ratings-page"
      toolbar={
        <TableToolbar
          title={activeTab === 'qa' ? 'AI 自动质检中心' : '低分与质检中心'}
          total={activeTab === 'qa' ? qaTotal : total}
          icon={activeTab === 'qa' ? <SafetyCertificateOutlined /> : <StarOutlined />}
          gradient={
            activeTab === 'qa'
              ? 'linear-gradient(135deg, #34d399, #059669)'
              : 'linear-gradient(135deg, #fbbf24, #d97706)'
          }
          glow={activeTab === 'qa' ? 'rgba(5, 150, 105, 0.35)' : 'rgba(217, 119, 6, 0.35)'}
          description={t('整合访客 CSAT 低分回流与会话结束自动 AI 质检，一键复盘转工单')}
          extra={
            <Space wrap>
              <GlassSegmented
                size="sm"
                aria-label={t('质检视图')}
                value={activeTab}
                onChange={(v) => setParams({ ...params, tab: String(v), page: 1 })}
                options={[
                  { label: t('低分会话 (CSAT)'), value: 'csat' },
                  { label: t('AI 自动质检'), value: 'qa' },
                ]}
              />
              <Button onClick={() => navigate('/im/stats')}>{t('客服统计')}</Button>
              <Button
                icon={<ReloadOutlined />}
                onClick={() => (activeTab === 'qa' ? void loadQA() : void reload())}
              >
                {t('刷新')}
              </Button>
            </Space>
          }
        />
      }
    >
      <Form
        form={searchForm}
        layout="inline"
        className="list-filter-form"
        style={{ marginBottom: 16, rowGap: 8 }}
        initialValues={{
          max_score: params.max_score || '3',
          risk_level: params.risk_level || undefined,
          days: params.days || '30',
        }}
        onFinish={(v) =>
          setParams({
            ...params,
            page: 1,
            max_score: v.max_score || '3',
            risk_level: v.risk_level || undefined,
            days: v.days || '30',
          })
        }
      >
        {activeTab === 'csat' ? (
          <Form.Item name="max_score" label={t('最高分')}>
            <Select
              style={{ width: 120 }}
              options={[
                { value: '2', label: t('≤ 2 星') },
                { value: '3', label: t('≤ 3 星') },
                { value: '4', label: t('≤ 4 星') },
              ]}
            />
          </Form.Item>
        ) : (
          <Form.Item name="risk_level" label={t('风险等级')}>
            <Select
              allowClear
              placeholder={t('全部风险')}
              style={{ width: 130 }}
              options={[
                { value: 'high', label: t('高风险') },
                { value: 'medium', label: t('中风险') },
                { value: 'low', label: t('低风险') },
              ]}
            />
          </Form.Item>
        )}
        <Form.Item name="days" label={t('范围')}>
          <Select
            style={{ width: 120 }}
            options={[
              { value: '7', label: t('近 7 天') },
              { value: '30', label: t('近 30 天') },
              { value: '90', label: t('近 90 天') },
            ]}
          />
        </Form.Item>
        <Form.Item>
          <Space>
            <Button type="primary" htmlType="submit">
              {t('查询')}
            </Button>
            <Button
              onClick={() => {
                searchForm.setFieldsValue({ max_score: '3', risk_level: undefined, days: '30' })
                setParams({ tab: activeTab, page: 1, page_size: 20, max_score: '3', days: '30' })
              }}
            >
              {t('重置')}
            </Button>
          </Space>
        </Form.Item>
      </Form>

      {activeTab === 'csat' ? (
        <Table
          rowKey="id"
          loading={loading}
          columns={csatColumns}
          dataSource={list}
          locale={{ emptyText: <GlassEmpty text="暂无低分会话" /> }}
          pagination={{
            current: params.page,
            pageSize: params.page_size,
            total,
            showSizeChanger: true,
            showTotal: (n) => t('共 {{n}} 条', { n }),
            onChange: (page, page_size) => setParams({ ...params, page, page_size }),
          }}
          scroll={{ x: 960 }}
        />
      ) : (
        <Table
          rowKey="id"
          loading={qaLoading}
          columns={qaColumns}
          dataSource={qaList}
          locale={{ emptyText: <GlassEmpty text={t('暂无 AI 质检记录（关闭会话或工作台点「质检」自动生成）')} /> }}
          pagination={{
            current: params.page,
            pageSize: params.page_size,
            total: qaTotal,
            showSizeChanger: true,
            showTotal: (n) => t('共 {{n}} 条', { n }),
            onChange: (page, page_size) => setParams({ ...params, page, page_size }),
          }}
          scroll={{ x: 980 }}
        />
      )}

      <Modal
        title={activeTab === 'qa' ? t('AI 质检会话转工单') : t('低分会话转工单')}
        open={ticketOpen}
        onCancel={() => setTicketOpen(false)}
        onOk={() => void submitTicket()}
        confirmLoading={ticketSaving}
        okText={t('创建工单')}
        destroyOnHidden
      >
        <Typography.Paragraph type="secondary" style={{ marginBottom: 8 }}>
          {t('将评价/质检结论与会话上下文写入工单描述，便于跟踪改进。')}
        </Typography.Paragraph>
        <Input.TextArea
          rows={8}
          value={ticketNote}
          onChange={(e) => setTicketNote(e.target.value)}
        />
      </Modal>
    </ListPageShell>
  )
}
