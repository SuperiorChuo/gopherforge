import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import {
  Button,
  Card,
  Checkbox,
  Divider,
  Form,
  Input,
  InputNumber,
  Radio,
  Select,
  Space,
  Table,
  Tag,
  TimePicker,
  Typography,
  Grid,
} from 'antd'
import {
  ReloadOutlined,
  GlobalOutlined,
  EditOutlined,
  CopyOutlined,
  PlusOutlined,
  DeleteOutlined,
} from '@ant-design/icons'
import dayjs, { type Dayjs } from 'dayjs'
import { message } from '@/utils/feedback'
import { copyToClipboard } from '@/utils/clipboard'
import request from '@/utils/request'
import { getSiteSecret, listSkillGroups, type ImSkillGroup } from '@/api/im'
import { getKbCollections } from '@/api/ai'
import { getEnabledAIModels, type AIModel } from '@/api/ai/model'
import type { AiKbCollection } from '@/types'
import ListPageShell from '@/components/common/ListPageShell'
import TableToolbar from '@/components/common/TableToolbar'
import TableRowActions from '@/components/common/TableRowActions'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import { FluidToggle } from '@/components/dinggao'
import { useTableQuery } from '@/hooks/useTableQuery'

type IntentRule = {
  keywords: string[]
  skill_group_id: number
}

type IntentRuleFormItem = {
  keywords?: string
  skill_group_id?: number
}

type SiteRow = {
  id: number
  app_key: string
  name: string
  welcome_text: string
  allowed_origins: string
  default_skill_group_id?: number
  status: number
  bot_enabled?: boolean
  bot_kb_enabled?: boolean
  bot_model_id?: number
  kb_collection_id?: number
  auto_transfer_miss_count?: number
  bot_tools_enabled?: boolean
  intent_routing_rules?: string
  sla_queue_seconds?: number
  sla_reply_seconds?: number
  auto_qa_enabled?: boolean
  hmac_secret_enabled?: boolean
  bot_system_prompt?: string
  business_hours?: string
  widget_config?: string
  snippet?: string
}

function parseIntentRules(raw?: string): IntentRuleFormItem[] {
  if (!raw) return []
  try {
    const arr = JSON.parse(raw)
    if (!Array.isArray(arr)) return []
    return arr
      .filter((r): r is IntentRule => !!r && typeof r === 'object')
      .map((r) => ({
        keywords: Array.isArray(r.keywords) ? r.keywords.join(', ') : '',
        skill_group_id: typeof r.skill_group_id === 'number' ? r.skill_group_id : undefined,
      }))
  } catch {
    return []
  }
}

function serializeIntentRules(items?: IntentRuleFormItem[]): string {
  if (!Array.isArray(items) || items.length === 0) return ''
  const cleaned: IntentRule[] = []
  for (const item of items) {
    const kws = String(item?.keywords || '')
      .split(/[,，、\n]/)
      .map((s) => s.trim())
      .filter(Boolean)
    const sgId = Number(item?.skill_group_id || 0)
    if (kws.length > 0 && sgId > 0) {
      cleaned.push({ keywords: kws, skill_group_id: sgId })
    }
  }
  return cleaned.length > 0 ? JSON.stringify(cleaned) : ''
}

type WidgetCfg = {
  primary_color: string
  position: 'right' | 'left'
  launcher_text: string
  pre_chat_enabled: boolean
  quick_questions: string[]
}

function parseWidgetCfg(raw?: string): WidgetCfg {
  try {
    const o = JSON.parse(raw || '{}')
    return {
      primary_color: typeof o.primary_color === 'string' && o.primary_color ? o.primary_color : '#2563eb',
      position: o.position === 'left' ? 'left' : 'right',
      launcher_text: typeof o.launcher_text === 'string' ? o.launcher_text : '',
      pre_chat_enabled: !!o.pre_chat_enabled,
      quick_questions: Array.isArray(o.quick_questions) ? o.quick_questions.filter((x: unknown) => typeof x === 'string') : [],
    }
  } catch {
    return { primary_color: '#2563eb', position: 'right', launcher_text: '', pre_chat_enabled: false, quick_questions: [] }
  }
}

