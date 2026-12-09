import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Tabs, Card, Input, Button, Form, InputNumber, Select, Collapse, Skeleton, Tag, Space, Alert,
} from 'antd'
import { message } from '@/utils/feedback'
import './styles.css'
import {
  SaveOutlined, ReloadOutlined, SafetyOutlined, BellOutlined, CloudOutlined, SettingOutlined,
  RobotOutlined, EnvironmentOutlined, PhoneOutlined, MailOutlined,
} from '@ant-design/icons'
import GlassEmpty from '@/components/common/GlassEmpty'
import { FluidToggle, LiquidActionPill, type LiquidPillStatus } from '@/components/dinggao'
import type { SystemSetting } from '@/types'
import { getSettingList, upsertSetting, getTenantSettingList, upsertTenantSetting, deleteTenantSetting } from '@/api/system/setting'
import { formatDateTime } from '@/utils/format'
import { usePermission } from '@/hooks/usePermission'
import { useAppSelector } from '@/hooks/store'

// 后端按 setting_key 前缀过滤分组（LIKE 'group.%'）
const GROUPS = [
  { key: 'security', label: '安全设置', icon: <SafetyOutlined /> },
  { key: 'notification', label: '通知设置', icon: <BellOutlined /> },
  { key: 'ai', label: 'AI 服务', icon: <RobotOutlined /> },
  { key: 'weather', label: '天气服务', icon: <EnvironmentOutlined /> },
  { key: 'storage', label: '存储设置', icon: <CloudOutlined /> },
  { key: 'cc', label: '呼叫中心', icon: <PhoneOutlined /> },
  { key: 'general', label: '通用设置', icon: <SettingOutlined /> },
]

// 已知键即使 DB 里还没有行也渲染表单，保存即创建（upsert）
const GROUP_DEFAULT_KEYS: Record<string, string[]> = {
  security: ['security.policy'],
  ai: ['ai.provider'],
  weather: ['weather.provider'],
  cc: ['cc.tts', 'cc.asr'],
  notification: ['notification.smtp'],
}

interface FieldDef {
  key: string
  label: string
  type: 'number' | 'string' | 'boolean' | 'emails' | 'textarea' | 'password' | 'select'
  tooltip?: string
  min?: number
  options?: { label: string; value: string }[]
  placeholder?: string
}

// 已知设置键的字段结构（与 server/internal/pkg/runtimeconfig 消费的字段一一对应）
// 配置卡头部图标：按 setting_key 给每张配置卡一个品牌色图标
const SCHEMA_ICONS: Record<string, React.ReactNode> = {
  'ai.provider': <RobotOutlined />,
  'notification.email': <MailOutlined />,
  'weather.provider': <EnvironmentOutlined />,
}

