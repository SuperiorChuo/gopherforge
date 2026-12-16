import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Drawer,
  Form,
  Input,
  Modal,
  Popconfirm,
  Progress,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd'
import {
  DeleteOutlined,
  PauseCircleOutlined,
  PhoneOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  UnorderedListOutlined,
  UploadOutlined,
} from '@ant-design/icons'
import type { ColumnsType } from 'antd/es/table'
import { message } from '@/utils/feedback'
import {
  CC_DISPOSITION_META,
  claimNextCcLead,
  createCcCampaign,
  deleteCcCampaign,
  importCcCampaignLeads,
  listCcCampaignLeads,
  listCcCampaigns,
  recordCcLeadOutcome,
  updateCcCampaign,
  type CcCampaign,
  type CcCampaignLead,
} from '@/api/cc'
import GlassEmpty from '@/components/common/GlassEmpty'
import { formatDateTime } from '@/utils/format'

const { Text, Paragraph } = Typography

const CAMPAIGN_STATUS_META: Record<string, { label: string; color: string }> = {
  draft: { label: '草稿', color: 'default' },
  running: { label: '进行中', color: 'processing' },
  paused: { label: '已暂停', color: 'warning' },
  completed: { label: '已完成', color: 'success' },
}

const LEAD_STATUS_META: Record<string, { label: string; color: string }> = {
  pending: { label: '待呼', color: 'default' },
  dialing: { label: '外呼中', color: 'processing' },
  connected: { label: '已接通', color: 'success' },
  no_answer: { label: '无人接听', color: 'orange' },
  busy: { label: '占线', color: 'warning' },
  failed: { label: '呼叫失败', color: 'error' },
  skipped: { label: '已跳过', color: 'default' },
}

interface CcCampaignPanelProps {
  agentExt?: string
  onDialNumber?: (phone: string) => void
}

/**
 * 外呼任务批次 & 名单拨号池（内嵌坐席工作台）：
 * 支持批次创建、批量导入名单、原子领取下一条待呼线索、话术脚本展示与外呼结果回写。
 */