type BizHours = {
  enabled: boolean
  days: number[]
  start: string
  end: string
  off_text?: string
}

const DAY_OPTIONS = [
  { label: '一', value: 1 }, { label: '二', value: 2 }, { label: '三', value: 3 },
  { label: '四', value: 4 }, { label: '五', value: 5 }, { label: '六', value: 6 }, { label: '日', value: 7 },
]

function bizHoursToForm(bh: BizHours) {
  return {
    bh_enabled: bh.enabled,
    bh_days: bh.days,
    bh_range: [dayjs(bh.start, 'HH:mm'), dayjs(bh.end, 'HH:mm')],
    bh_off_text: bh.off_text || '',
  }
}

function parseBizHours(raw?: string): BizHours {
  try {
    const o = JSON.parse(raw || '{}')
    return {
      enabled: !!o.enabled,
      days: Array.isArray(o.days) && o.days.length ? o.days : [1, 2, 3, 4, 5],
      start: o.start || '09:00',
      end: o.end || '18:00',
      off_text: o.off_text || '',
    }
  } catch {
    return { enabled: false, days: [1, 2, 3, 4, 5], start: '09:00', end: '18:00', off_text: '' }
  }
}

function parseOrigins(raw: string): string {
  try {
    const arr = JSON.parse(raw || '[]')
    if (Array.isArray(arr)) return arr.join('\n')
  } catch {
    /* ignore */
  }
  return raw || ''
}

function toOriginsJSON(text: string): string[] {
  return text
    .split(/\n|,/)
    .map((s) => s.trim())
    .filter(Boolean)
}