const FIELD_SCHEMAS: Record<string, { title: string; fields: FieldDef[] }> = {
  'security.policy': {
    title: '安全策略',
    fields: [
      { key: 'password_max_age_days', label: '密码最长有效期（天）', type: 'number', min: 0, tooltip: '0 表示永不过期' },
      { key: 'password_history_count', label: '禁止重复使用的历史密码数', type: 'number', min: 0 },
      { key: 'login_limit_max_failures', label: '登录失败锁定阈值（次）', type: 'number', min: 1 },
      { key: 'login_limit_window_minutes', label: '失败统计窗口（分钟）', type: 'number', min: 1 },
      { key: 'login_limit_lock_minutes', label: '锁定时长（分钟）', type: 'number', min: 1 },
      { key: 'rate_limit_rps', label: '接口限流（请求/秒）', type: 'number', min: 1 },
    ],
  },
  'ai.provider': {
    title: 'AI 模型服务',
    fields: [
      {
        key: 'provider', label: '服务商', type: 'select',
        options: [
          { label: 'OpenAI 兼容（DeepSeek/Qwen/Ollama 等）', value: 'openai' },
          { label: 'Anthropic', value: 'anthropic' },
        ],
        tooltip: '留空沿用环境变量 AI_PROVIDER',
      },
      { key: 'base_url', label: '接口地址 Base URL', type: 'string', placeholder: '如 https://api.deepseek.com/v1，留空用官方地址或环境变量' },
      { key: 'api_key', label: 'API Key', type: 'password', tooltip: '留空沿用环境变量 AI_API_KEY；保存后热生效，无需重启' },
      { key: 'chat_model', label: '对话模型', type: 'string', placeholder: '如 deepseek-chat / gpt-4o-mini' },
      { key: 'embed_model', label: '向量模型', type: 'string', placeholder: '如 text-embedding-3-small，知识库检索用' },
    ],
  },
  'weather.provider': {
    title: '天气服务（仪表盘天气）',
    fields: [
      { key: 'amap_key', label: '高德 Web 服务 Key', type: 'password', tooltip: '高德开放平台申请「Web 服务」类型 Key，IP 定位与天气共用；保存后热生效' },
      { key: 'default_city', label: '默认城市 adcode', type: 'string', placeholder: '如 440300（深圳），内网/定位失败时使用', tooltip: '内网访问时浏览器 IP 无法定位，将回退到该城市' },
      { key: 'cache_minutes', label: '天气缓存（分钟）', type: 'number', min: 1, placeholder: '默认 30' },
    ],
  },
  'cc.tts': {
    title: '提示音 TTS（文字转语音）',
    fields: [
      { key: 'url', label: '接口地址 Base URL', type: 'string', placeholder: '如 https://api.openai.com（OpenAI 兼容 /v1/audio/speech）', tooltip: '留空沿用环境变量 CC_TTS_URL；配置后「提示音库」页可打字生成提示音，保存热生效' },
      { key: 'api_key', label: 'API Key', type: 'password', tooltip: '留空沿用环境变量 CC_TTS_KEY' },
      { key: 'model', label: '模型', type: 'string', placeholder: '如 tts-1' },
      { key: 'voice', label: '默认音色', type: 'string', placeholder: '如 alloy；生成时也可临时指定' },
    ],
  },
  'cc.asr': {
    title: '录音转写 ASR（质检）',
    fields: [
      { key: 'url', label: '接口地址 Base URL', type: 'string', placeholder: '如 https://api.openai.com（OpenAI 兼容 /v1/audio/transcriptions）', tooltip: '留空沿用环境变量 CC_ASR_URL；配置后话单页可一键转写质检，保存热生效' },
      { key: 'api_key', label: 'API Key', type: 'password', tooltip: '留空沿用环境变量 CC_ASR_KEY' },
      { key: 'model', label: '模型', type: 'string', placeholder: '如 whisper-1' },
    ],
  },
  'notification.smtp': {
    title: '邮件发信账号（SMTP，站内信之外的邮件通道）',
    fields: [
      { key: 'enabled', label: '启用邮件通道', type: 'boolean', tooltip: '关闭后通知中心的邮件渠道整体停发（发送日志记 skipped）' },
      { key: 'host', label: 'SMTP 服务器', type: 'string', placeholder: '如 smtp.exmail.qq.com，留空沿用环境变量 NOTIFY_SMTP_HOST' },
      { key: 'port', label: '端口', type: 'string', placeholder: '默认 587' },
      { key: 'user', label: '账号', type: 'string', placeholder: '如 noreply@example.com' },
      { key: 'password', label: '密码 / 授权码', type: 'password', tooltip: '留空沿用环境变量；保存后 30 秒内热生效，无需重启' },
      { key: 'from', label: '发件人', type: 'string', placeholder: '如 系统通知 <noreply@example.com>' },
    ],
  },
  'notification.email': {
    title: '邮件通知',
    fields: [
      { key: 'enabled', label: '启用邮件通知', type: 'boolean' },
      { key: 'smtp_host', label: 'SMTP 服务器', type: 'string' },
      { key: 'sender', label: '发件人地址', type: 'string' },
      { key: 'use_tls', label: '使用 TLS', type: 'boolean', tooltip: '与 STARTTLS 互斥，同时开启会导致整组配置失效' },
      { key: 'start_tls', label: '使用 STARTTLS', type: 'boolean' },
      { key: 'alert_receivers', label: '告警收件人', type: 'emails' },
      { key: 'subject_template', label: '邮件主题模板', type: 'string' },
      { key: 'body_template', label: '邮件正文模板', type: 'textarea' },
    ],
  },
}