export default function CcCampaignPanel({ agentExt, onDialNumber }: CcCampaignPanelProps) {
  const { t } = useTranslation()
  const [campaigns, setCampaigns] = useState<CcCampaign[]>([])
  const [loading, setLoading] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [creating, setCreating] = useState(false)
  const [createForm] = Form.useForm<{ name: string; description?: string; caller_ext?: string; script?: string }>()

  // 批量导入名单弹窗
  const [importFor, setImportFor] = useState<CcCampaign | null>(null)
  const [importText, setImportText] = useState('')
  const [importing, setImporting] = useState(false)

  // 查看名单池抽屉
  const [leadsFor, setLeadsFor] = useState<CcCampaign | null>(null)
  const [leads, setLeads] = useState<CcCampaignLead[]>([])
  const [leadsLoading, setLeadsLoading] = useState(false)

  // 当前已领取的外呼线索 + 话术卡片
  const [activeLead, setActiveLead] = useState<{
    campaignId: number
    campaignName: string
    script: string
    lead: CcCampaignLead
  } | null>(null)
  const [claimingId, setClaimingId] = useState<number | null>(null)
  const [outcomeDisposition, setOutcomeDisposition] = useState<string>('resolved')
  const [outcomeRemark, setOutcomeRemark] = useState('')
  const [savingOutcome, setSavingOutcome] = useState(false)

  const campaignsReqIdRef = useRef(0)

  const loadCampaigns = useCallback(async () => {
    const reqId = ++campaignsReqIdRef.current
    setLoading(true)
    try {
      const res = await listCcCampaigns({ page: 1, page_size: 50 })
      if (reqId === campaignsReqIdRef.current) setCampaigns(res.list ?? [])
    } catch {
      if (reqId === campaignsReqIdRef.current) message.error(t('获取外呼任务批次失败'))
    } finally {
      if (reqId === campaignsReqIdRef.current) setLoading(false)
    }
  }, [t])

  useEffect(() => {
    let alive = true
    void Promise.resolve().then(() => {
      if (alive) void loadCampaigns()
    })
    return () => {
      alive = false
      campaignsReqIdRef.current += 1
    }
  }, [loadCampaigns])

  const loadLeads = useCallback(async (campId: number) => {
    setLeadsLoading(true)
    try {
      const res = await listCcCampaignLeads(campId, { page: 1, page_size: 100 })
      setLeads(res.list ?? [])
    } catch {
      message.error(t('获取名单池失败'))
    } finally {
      setLeadsLoading(false)
    }
  }, [t])

  const onCreate = async () => {
    const vals = await createForm.validateFields().catch(() => null)
    if (!vals) return
    setCreating(true)
    try {
      await createCcCampaign({
        name: vals.name.trim(),
        description: vals.description?.trim() || '',
        caller_ext: vals.caller_ext?.trim() || agentExt || '',
        script: vals.script?.trim() || '',
        status: 'running',
      })
      message.success(t('外呼批次已创建'))
      setCreateOpen(false)
      createForm.resetFields()
      void loadCampaigns()
    } catch {
      // 拦截器提示
    } finally {
      setCreating(false)
    }
  }

  const onToggleStatus = async (row: CcCampaign) => {
    const next = row.status === 'running' ? 'paused' : 'running'
    try {
      await updateCcCampaign(row.id, { status: next })
      message.success(next === 'running' ? t('外呼批次已启动') : t('外呼批次已暂停'))
      void loadCampaigns()
    } catch {
      // 拦截器提示
    }
  }

  const onDelete = async (id: number) => {
    try {
      await deleteCcCampaign(id)
      message.success(t('已删除外呼批次'))
      if (activeLead?.campaignId === id) setActiveLead(null)
      void loadCampaigns()
    } catch {
      // 拦截器提示
    }
  }

  const onImport = async () => {
    if (!importFor) return
    const lines = importText
      .split(/\r?\n/)
      .map((l) => l.trim())
      .filter(Boolean)
    const parsed = lines
      .map((line) => {
        const parts = line.split(/[,，\t]+/).map((p) => p.trim())
        return {
          phone: parts[0] || '',
          customer_name: parts[1] || '',
          extra_note: parts[2] || '',
        }
      })
      .filter((x) => x.phone)
    if (parsed.length === 0) {
      message.warning(t('请至少输入一条有效号码（每行格式：手机号,客户姓名,备注）'))
      return
    }
    setImporting(true)
    try {
      const res = await importCcCampaignLeads(importFor.id, parsed)
      message.success(t('导入完成：新增 {{ins}} 条，跳过重复 {{skip}} 条', { ins: res.inserted, skip: res.skipped }))
      setImportFor(null)
      setImportText('')
      void loadCampaigns()
    } catch {
      // 拦截器提示
    } finally {
      setImporting(false)
    }
  }

  const onClaimNext = async (row: CcCampaign) => {
    setClaimingId(row.id)
    try {
      const res = await claimNextCcLead(row.id, agentExt || row.caller_ext)
      setActiveLead({
        campaignId: row.id,
        campaignName: res.campaign.name || row.name,
        script: res.script || row.script,
        lead: res.lead,
      })
      setOutcomeDisposition('resolved')
      setOutcomeRemark('')
      message.success(t('已领取号码 {{phone}}', { phone: res.lead.phone }))
      void loadCampaigns()
    } catch {
      // 无待呼号码等错误由拦截器提示
    } finally {
      setClaimingId(null)
    }
  }

  const onSubmitOutcome = async (status: 'connected' | 'no_answer' | 'busy' | 'skipped') => {
    if (!activeLead) return
    setSavingOutcome(true)
    try {
      await recordCcLeadOutcome(activeLead.campaignId, activeLead.lead.id, {
        status,
        disposition: status === 'connected' ? outcomeDisposition : '',
        remark: outcomeRemark.trim(),
      })
      message.success(t('外呼结果已回写'))
      setActiveLead(null)
      setOutcomeRemark('')
      void loadCampaigns()
    } catch {
      // 拦截器提示
    } finally {
      setSavingOutcome(false)
    }
  }

  const columns: ColumnsType<CcCampaign> = [
    {
      title: t('外呼批次'),
      dataIndex: 'name',
      render: (v: string, row) => (
        <div>
          <Text strong>{v}</Text>
          {row.description ? (
            <div><Text type="secondary" style={{ fontSize: 12 }}>{row.description}</Text></div>
          ) : null}
        </div>
      ),
    },
    {
      title: t('状态'),
      dataIndex: 'status',
      width: 96,
      render: (v: string) => {
        const meta = CAMPAIGN_STATUS_META[v] ?? { label: v, color: 'default' }
        return <Tag color={meta.color} variant="filled">{t(meta.label)}</Tag>
      },
    },
    {
      title: t('外呼进度'),
      width: 210,
      render: (_, row) => {
        const pct = row.total_leads > 0 ? Math.round((row.dialed_count / row.total_leads) * 100) : 0
        const connRate = row.dialed_count > 0 ? Math.round((row.connected_count / row.dialed_count) * 100) : 0
        return (
          <div>
            <Progress percent={pct} size="small" />
            <Text type="secondary" style={{ fontSize: 12 }}>
              {t('已呼 {{d}}/{{t}} · 接通 {{c}} ({{r}}%)', {
                d: row.dialed_count,
                t: row.total_leads,
                c: row.connected_count,
                r: connRate,
              })}
            </Text>
          </div>
        )
      },
    },
    {
      title: t('操作'),
      width: 310,
      render: (_, row) => (
        <Space size={6} wrap>
          <Button
            type="primary"
            size="small"
            icon={<PhoneOutlined />}
            disabled={row.status !== 'running' || row.total_leads === 0}
            loading={claimingId === row.id}
            onClick={() => void onClaimNext(row)}
          >
            {t('领取下一号')}
          </Button>
          <Button
            size="small"
            icon={<UploadOutlined />}
            onClick={() => {
              setImportText('')
              setImportFor(row)
            }}
          >
            {t('导入名单')}
          </Button>
          <Button
            size="small"
            icon={<UnorderedListOutlined />}
            onClick={() => {
              setLeadsFor(row)
              void loadLeads(row.id)
            }}
          >
            {t('名单池')}
          </Button>
          <Button
            size="small"
            icon={row.status === 'running' ? <PauseCircleOutlined /> : <PlayCircleOutlined />}
            onClick={() => void onToggleStatus(row)}
          >
            {row.status === 'running' ? t('暂停') : t('启动')}
          </Button>
          <Popconfirm title={t('删除该外呼批次及其全部名单？')} onConfirm={() => void onDelete(row.id)}>
            <Button size="small" danger type="text" icon={<DeleteOutlined />} aria-label={t('删除')} />
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      {activeLead && (
        <Card
          variant="borderless"
          title={
            <Space>
              <PhoneOutlined style={{ color: 'var(--c-primary)' }} />
              <span>{t('当前外呼线索：{{name}}', { name: activeLead.campaignName })}</span>
              <Tag color="processing">{t('第 {{n}} 次外呼', { n: activeLead.lead.attempts })}</Tag>
            </Space>
          }
          extra={
            <Space>
              {onDialNumber && (
                <Button
                  type="primary"
                  size="small"
                  icon={<PhoneOutlined />}
                  onClick={() => onDialNumber(activeLead.lead.phone)}
                >
                  {t('一键拨打')}
                </Button>
              )}
              <Button size="small" onClick={() => setActiveLead(null)}>{t('收起')}</Button>
            </Space>
          }
        >
          <Space orientation="vertical" size={12} style={{ width: '100%' }}>
            <Space size={16} wrap>
              <Text strong style={{ fontSize: 18, fontVariantNumeric: 'tabular-nums' }}>
                {activeLead.lead.phone}
              </Text>
              {activeLead.lead.customer_name && <Tag color="blue">{activeLead.lead.customer_name}</Tag>}
              {activeLead.lead.extra_note && <Text type="secondary">{activeLead.lead.extra_note}</Text>}
            </Space>

            {activeLead.script && (
              <Alert
                type="info"
                showIcon
                title={t('外呼话术脚本')}
                description={<Paragraph style={{ marginBottom: 0, whiteSpace: 'pre-wrap' }}>{activeLead.script}</Paragraph>}
              />
            )}

            <Space wrap style={{ width: '100%' }}>
              <Select
                style={{ width: 150 }}
                value={outcomeDisposition}
                onChange={setOutcomeDisposition}
                options={Object.entries(CC_DISPOSITION_META).map(([value, meta]) => ({
                  value,
                  label: t(meta.label),
                }))}
              />
              <Input
                style={{ width: 280 }}
                placeholder={t('外呼沟通备注（选填）')}
                value={outcomeRemark}
                onChange={(e) => setOutcomeRemark(e.target.value)}
              />
              <Button type="primary" loading={savingOutcome} onClick={() => void onSubmitOutcome('connected')}>
                {t('标记已接通')}
              </Button>
              <Button loading={savingOutcome} onClick={() => void onSubmitOutcome('no_answer')}>
                {t('无人接听')}
              </Button>
              <Button loading={savingOutcome} onClick={() => void onSubmitOutcome('busy')}>
                {t('占线')}
              </Button>
              <Button loading={savingOutcome} onClick={() => void onSubmitOutcome('skipped')}>
                {t('跳过')}
              </Button>
            </Space>
          </Space>
        </Card>
      )}

      <Card
        variant="borderless"
        title={t('外呼任务批次与拨号池')}
        extra={
          <Space>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                createForm.resetFields()
                setCreateOpen(true)
              }}
            >
              {t('新建外呼批次')}
            </Button>
            <Button icon={<ReloadOutlined />} onClick={() => void loadCampaigns()}>
              {t('刷新')}
            </Button>
          </Space>
        }
      >
        <Table<CcCampaign>
          rowKey="id"
          size="small"
          loading={loading}
          dataSource={campaigns}
          columns={columns}
          pagination={false}
          scroll={{ x: 760 }}
          locale={{ emptyText: <GlassEmpty text="暂无外呼任务批次，点击右上角新建并导入客户名单" compact /> }}
        />
      </Card>

      <Modal
        title={t('新建外呼任务批次')}
        open={createOpen}
        confirmLoading={creating}
        okText={t('创建批次')}
        onOk={() => void onCreate()}
        onCancel={() => setCreateOpen(false)}
        destroyOnHidden
      >
        <Form form={createForm} layout="vertical">
          <Form.Item name="name" label={t('批次名称')} rules={[{ required: true, message: t('请输入批次名称') }]}>
            <Input maxLength={128} placeholder={t('例如：老客户续费回访 Q4')} />
          </Form.Item>
          <Form.Item name="description" label={t('批次说明')}>
            <Input maxLength={255} placeholder={t('可选：目标客群与回访说明')} />
          </Form.Item>
          <Form.Item name="caller_ext" label={t('默认主叫分机（可选）')}>
            <Input maxLength={32} placeholder={agentExt || t('如 1001')} />
          </Form.Item>
          <Form.Item name="script" label={t('坐席外呼话术脚本')}>
            <Input.TextArea rows={4} maxLength={4000} placeholder={t('输入开场白、核心卖点与异议处理指引，领号时自动弹给坐席')} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={t('批量导入外呼名单：{{name}}', { name: importFor?.name ?? '' })}
        open={!!importFor}
        confirmLoading={importing}
        okText={t('确认导入')}
        onOk={() => void onImport()}
        onCancel={() => setImportFor(null)}
        destroyOnHidden
      >
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          <Text type="secondary">
            {t('每行一条，支持逗号或 Tab 分隔：手机号,客户姓名,备注（同批次重复号码自动去重，单次最多 500 条）')}
          </Text>
          <Input.TextArea
            rows={8}
            placeholder={t('13800138001,张先生,VIP 客户\n13900139002,李女士,即将到期')}
            value={importText}
            onChange={(e) => setImportText(e.target.value)}
          />
        </Space>
      </Modal>

      <Drawer
        title={t('外呼名单池：{{name}}', { name: leadsFor?.name ?? '' })}
        open={!!leadsFor}
        onClose={() => setLeadsFor(null)}
        width={720}
        destroyOnHidden
      >
        <Table<CcCampaignLead>
          rowKey="id"
          size="small"
          loading={leadsLoading}
          dataSource={leads}
          pagination={{ pageSize: 20 }}
          columns={[
            { title: t('号码'), dataIndex: 'phone', width: 135, render: (v: string) => <span className="cell-mono">{v}</span> },
            { title: t('客户'), dataIndex: 'customer_name', width: 110, render: (v: string) => v || '—' },
            {
              title: t('状态'),
              dataIndex: 'status',
              width: 96,
              render: (v: string) => {
                const m = LEAD_STATUS_META[v] ?? { label: v, color: 'default' }
                return <Tag color={m.color} variant="filled">{t(m.label)}</Tag>
              },
            },
            {
              title: t('小结'),
              dataIndex: 'disposition',
              width: 100,
              render: (v: string) => {
                if (!v) return <span className="cell-dim">—</span>
                const m = CC_DISPOSITION_META[v]
                return <Tag color={m?.color || 'default'}>{m ? t(m.label) : v}</Tag>
              },
            },
            { title: t('次数'), dataIndex: 'attempts', width: 64 },
            { title: t('备注'), dataIndex: 'remark', ellipsis: true, render: (v: string, r) => v || r.extra_note || '—' },
            { title: t('最近外呼'), dataIndex: 'last_dialed_at', width: 150, render: (v?: string) => (v ? formatDateTime(v) : '—') },
          ]}
        />
      </Drawer>
    </Space>
  )
}