export default function ImSitesPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const screens = Grid.useBreakpoint()
  const compactActions = !screens.md
  // editing=行 → 编辑；creating → 新增；二者共用同一张表单卡
  const [editing, setEditing] = useState<SiteRow | null>(null)
  const [creating, setCreating] = useState(false)
  const [skillGroups, setSkillGroups] = useState<ImSkillGroup[]>([])
  const [aiModels, setAiModels] = useState<AIModel[]>([])
  const [kbCollections, setKbCollections] = useState<AiKbCollection[]>([])
  const [revealedSecret, setRevealedSecret] = useState<string>('')
  const [secretLoading, setSecretLoading] = useState(false)
  const [form] = Form.useForm()

  useEffect(() => {
    listSkillGroups()
      .then((res) => setSkillGroups(res.list || []))
      .catch(() => {})
    getEnabledAIModels()
      .then((res) => {
        const rows = Array.isArray(res) ? res : []
        setAiModels(rows.filter((m) => !m.capabilities?.length || m.capabilities.includes('chat')))
      })
      .catch(() => {})
    getKbCollections()
      .then((res) => {
        const rows = Array.isArray(res) ? res : res?.list || []
        setKbCollections(rows)
      })
      .catch(() => {})
  }, [])

  const fetcher = useCallback(async () => {
    const data = (await request.get('/api/v1/im/admin/sites')) as { list: SiteRow[] }
    const list = data.list || []
    return { list, total: list.length }
  }, [])
  const { list, loading, reload } = useTableQuery({
    params: {},
    fetcher,
    onError: useCallback(() => message.error(t('加载失败')), [t]),
  })

  function openEdit(row: SiteRow) {
    setCreating(false)
    setEditing(row)
    setRevealedSecret('')
    const wcfg = parseWidgetCfg(row.widget_config)
    form.setFieldsValue({
      name: row.name,
      welcome_text: row.welcome_text,
      allowed_origins: parseOrigins(row.allowed_origins),
      default_skill_group_id: row.default_skill_group_id || undefined,
      enabled: row.status === 1,
      bot_enabled: row.bot_enabled !== false,
      bot_kb_enabled: row.bot_kb_enabled !== false,
      bot_model_id: row.bot_model_id || undefined,
      kb_collection_id: row.kb_collection_id || undefined,
      auto_transfer_miss_count: row.auto_transfer_miss_count ?? 3,
      bot_tools_enabled: !!row.bot_tools_enabled,
      intent_routing_rules: parseIntentRules(row.intent_routing_rules),
      sla_queue_seconds: row.sla_queue_seconds ?? 60,
      sla_reply_seconds: row.sla_reply_seconds ?? 90,
      auto_qa_enabled: row.auto_qa_enabled !== false,
      hmac_secret_enabled: !!row.hmac_secret_enabled,
      bot_system_prompt: row.bot_system_prompt || '',
      wc_primary_color: wcfg.primary_color,
      wc_position: wcfg.position,
      wc_launcher_text: wcfg.launcher_text,
      wc_pre_chat_enabled: wcfg.pre_chat_enabled,
      wc_quick_questions: wcfg.quick_questions,
      ...bizHoursToForm(parseBizHours(row.business_hours)),
    })
  }

  function openCreate() {
    setEditing(null)
    setCreating(true)
    setRevealedSecret('')
    const wcfg = parseWidgetCfg()
    form.setFieldsValue({
      name: '',
      welcome_text: '',
      allowed_origins: '',
      default_skill_group_id: undefined,
      enabled: true,
      bot_enabled: true,
      bot_kb_enabled: true,
      bot_model_id: undefined,
      kb_collection_id: undefined,
      auto_transfer_miss_count: 3,
      bot_tools_enabled: false,
      intent_routing_rules: [],
      sla_queue_seconds: 60,
      sla_reply_seconds: 90,
      auto_qa_enabled: true,
      hmac_secret_enabled: false,
      bot_system_prompt: '',
      wc_primary_color: wcfg.primary_color,
      wc_position: wcfg.position,
      wc_launcher_text: wcfg.launcher_text,
      wc_pre_chat_enabled: wcfg.pre_chat_enabled,
      wc_quick_questions: wcfg.quick_questions,
      ...bizHoursToForm(parseBizHours()),
    })
  }

  function closeEditor() {
    setEditing(null)
    setCreating(false)
  }

  async function onSave() {
    if (!editing && !creating) return
    const values = await form.validateFields()
    const bh: BizHours = {
      enabled: !!values.bh_enabled,
      days: values.bh_days || [],
      start: values.bh_range?.[0] ? (values.bh_range[0] as Dayjs).format('HH:mm') : '09:00',
      end: values.bh_range?.[1] ? (values.bh_range[1] as Dayjs).format('HH:mm') : '18:00',
      off_text: values.bh_off_text || '',
    }
    const widgetCfg: WidgetCfg = {
      primary_color: (values.wc_primary_color || '#2563eb').trim(),
      position: values.wc_position === 'left' ? 'left' : 'right',
      launcher_text: (values.wc_launcher_text || '').trim(),
      pre_chat_enabled: !!values.wc_pre_chat_enabled,
      quick_questions: Array.isArray(values.wc_quick_questions)
        ? values.wc_quick_questions.map((x: string) => x.trim()).filter(Boolean)
        : [],
    }
    const body = {
      name: values.name,
      welcome_text: values.welcome_text,
      allowed_origins: toOriginsJSON(values.allowed_origins || ''),
      default_skill_group_id: values.default_skill_group_id || 0,
      status: values.enabled === false ? 0 : 1,
      bot_enabled: !!values.bot_enabled,
      bot_kb_enabled: !!values.bot_kb_enabled,
      bot_model_id: values.bot_model_id || 0,
      kb_collection_id: values.kb_collection_id || 0,
      auto_transfer_miss_count: typeof values.auto_transfer_miss_count === 'number' ? values.auto_transfer_miss_count : 3,
      bot_tools_enabled: !!values.bot_tools_enabled,
      intent_routing_rules: serializeIntentRules(values.intent_routing_rules),
      sla_queue_seconds: typeof values.sla_queue_seconds === 'number' ? values.sla_queue_seconds : 60,
      sla_reply_seconds: typeof values.sla_reply_seconds === 'number' ? values.sla_reply_seconds : 90,
      auto_qa_enabled: values.auto_qa_enabled !== false,
      hmac_secret_enabled: !!values.hmac_secret_enabled,
      bot_system_prompt: values.bot_system_prompt || '',
      business_hours: bh.enabled ? JSON.stringify(bh) : '',
      widget_config: JSON.stringify(widgetCfg),
    }
    try {
      if (creating) {
        await request.post('/api/v1/im/admin/sites', body)
        message.success(t('站点已创建，复制埋码即可接入'))
      } else {
        await request.put(`/api/v1/im/admin/sites/${editing!.id}`, body)
        message.success(t('已保存'))
      }
      closeEditor()
      await reload()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('保存失败'))
    }
  }

  function copySnippet(snippet?: string) {
    if (!snippet) return
    void copyToClipboard(snippet).then(
      (ok) => (ok ? message.success(t('埋码已复制')) : message.error(t('复制失败，请手动选择'))),
    )
  }

  return (
    <div className="page-list im-sites-page">
      <ListPageShell
        toolbar={
          <TableToolbar
            title="埋码站点"
            total={list.length}
            icon={<GlobalOutlined />}
            gradient="linear-gradient(135deg, #22d3ee, #0891b2)"
            glow="rgba(8, 145, 178, 0.4)"
            description="客服组件埋码接入的站点与来源白名单"
            extra={
              <Space wrap>
                <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                  {t('新增站点')}
                </Button>
                <Button href="/im/widget/demo.html" target="_blank">
                  {t('打开埋码演示页')}
                </Button>
                <Button onClick={() => navigate('/im/desk')}>{t('坐席工作台')}</Button>
                <Button onClick={() => navigate('/im/skills')}>{t('技能组')}</Button>
                <Button icon={<ReloadOutlined />} onClick={() => { void reload() }}>{t('刷新')}</Button>
              </Space>
            }
          />}
      >
        <Typography.Paragraph type="secondary">
          {t('将「埋码」粘贴到客户网站')}<code>&lt;/body&gt;</code>{t('前。聊天在 iframe 中打开，避免污染客户站样式。请把客户站域名加入「允许来源」。')}
        </Typography.Paragraph>
        <Table
          rowKey="id"
          className="list-table"
          loading={loading}
          dataSource={list}
          pagination={false}
          locale={{ emptyText: <GlassEmpty text="暂无接入站点" compact /> }}
          columns={[
            { title: 'ID', dataIndex: 'id', width: 70 },
            {
              title: 'App Key',
              dataIndex: 'app_key',
              width: 140,
              render: (v: string) => <span className="cell-mono">{v}</span>,
            },
            { title: t('名称'), dataIndex: 'name' },
            {
              title: t('状态'),
              dataIndex: 'status',
              width: 100,
              render: (v: number) =>
                v === 1 ? <StatusPill tone="success" label="启用" /> : <StatusPill tone="muted" label="停用" />,
            },
            {
              title: t('机器人'),
              dataIndex: 'bot_enabled',
              width: 110,
              render: (v: boolean) =>
                v ? <StatusPill tone="info" label="已开启" pulse={false} /> : <StatusPill tone="muted" label="关闭" />,
            },
            {
              title: t('AI 模型 / 知识集'),
              width: 220,
              render: (_, row) => {
                const model = aiModels.find((m) => m.id === row.bot_model_id)
                const col = kbCollections.find((c) => c.id === row.kb_collection_id)
                return (
                  <Space size={4} wrap>
                    <Tag variant="filled" color={model ? 'blue' : 'default'}>
                      {model ? model.display_name || model.name : t('默认对话模型')}
                    </Tag>
                    {col ? (
                      <Tag variant="filled" color="purple">
                        {col.name}
                      </Tag>
                    ) : null}
                    {row.bot_tools_enabled ? (
                      <Tag variant="filled" color="cyan">
                        {t('工具')}
                      </Tag>
                    ) : null}
                  </Space>
                )
              },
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
                  ariaLabel={t('更多操作：{{name}}', { name: row.name })}
                  actions={[
                    { key: 'edit', label: t('编辑'), icon: <EditOutlined />, onClick: () => openEdit(row) },
                    { key: 'copy', label: t('复制埋码'), icon: <CopyOutlined />, onClick: () => copySnippet(row.snippet) },
                  ]}
                />
              ),
            },
          ]}
          expandable={{
            expandedRowRender: (row) => (
              <pre className="cell-mono" style={{ margin: 0, whiteSpace: 'pre-wrap', fontSize: 12 }}>{row.snippet}</pre>
            ),
          }}
          scroll={{ x: 960 }}
        />
      </ListPageShell>

      {(creating || editing) && (
        <Card
          className="list-main-card"
          variant="borderless"
          style={{ width: '100%', maxWidth: 'var(--shell-form-max-w, 960px)', marginInline: 'auto' }}
          title={creating ? t('新增站点（App Key 自动生成）') : t('编辑站点 #{{id}} ({{app_key}})', { id: editing!.id, app_key: editing!.app_key })}
          extra={<Button onClick={closeEditor}>{t('取消')}</Button>}
        >
          <Form form={form} layout="vertical" onFinish={() => void onSave()}>
            <Form.Item name="name" label={t('名称')} rules={[{ required: true }]}>
              <Input />
            </Form.Item>
            <Space wrap size="large" style={{ width: '100%' }}>
              <Form.Item name="default_skill_group_id" label={t('默认技能组')} style={{ minWidth: 240 }}>
                <Select
                  allowClear
                  placeholder={t('使用租户默认技能组')}
                  options={skillGroups.map((g) => ({ value: g.id, label: `${g.name} (${g.code})` }))}
                />
              </Form.Item>
              {editing ? (
                <Form.Item name="enabled" label={t('站点状态')} valuePropName="checked">
                  <FluidToggle size="md" ariaLabel={t('启用站点')} />
                </Form.Item>
              ) : null}
            </Space>
            <Form.Item name="welcome_text" label={t('欢迎语')}>
              <Input.TextArea rows={3} />
            </Form.Item>
            <Divider titlePlacement="left" plain>{t('悬浮组件外观与交互')}</Divider>
            <Space wrap size="large" style={{ width: '100%' }}>
              <Form.Item name="wc_primary_color" label={t('主题色')} style={{ width: 160 }}>
                <Input type="color" style={{ width: 72, height: 34, padding: 2 }} />
              </Form.Item>
              <Form.Item name="wc_position" label={t('悬浮位置')}>
                <Radio.Group
                  optionType="button"
                  options={[
                    { value: 'right', label: t('右下角') },
                    { value: 'left', label: t('左下角') },
                  ]}
                />
              </Form.Item>
              <Form.Item name="wc_launcher_text" label={t('气泡按钮文案')} style={{ width: 200 }}>
                <Input placeholder={t('例如：在线咨询')} maxLength={16} />
              </Form.Item>
              <Form.Item name="wc_pre_chat_enabled" label={t('会话前留资表单')} valuePropName="checked">
                <FluidToggle size="md" ariaLabel={t('会话前留资表单')} />
              </Form.Item>
            </Space>
            <Form.Item
              name="wc_quick_questions"
              label={t('访客快捷提问（输入后回车添加）')}
            >
              <Select mode="tags" tokenSeparators={[',']} placeholder={t('如：如何申请试用？ / 价格方案是什么？')} />
            </Form.Item>
            <Divider titlePlacement="left" plain>{t('机器人与来源配置')}</Divider>
            <Space wrap size="large" style={{ width: '100%' }}>
              <Form.Item name="bot_enabled" label={t('启用机器人预答')} valuePropName="checked">
                <FluidToggle size="md" ariaLabel={t('启用机器人预答')} />
              </Form.Item>
              <Form.Item
                name="bot_kb_enabled"
                label={t('知识库预答')}
                valuePropName="checked"
              >
                <FluidToggle size="md" ariaLabel={t('知识库预答')} />
              </Form.Item>
              <Form.Item
                name="bot_tools_enabled"
                label={t('只读工具调用')}
                valuePropName="checked"
                tooltip={t('允许机器人在回答时按需调用知识库检索、当前时间、计算器等只读工具')}
              >
                <FluidToggle size="md" ariaLabel={t('只读工具调用')} />
              </Form.Item>
            </Space>
            <Space wrap size="large" style={{ width: '100%' }}>
              <Form.Item
                name="bot_model_id"
                label={t('绑定 AI 模型')}
                style={{ minWidth: 260 }}
                extra={t('留空则自动使用租户默认启用的对话模型（支持视觉与流式输出）')}
              >
                <Select
                  allowClear
                  placeholder={t('自动选择租户默认对话模型')}
                  options={aiModels.map((m) => ({
                    value: m.id,
                    label: `${m.display_name || m.name} (${m.provider})`,
                  }))}
                />
              </Form.Item>
              <Form.Item
                name="kb_collection_id"
                label={t('限定知识集')}
                style={{ minWidth: 240 }}
                extra={t('留空则检索当前租户全部 AI 知识库文档')}
              >
                <Select
                  allowClear
                  placeholder={t('检索全部知识库')}
                  options={kbCollections.map((c) => ({
                    value: c.id,
                    label: c.name,
                  }))}
                />
              </Form.Item>
              <Form.Item
                name="auto_transfer_miss_count"
                label={t('连续未命中自动转人工')}
                extra={t('0 表示关闭；默认连续 3 次未命中自动转人工')}
              >
                <InputNumber min={0} max={20} style={{ width: 120 }} />
              </Form.Item>
            </Space>
            <Form.Item label={t('意图关键词路由规则（转人工时按意图直达技能组）')}>
              <Form.List name="intent_routing_rules">
                {(fields, { add, remove }) => (
                  <Space orientation="vertical" style={{ width: '100%' }} size={8}>
                    {fields.map(({ key, name, ...restField }) => (
                      <Space key={key} align="baseline" wrap style={{ width: '100%' }}>
                        <Form.Item
                          {...restField}
                          name={[name, 'keywords']}
                          style={{ marginBottom: 0, minWidth: 280 }}
                        >
                          <Input placeholder={t('关键词，逗号分隔，如：发票, 退款, 对账')} />
                        </Form.Item>
                        <Form.Item
                          {...restField}
                          name={[name, 'skill_group_id']}
                          style={{ marginBottom: 0, minWidth: 200 }}
                        >
                          <Select
                            placeholder={t('目标技能组')}
                            options={skillGroups.map((g) => ({ value: g.id, label: `${g.name} (${g.code})` }))}
                          />
                        </Form.Item>
                        <Button type="text" danger icon={<DeleteOutlined />} onClick={() => remove(name)} />
                      </Space>
                    ))}
                    <Button type="dashed" icon={<PlusOutlined />} onClick={() => add({ keywords: '', skill_group_id: undefined })}>
                      {t('新增意图路由规则')}
                    </Button>
                  </Space>
                )}
              </Form.List>
            </Form.Item>
            <Form.Item name="bot_system_prompt" label={t('机器人 System Prompt（可选）')} extra={t('留空则用服务默认提示词')}>
              <Input.TextArea rows={3} placeholder={t('你是企业在线客服助手…')} />
            </Form.Item>
            <Divider titlePlacement="left" plain>{t('SLA 预警、AI 质检与 HMAC 身份验签')}</Divider>
            <Space wrap size="large" style={{ width: '100%' }}>
              <Form.Item
                name="sla_queue_seconds"
                label={t('排队等待预警（秒）')}
                extra={t('排队超过该时长将在工作台与监控大盘标红')}
              >
                <InputNumber min={10} max={3600} style={{ width: 140 }} />
              </Form.Item>
              <Form.Item
                name="sla_reply_seconds"
                label={t('坐席首响/回复预警（秒）')}
                extra={t('访客发言后超过该时长未获回复触发预警')}
              >
                <InputNumber min={10} max={3600} style={{ width: 140 }} />
              </Form.Item>
              <Form.Item name="auto_qa_enabled" label={t('关闭会话自动 AI 质检')} valuePropName="checked">
                <FluidToggle size="md" ariaLabel={t('关闭会话自动 AI 质检')} />
              </Form.Item>
              <Form.Item
                name="hmac_secret_enabled"
                label={t('HMAC 访客身份验签')}
                valuePropName="checked"
                tooltip={t('开启后前端透传 external_user_id 必须附带服务端 HMAC-SHA256 签名')}
              >
                <FluidToggle size="md" ariaLabel={t('HMAC 访客身份验签')} />
              </Form.Item>
            </Space>
            {editing ? (
              <Form.Item
                label={t('站点签名密钥（AppSecret · 供服务端生成 HMAC-SHA256 签名）')}
                extra={t('签名公式：HMAC_SHA256(app_secret, app_key:external_user_id)')}
              >
                <Space wrap>
                  <Button
                    size="small"
                    loading={secretLoading}
                    onClick={async () => {
                      setSecretLoading(true)
                      try {
                        const res = await getSiteSecret(editing.id)
                        setRevealedSecret(res.app_secret)
                      } catch (e: unknown) {
                        message.error(e instanceof Error ? e.message : t('获取密钥失败'))
                      } finally {
                        setSecretLoading(false)
                      }
                    }}
                  >
                    {revealedSecret ? t('重新获取密钥') : t('查看 AppSecret')}
                  </Button>
                  {revealedSecret ? (
                    <>
                      <Typography.Text code>{revealedSecret}</Typography.Text>
                      <Button
                        size="small"
                        icon={<CopyOutlined />}
                        onClick={() => {
                          void copyToClipboard(revealedSecret).then((ok) =>
                            ok ? message.success(t('密钥已复制')) : message.error(t('复制失败')),
                          )
                        }}
                      >
                        {t('复制')}
                      </Button>
                    </>
                  ) : null}
                </Space>
              </Form.Item>
            ) : null}
            <Form.Item
              name="allowed_origins"
              label={t('允许来源（每行一个 Origin，如 https://www.example.com）')}
              extra={t('iframe 场景校验的是客户页 origin，不是网关域。')}
            >
              <Input.TextArea rows={5} placeholder={'http://localhost:8000\nhttps://www.example.com'} />
            </Form.Item>
            <Form.Item name="bh_enabled" label={t('启用营业时间')} valuePropName="checked"
              extra={t('非营业时间访客仍可留言，会自动收到下方提示语；支持跨夜时段（如 22:00-06:00）。')}>
              <FluidToggle size="md" ariaLabel={t('启用营业时间')} />
            </Form.Item>
            <Form.Item noStyle shouldUpdate={(prev, cur) => prev.bh_enabled !== cur.bh_enabled}>
              {({ getFieldValue }) =>
                getFieldValue('bh_enabled') ? (
                  <>
                    <Form.Item name="bh_days" label={t('工作日')}>
                      <Checkbox.Group options={DAY_OPTIONS.map((o) => ({ ...o, label: t(o.label) }))} />
                    </Form.Item>
                    <Form.Item name="bh_range" label={t('工作时段')}>
                      <TimePicker.RangePicker format="HH:mm" minuteStep={15} order={false} />
                    </Form.Item>
                    <Form.Item name="bh_off_text" label={t('非工作时间提示语')}>
                      <Input placeholder={t('当前为非工作时间，您可以留言，我们上班后会尽快回复。')} />
                    </Form.Item>
                  </>
                ) : null
              }
            </Form.Item>
            <Button type="primary" htmlType="submit">
              {t('保存')}
            </Button>
          </Form>
        </Card>
      )}
    </div>
  )
}