function renderField(f: FieldDef, t: (key: string) => string) {
  switch (f.type) {
    case 'number':
      return <InputNumber min={f.min} style={{ width: '100%', maxWidth: 220 }} />
    case 'boolean':
      return <FluidToggle size="md" ariaLabel={t(f.label)} />
    case 'emails':
      return (
        <Select
          mode="tags"
          style={{ width: '100%', maxWidth: 520 }}
          placeholder={t('输入邮箱后回车，可添加多个')}
          tokenSeparators={[',', ' ']}
          open={false}
        />
      )
    case 'textarea':
      return <Input.TextArea rows={4} style={{ width: '100%', maxWidth: 520 }} />
    case 'password':
      return <Input.Password style={{ width: '100%', maxWidth: 520 }} placeholder={f.placeholder ? t(f.placeholder) : undefined} autoComplete="new-password" />
    case 'select':
      return <Select style={{ width: '100%', maxWidth: 520 }} options={f.options?.map((o) => ({ ...o, label: t(o.label) }))} allowClear placeholder={f.placeholder ? t(f.placeholder) : undefined} />
    default:
      return <Input style={{ width: '100%', maxWidth: 520 }} placeholder={f.placeholder ? t(f.placeholder) : undefined} />
  }
}

// 已知键 → 结构化表单；保存时与原 JSON 合并，schema 之外的字段（如 recipient_groups）原样保留。
// save 缺省写平台级 system_settings；传 upsertTenantSetting 即写租户覆盖。
function SchemaSettingCard({ setting, canUpdate, onSaved, save, onDelete }: {
  setting: SystemSetting
  canUpdate: boolean
  onSaved: () => void
  save?: (key: string, value: Record<string, unknown>) => Promise<unknown>
  onDelete?: (key: string) => Promise<void>
}) {
  const { t } = useTranslation()
  const schema = FIELD_SCHEMAS[setting.setting_key]
  const [form] = Form.useForm()
  const [saving, setSaving] = useState(false)
  const [saveDone, setSaveDone] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const saveResetTimerRef = useRef<number | null>(null)
  const doSave = save ?? upsertSetting

  useEffect(() => () => {
    if (saveResetTimerRef.current !== null) {
      window.clearTimeout(saveResetTimerRef.current)
    }
  }, [])

  // 只在首次挂载、切换卡、占位记录首次收到真实数据，或未修改表单收到更新时同步表单，
  // 避免组内另一张卡保存刷新后静默丢弃当前卡未保存的编辑。
  const lastSyncedRef = useRef<{ key: string; hasSavedData: boolean; updatedAt: string } | null>(null)
  useEffect(() => {
    const updatedAt = setting.updated_at ?? ''
    const hasSavedData = Boolean(updatedAt) || Object.keys(setting.value_json ?? {}).length > 0
    const prev = lastSyncedRef.current
    const keyChanged = !prev || prev.key !== setting.setting_key
    const placeholderHydrated = Boolean(prev && !prev.hasSavedData && hasSavedData)
    const serverUpdatedClean = Boolean(
      prev &&
      prev.updatedAt !== updatedAt &&
      !form.isFieldsTouched(),
    )
    if (!keyChanged && !placeholderHydrated && !serverUpdatedClean) return
    lastSyncedRef.current = {
      key: setting.setting_key,
      hasSavedData,
      updatedAt,
    }
    if (keyChanged || !hasSavedData) {
      form.resetFields()
    }
    form.setFieldsValue(setting.value_json ?? {})
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [setting])

  const handleSave = async () => {
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    // Select allowClear 清空后是 undefined，JSON 序列化会丢字段导致旧值残留，统一写空串
    const normalized = Object.fromEntries(
      Object.entries(values).map(([k, v]) => [k, v === undefined || v === null ? '' : v]),
    )
    setSaving(true)
    setSaveDone(false)
    try {
      await doSave(setting.setting_key, { ...(setting.value_json ?? {}), ...normalized })
      message.success(t('保存成功'))
      setSaveDone(true)
      if (saveResetTimerRef.current !== null) window.clearTimeout(saveResetTimerRef.current)
      saveResetTimerRef.current = window.setTimeout(() => setSaveDone(false), 1800)
      onSaved()
    } catch {
      message.error(t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async () => {
    if (!onDelete) return
    setDeleting(true)
    try {
      await onDelete(setting.setting_key)
      form.resetFields()
      message.success(t('已删除覆盖，回落到平台默认'))
      onSaved()
    } catch {
      message.error(t('删除覆盖失败'))
    } finally {
      setDeleting(false)
    }
  }

  const extraKeys = Object.keys(setting.value_json ?? {}).filter(
    (k) => !schema.fields.some((f) => f.key === k),
  )

  return (
    <Card
      className="setting-config-card"
      title={
        <span className="setting-card-title">
          {SCHEMA_ICONS[setting.setting_key] && (
            <span className="setting-card-icon">{SCHEMA_ICONS[setting.setting_key]}</span>
          )}
          <span>{t(schema.title)}</span>
          <Tag variant="filled" className="cell-mono setting-card-key">{setting.setting_key}</Tag>
        </span>
      }
      extra={
        <span className="card-extra-note">
          {setting.updated_at ? t('更新于 {{time}}', { time: formatDateTime(setting.updated_at) }) : t('尚未保存，使用环境变量默认值')}
        </span>
      }
    >
      <Form
        form={form}
        labelCol={{ xs: { span: 24 }, sm: { span: 6 } }}
        wrapperCol={{ xs: { span: 24 }, sm: { span: 18 } }}
        style={{ maxWidth: 820 }}
      >
        {schema.fields.map((f) => (
          <Form.Item
            key={f.key}
            name={f.key}
            label={t(f.label)}
            tooltip={f.tooltip ? t(f.tooltip) : undefined}
            valuePropName={f.type === 'boolean' ? 'checked' : 'value'}
          >
            {renderField(f, t)}
          </Form.Item>
        ))}
        {extraKeys.length > 0 && (
          <Form.Item label={t('其他字段')} tooltip={t('结构化表单未覆盖的字段，保存时原样保留')}>
            <span className="cell-mono card-extra-note">
              {extraKeys.join('、')}
            </span>
          </Form.Item>
        )}
        {canUpdate && (
          <Form.Item
            className="setting-save-item"
            wrapperCol={{ xs: { span: 24 }, sm: { offset: 6, span: 18 } }}
            style={{ marginBottom: 0 }}
          >
            <Space size={12} wrap>
              <LiquidActionPill
                label={t('保存')}
                successLabel={t('保存成功')}
                status={(saving ? 'loading' : saveDone ? 'success' : 'idle') as LiquidPillStatus}
                onClick={() => void handleSave()}
              />
              {onDelete ? (
                <Button danger icon={<ReloadOutlined />} onClick={handleDelete} loading={deleting}>
                  {t('删除覆盖（回落平台默认）')}
                </Button>
              ) : null}
            </Space>
          </Form.Item>
        )}
      </Form>
    </Card>
  )
}

// 未知键回退为 JSON 编辑器
function JsonSettingCard({ setting, canUpdate, onSaved }: {
  setting: SystemSetting
  canUpdate: boolean
  onSaved: () => void
}) {
  const { t } = useTranslation()
  const [prevSetting, setPrevSetting] = useState(setting)
  const [raw, setRaw] = useState(() => JSON.stringify(setting.value_json ?? {}, null, 2))
  const [saving, setSaving] = useState(false)

  if (prevSetting !== setting) {
    setPrevSetting(setting)
    setRaw(JSON.stringify(setting.value_json ?? {}, null, 2))
  }

  const handleSave = async () => {
    let parsed: Record<string, unknown>
    try {
      parsed = JSON.parse(raw)
    } catch {
      message.error(t('JSON 格式错误，请检查输入'))
      return
    }
    setSaving(true)
    try {
      await upsertSetting(setting.setting_key, parsed)
      message.success(t('保存成功'))
      onSaved()
    } catch {
      message.error(t('保存失败'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card
      className="setting-config-card"
      title={<Tag variant="filled" className="cell-mono setting-card-key">{setting.setting_key}</Tag>}
      extra={
        <span className="card-extra-note">
          {t('更新于 {{time}}', { time: formatDateTime(setting.updated_at) })}
        </span>
      }
    >
      <Input.TextArea
        rows={6}
        value={raw}
        onChange={(e) => setRaw(e.target.value)}
        className="cell-mono"
        style={{ fontSize: 12 }}
        readOnly={!canUpdate}
      />
      {canUpdate && (
        <Button
          type="primary"
          icon={<SaveOutlined />}
          onClick={handleSave}
          loading={saving}
          style={{ marginTop: 12 }}
        >
          {t('保存')}
        </Button>
      )}
    </Card>
  )
}

function SettingGroupPanel({ group, refreshKey }: { group: string; refreshKey: number }) {
  const { t } = useTranslation()
  const [list, setList] = useState<SystemSetting[]>([])
  const [loading, setLoading] = useState(true)
  const [loadedGroup, setLoadedGroup] = useState<string | null>(null)
  const { hasPerm } = usePermission()
  const canUpdate = hasPerm('system:setting:update')

  const fetchSettings = async (targetGroup = group) => {
    setLoading(true)
    try {
      const res = await getSettingList(targetGroup)
      setList(res ?? [])
    } catch {
      message.error(t('加载设置失败'))
    } finally {
      setLoading(false)
      setLoadedGroup(targetGroup)
    }
  }

  // refreshKey 由 Tabs 栏上的刷新按钮驱动(按钮放 tabBarExtraContent,
  // 不再在面板内占一整行高度)
  useEffect(() => {
    let cancelled = false
    setLoading(true)
    getSettingList(group)
      .then((res) => {
        if (!cancelled) setList(res ?? [])
      })
      .catch(() => {
        if (!cancelled) message.error(t('加载设置失败'))
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false)
          setLoadedGroup(group)
        }
      })
    return () => {
      cancelled = true
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [group, refreshKey])

  const initialLoading = loadedGroup !== group

  // DB 里还没有行的已知键补一张空表单卡片，保存即创建；首次加载完成前不挂载空占位卡
  const missingDefaults = initialLoading
    ? []
    : (GROUP_DEFAULT_KEYS[group] ?? [])
      .filter((key) => !list.some((s) => s.setting_key === key))
      .map((key): SystemSetting => ({ setting_key: key, value_json: {}, updated_at: '' }))
  const merged = initialLoading ? [] : [...list, ...missingDefaults]

  const known = merged.filter((s) => FIELD_SCHEMAS[s.setting_key])
  const unknown = merged.filter((s) => !FIELD_SCHEMAS[s.setting_key])

  return (
    <div className="page-list setting-group-panel">
      {(initialLoading || (loading && merged.length === 0)) && (
        <Card variant="borderless">
          <Skeleton active paragraph={{ rows: 4 }} />
        </Card>
      )}

      {!initialLoading && merged.length === 0 && !loading && (
        <Card variant="borderless">
          <GlassEmpty text="该分组暂无设置项" compact />
        </Card>
      )}

      {known.map((s) => (
        <SchemaSettingCard key={s.setting_key} setting={s} canUpdate={canUpdate} onSaved={() => void fetchSettings()} />
      ))}

      {unknown.length > 0 && (
        <Collapse
          ghost
          items={[
            {
              key: 'raw',
              label: t('其他设置项（JSON 编辑，{{n}} 个）', { n: unknown.length }),
              children: (
                <div className="page-list">
                  {unknown.map((s) => (
                    <JsonSettingCard key={s.setting_key} setting={s} canUpdate={canUpdate} onSaved={() => void fetchSettings()} />
                  ))}
                </div>
              ),
            },
          ]}
        />
      )}
    </div>
  )
}

// 租户级配置覆盖：租户管理员配自己的 AI/邮件/天气（平台默认兜底）。
const TENANT_KEYS = ['ai.provider', 'notification.email', 'weather.provider']

function TenantSettingPanel() {
  const { t } = useTranslation()
  const [list, setList] = useState<SystemSetting[]>([])
  const [loading, setLoading] = useState(true)
  const [loaded, setLoaded] = useState(false)
  const { hasPerm } = usePermission()
  const canUpdate = hasPerm('system:setting:update')

  const fetchSettings = async () => {
    setLoading(true)
    try {
      setList(await getTenantSettingList())
    } catch {
      message.error(t('加载租户设置失败'))
    } finally {
      setLoading(false)
      setLoaded(true)
    }
  }

  useEffect(() => {
    fetchSettings()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const byKey = new Map(list.map((s) => [s.setting_key, s]))
  const cards: SystemSetting[] = loaded
    ? TENANT_KEYS.map((key) => byKey.get(key) ?? { setting_key: key, value_json: {}, updated_at: '' })
    : []

  return (
    <div className="page-list">
      <Alert
        type="info"
        showIcon
        title={t('租户级配置')}
        description={t('配置本租户的 AI / 邮件 / 天气覆盖；未覆盖的键自动使用平台默认值。保存后热生效。')}
      />
      {!loaded || (loading && cards.length === 0) ? (
        <Card variant="borderless">
          <Skeleton active paragraph={{ rows: 4 }} />
        </Card>
      ) : (
        cards.map((s) => (
          <SchemaSettingCard
            key={s.setting_key}
            setting={s}
            canUpdate={canUpdate}
            onSaved={fetchSettings}
            save={upsertTenantSetting}
            onDelete={byKey.has(s.setting_key) ? deleteTenantSetting : undefined}
          />
        ))
      )}
    </div>
  )
}

export default function SettingPage() {
  const { t } = useTranslation()
  // 自增 key 让当前分组面板重新拉取
  const [refreshKey, setRefreshKey] = useState(0)
  // 非平台管理员只能看到租户级配置；平台管理员看全量全局设置
  const isPlatformAdmin = useAppSelector((s) => s.auth.userInfo?.is_platform_admin) ?? false

  if (!isPlatformAdmin) {
    return (
      <div style={{ width: '100%', maxWidth: 'var(--shell-form-max-w, 960px)', marginInline: 'auto' }}>
        <TenantSettingPanel />
      </div>
    )
  }

  return (
    <div style={{ width: '100%', maxWidth: 'var(--shell-form-max-w, 960px)', marginInline: 'auto' }}>
      <Tabs
        className="page-tabs"
        defaultActiveKey={GROUPS[0].key}
        tabBarExtraContent={
          <Button size="small" icon={<ReloadOutlined />} onClick={() => setRefreshKey((k) => k + 1)}>
            {t('刷新')}
          </Button>
        }
        items={GROUPS.map((g) => ({
          key: g.key,
          label: t(g.label),
          icon: g.icon,
          children: <SettingGroupPanel group={g.key} refreshKey={refreshKey} />,
        }))}
      />
    </div>
  )
}
