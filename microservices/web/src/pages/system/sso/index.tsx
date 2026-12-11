import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert,
  Button,
  Card,
  Checkbox,
  Col,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  CloudSyncOutlined,
  DeleteOutlined,
  EditOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons'
import {
  createAdminSSOProvider,
  deleteAdminSSOProvider,
  discoverOIDCProvider,
  listAdminSSOProviders,
  listSSOProviderPresets,
  updateAdminSSOProvider,
  type SSOProviderItem,
  type SSOProviderMutation,
  type SSOProviderPreset,
} from '@/api/auth'
import { getRoleList } from '@/api/system/role'
import StepUpModal from '@/components/auth/StepUpModal'
import TableToolbar from '@/components/common/TableToolbar'
import GlassEmpty from '@/components/common/GlassEmpty'
import StatusPill from '@/components/common/StatusPill'
import { FluidToggle } from '@/components/dinggao'
import { usePermission } from '@/hooks/usePermission'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'

const { Text } = Typography

const PROVIDER_TYPE_LABELS: Record<string, string> = {
  oidc: '通用 OIDC',
  wecom: '企业微信',
  feishu: '飞书',
  dingtalk: '钉钉',
  github: 'GitHub',
  google: 'Google',
  keycloak: 'Keycloak',
  okta: 'Okta',
}

interface RoleOption {
  id: number
  name: string
  code: string
}

export default function SSOProvidersPage() {
  const { t } = useTranslation()
  const { hasPerm } = usePermission()
  const [list, setList] = useState<SSOProviderItem[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
  const [params, setParams] = useState({ page: 1, page_size: 10, keyword: '' })
  const [presets, setPresets] = useState<SSOProviderPreset[]>([])
  const [roles, setRoles] = useState<RoleOption[]>([])

  const [modalOpen, setModalOpen] = useState(false)
  const [editRecord, setEditRecord] = useState<SSOProviderItem | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [discovering, setDiscovering] = useState(false)
  const [pendingStepUp, setPendingStepUp] = useState<
    | { kind: 'create'; payload: SSOProviderMutation }
    | { kind: 'update'; id: number; payload: SSOProviderMutation }
    | { kind: 'toggle'; row: SSOProviderItem; enabled: boolean }
    | { kind: 'delete'; row: SSOProviderItem }
    | null
  >(null)
  const [form] = Form.useForm()
  const jitEnabled = Form.useWatch('jit_enabled', form)

  const fetchList = useCallback(async () => {
    setLoading(true)
    try {
      const res = await listAdminSSOProviders(params)
      setList(res?.list ?? [])
      setTotal(res?.total ?? 0)
    } catch {
      message.error(t('获取 SSO 身份源列表失败'))
    } finally {
      setLoading(false)
    }
  }, [params, t])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void fetchList()
    })
    return () => {
      active = false
    }
  }, [fetchList])

  useEffect(() => {
    listSSOProviderPresets()
      .then((res) => setPresets(res?.list ?? []))
      .catch(() => undefined)
    getRoleList({ page: 1, page_size: 100 })
      .then((res) => setRoles((res?.list ?? []).map((r) => ({ id: r.id, name: r.name, code: r.code }))))
      .catch(() => undefined)
  }, [])

  const applyPreset = (providerType: string) => {
    const preset = presets.find((p) => p.provider_type === providerType)
    if (!preset) return
    form.setFieldsValue({
      provider_type: preset.provider_type,
      issuer_url: preset.issuer_url || form.getFieldValue('issuer_url') || '',
      auth_url: preset.auth_url || '',
      token_url: preset.token_url || '',
      userinfo_url: preset.userinfo_url || '',
      jwks_url: preset.jwks_url || '',
      scopes: preset.scopes || 'openid profile email',
      icon: preset.icon || '',
    })
  }

  const openCreate = () => {
    setEditRecord(null)
    form.resetFields()
    form.setFieldsValue({
      provider_type: 'oidc',
      enabled: true,
      scopes: 'openid profile email',
      jit_enabled: false,
      default_role_id: 0,
      role_mapping_text: '{}',
      sort_order: 0,
      clear_client_secret: false,
    })
    setModalOpen(true)
  }

  const openEdit = (row: SSOProviderItem) => {
    setEditRecord(row)
    form.setFieldsValue({
      slug: row.slug,
      name: row.name,
      provider_type: row.provider_type,
      enabled: row.enabled,
      issuer_url: row.issuer_url,
      auth_url: row.auth_url,
      token_url: row.token_url,
      userinfo_url: row.userinfo_url,
      jwks_url: row.jwks_url,
      client_id: row.client_id,
      client_secret: '',
      clear_client_secret: false,
      scopes: row.scopes,
      jit_enabled: row.jit_enabled,
      default_role_id: row.default_role_id || 0,
      role_mapping_text: JSON.stringify(row.role_mapping_json || {}, null, 2),
      icon: row.icon,
      sort_order: row.sort_order,
    })
    setModalOpen(true)
  }

  const handleDiscover = async () => {
    const issuerURL = String(form.getFieldValue('issuer_url') || '').trim()
    if (!issuerURL) {
      message.warning(t('请先填写 Issuer URL'))
      return
    }
    setDiscovering(true)
    try {
      const res = await discoverOIDCProvider(issuerURL)
      form.setFieldsValue({
        issuer_url: res.issuer_url || issuerURL,
        auth_url: res.auth_url,
        token_url: res.token_url,
        userinfo_url: res.userinfo_url,
        jwks_url: res.jwks_url,
        ...(res.scopes_supported?.length
          ? { scopes: res.scopes_supported.filter((s) => ['openid', 'profile', 'email', 'groups'].includes(s)).join(' ') || 'openid profile email' }
          : {}),
      })
      message.success(t('OIDC 端点自动发现成功'))
    } catch (err: unknown) {
      message.error(err instanceof Error ? err.message : t('OIDC 自动发现失败'))
    } finally {
      setDiscovering(false)
    }
  }

  const handleSave = async () => {
    const values = await form.validateFields()
    let roleMapping: Record<string, number> = {}
    const rawMapping = String(values.role_mapping_text || '').trim()
    if (rawMapping) {
      try {
        const parsed = JSON.parse(rawMapping) as Record<string, unknown>
        if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
          message.error(t('角色映射必须是 JSON 对象'))
          return
        }
        for (const [k, v] of Object.entries(parsed)) {
          const num = Number(v)
          if (!Number.isInteger(num) || num <= 0) {
            message.error(t('角色映射的值必须是正整数角色 ID'))
            return
          }
          roleMapping[k] = num
        }
      } catch {
        message.error(t('角色映射 JSON 格式无效'))
        return
      }
    }

    const payload: SSOProviderMutation = {
      slug: String(values.slug).trim().toLowerCase(),
      name: String(values.name).trim(),
      provider_type: values.provider_type,
      enabled: Boolean(values.enabled),
      issuer_url: String(values.issuer_url || '').trim(),
      auth_url: String(values.auth_url || '').trim(),
      token_url: String(values.token_url || '').trim(),
      userinfo_url: String(values.userinfo_url || '').trim(),
      jwks_url: String(values.jwks_url || '').trim(),
      client_id: String(values.client_id || '').trim(),
      client_secret: String(values.client_secret || '').trim() || undefined,
      clear_client_secret: Boolean(values.clear_client_secret),
      scopes: String(values.scopes || 'openid profile email').trim(),
      jit_enabled: Boolean(values.jit_enabled),
      default_role_id: Number(values.default_role_id || 0),
      role_mapping_json: roleMapping,
      icon: String(values.icon || '').trim(),
      sort_order: Number(values.sort_order || 0),
    }

    if (editRecord) {
      setPendingStepUp({ kind: 'update', id: editRecord.id, payload })
    } else {
      setPendingStepUp({ kind: 'create', payload })
    }
  }

  const handleToggleEnabled = (row: SSOProviderItem, enabled: boolean) => {
    setPendingStepUp({ kind: 'toggle', row, enabled })
  }

  const handleDelete = (row: SSOProviderItem) => {
    setPendingStepUp({ kind: 'delete', row })
  }

  const executeSSOMutationWithStepUp = async (stepUpToken: string) => {
    const pending = pendingStepUp
    if (!pending) return
    setSubmitting(true)
    try {
      if (pending.kind === 'create') {
        await createAdminSSOProvider(pending.payload, stepUpToken)
        message.success(t('创建成功'))
        setModalOpen(false)
      } else if (pending.kind === 'update') {
        await updateAdminSSOProvider(pending.id, pending.payload, stepUpToken)
        message.success(t('更新成功'))
        setModalOpen(false)
      } else if (pending.kind === 'toggle') {
        const { row, enabled } = pending
        await updateAdminSSOProvider(
          row.id,
          {
            slug: row.slug,
            name: row.name,
            provider_type: row.provider_type,
            enabled,
            issuer_url: row.issuer_url,
            auth_url: row.auth_url,
            token_url: row.token_url,
            userinfo_url: row.userinfo_url,
            jwks_url: row.jwks_url,
            client_id: row.client_id,
            scopes: row.scopes,
            jit_enabled: row.jit_enabled,
            default_role_id: row.default_role_id,
            role_mapping_json: row.role_mapping_json,
            icon: row.icon,
            sort_order: row.sort_order,
          },
          stepUpToken,
        )
        message.success(enabled ? t('已启用') : t('已禁用'))
      } else if (pending.kind === 'delete') {
        await deleteAdminSSOProvider(pending.row.id, stepUpToken)
        message.success(t('删除成功'))
      }
      setPendingStepUp(null)
      void fetchList()
    } catch (err: unknown) {
      message.error(err instanceof Error ? err.message : t('操作失败'))
    } finally {
      setSubmitting(false)
    }
  }

  const stepUpActionLabel = pendingStepUp
    ? pendingStepUp.kind === 'create'
      ? t('新增企业 SSO 身份源 ({{name}})', { name: pendingStepUp.payload.name })
      : pendingStepUp.kind === 'update'
        ? t('修改企业 SSO 身份源 ({{name}})', { name: pendingStepUp.payload.name })
        : pendingStepUp.kind === 'toggle'
          ? pendingStepUp.enabled
            ? t('启用企业 SSO 身份源 ({{name}})', { name: pendingStepUp.row.name })
            : t('禁用企业 SSO 身份源 ({{name}})', { name: pendingStepUp.row.name })
          : t('删除企业 SSO 身份源 ({{name}})', { name: pendingStepUp.row.name })
    : ''

  const callbackOrigin = typeof window !== 'undefined' ? window.location.origin : ''

  const columns: ColumnsType<SSOProviderItem> = [
    {
      title: t('身份源名称'),
      dataIndex: 'name',
      width: 180,
      render: (name: string, row) => (
        <Space orientation="vertical" size={0}>
          <Text strong>{name}</Text>
          <Text type="secondary" style={{ fontSize: 12 }} code>
            {row.slug}
          </Text>
        </Space>
      ),
    },
    {
      title: t('类型'),
      dataIndex: 'provider_type',
      width: 120,
      render: (v: string) => (
        <Tag color="blue" variant="filled">
          {t(PROVIDER_TYPE_LABELS[v] ?? v)}
        </Tag>
      ),
    },
    {
      title: 'Client ID',
      dataIndex: 'client_id',
      width: 200,
      ellipsis: true,
      render: (v: string, row) => (
        <Space size={6}>
          <Text code ellipsis style={{ maxWidth: 130 }}>{v}</Text>
          {row.has_client_secret && <Tag color="green" variant="filled">{t('密钥已加密')}</Tag>}
        </Space>
      ),
    },
    {
      title: t('JIT 自动建号'),
      dataIndex: 'jit_enabled',
      width: 120,
      render: (v: boolean) => (v ? <Tag color="purple" variant="filled">{t('已开启')}</Tag> : <Tag>{t('关闭')}</Tag>),
    },
    {
      title: t('状态'),
      dataIndex: 'enabled',
      width: 110,
      render: (enabled: boolean, row) =>
        hasPerm('system:sso-provider:update') ? (
          <FluidToggle checked={enabled} onChange={(v) => void handleToggleEnabled(row, v)} />
        ) : (
          <StatusPill tone={enabled ? 'success' : 'muted'} label={enabled ? '启用' : '禁用'} />
        ),
    },
    {
      title: t('更新时间'),
      dataIndex: 'updated_at',
      width: 165,
      render: formatDateTime,
    },
    {
      title: t('操作'),
      width: 150,
      fixed: 'right',
      render: (_, row) => (
        <Space size={4}>
          {hasPerm('system:sso-provider:update') && (
            <Button type="link" size="small" icon={<EditOutlined />} onClick={() => openEdit(row)}>
              {t('编辑')}
            </Button>
          )}
          {hasPerm('system:sso-provider:delete') && (
            <Popconfirm title={t('确认删除该 SSO 身份源？')} onConfirm={() => handleDelete(row)}>
              <Button type="link" size="small" danger icon={<DeleteOutlined />}>
                {t('删除')}
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ]

  return (
    <div className="page-container">
      <Card className="card-clean">
        <TableToolbar
          title={t('企业 SSO 身份源 (OIDC / OAuth2)')}
          extra={
            <Space wrap>
              <Input.Search
                allowClear
                placeholder={t('搜索名称 / 标识 / 类型')}
                style={{ width: 220 }}
                onSearch={(keyword) => setParams((p) => ({ ...p, page: 1, keyword }))}
              />
              <Button icon={<ReloadOutlined />} onClick={() => void fetchList()} loading={loading}>
                {t('刷新')}
              </Button>
              {hasPerm('system:sso-provider:create') && (
                <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                  {t('新增身份源')}
                </Button>
              )}
            </Space>
          }
        />

        <Alert
          type="info"
          showIcon
          icon={<SafetyCertificateOutlined />}
          style={{ marginBottom: 16 }}
          title={t('支持按租户配置外部 OIDC/OAuth2 身份源（企业微信、飞书、钉钉、GitHub、Google、Keycloak、Okta 等），客户端密钥使用 AES-GCM 静态加密存储。')}
          description={
            <span>
              {t('统一回调地址模板：')}
              <Text code copyable={{ text: `${callbackOrigin}/oauth/sso/callback` }}>
                {`${callbackOrigin}/oauth/sso/callback`}
              </Text>
            </span>
          }
        />

        <Table
          rowKey="id"
          loading={loading}
          columns={columns}
          dataSource={list}
          scroll={{ x: 'max-content' }}
          pagination={{
            current: params.page,
            pageSize: params.page_size,
            total,
            showSizeChanger: true,
            onChange: (page, page_size) => setParams((p) => ({ ...p, page, page_size })),
          }}
          locale={{ emptyText: <GlassEmpty text={t('暂未配置外部 SSO 身份源')} /> }}
        />
      </Card>

      <Modal
        open={modalOpen}
        width={720}
        title={editRecord ? t('编辑 SSO 身份源') : t('新增 SSO 身份源')}
        onOk={() => void handleSave()}
        onCancel={() => setModalOpen(false)}
        confirmLoading={submitting}
        destroyOnHidden
      >
        <Form form={form} layout="vertical" style={{ marginTop: 12 }}>
          {presets.length > 0 && !editRecord && (
            <Form.Item label={t('快速套用厂商模板')}>
              <Space wrap size={6}>
                {presets.map((p) => (
                  <Button key={p.provider_type} size="small" onClick={() => applyPreset(p.provider_type)}>
                    {t(PROVIDER_TYPE_LABELS[p.provider_type] ?? p.label)}
                  </Button>
                ))}
              </Space>
            </Form.Item>
          )}

          <Row gutter={12}>
            <Col span={8}>
              <Form.Item name="provider_type" label={t('厂商类型')} rules={[{ required: true }]}>
                <Select
                  onChange={(v) => {
                    if (!editRecord) applyPreset(v)
                  }}
                  options={Object.entries(PROVIDER_TYPE_LABELS).map(([value, label]) => ({
                    value,
                    label: t(label),
                  }))}
                />
              </Form.Item>
            </Col>
            <Col span={8}>
              <Form.Item
                name="slug"
                label={t('唯一标识 (Slug)')}
                rules={[
                  { required: true, message: t('请输入唯一标识') },
                  { pattern: /^[a-z0-9][a-z0-9_-]{1,47}$/, message: t('2-48 位小写字母、数字、连字符或下划线') },
                ]}
              >
                <Input placeholder="okta-corp" disabled={!!editRecord} />
              </Form.Item>
            </Col>
            <Col span={8}>
              <Form.Item name="name" label={t('显示名称')} rules={[{ required: true, message: t('请输入显示名称') }]}>
                <Input placeholder={t('例如：企业 Okta 登录')} maxLength={128} />
              </Form.Item>
            </Col>
          </Row>

          <Form.Item label={t('OIDC Issuer URL（可选，支持自动发现）')}>
            <Space.Compact style={{ width: '100%' }}>
              <Form.Item name="issuer_url" noStyle>
                <Input placeholder="https://idp.example.com/realms/main" />
              </Form.Item>
              <Button icon={<CloudSyncOutlined />} loading={discovering} onClick={() => void handleDiscover()}>
                {t('自动发现')}
              </Button>
            </Space.Compact>
          </Form.Item>

          <Row gutter={12}>
            <Col span={12}>
              <Form.Item name="auth_url" label={t('授权端点 (Auth URL)')} rules={[{ required: true, message: t('请输入授权端点') }]}>
                <Input placeholder="https://idp.example.com/oauth2/authorize" />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item name="token_url" label={t('令牌端点 (Token URL)')} rules={[{ required: true, message: t('请输入令牌端点') }]}>
                <Input placeholder="https://idp.example.com/oauth2/token" />
              </Form.Item>
            </Col>
          </Row>

          <Row gutter={12}>
            <Col span={12}>
              <Form.Item name="userinfo_url" label={t('用户信息端点 (Userinfo URL)')}>
                <Input placeholder="https://idp.example.com/oauth2/userinfo" />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item name="jwks_url" label={t('JWKS 端点（用于校验 ID Token 签名）')}>
                <Input placeholder="https://idp.example.com/.well-known/jwks.json" />
              </Form.Item>
            </Col>
          </Row>

          <Row gutter={12}>
            <Col span={12}>
              <Form.Item name="client_id" label="Client ID" rules={[{ required: true, message: t('请输入 Client ID') }]}>
                <Input placeholder="client-id" />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item
                name="client_secret"
                label={
                  editRecord?.has_client_secret
                    ? t('Client Secret（已加密保存，留空则保持不变）')
                    : 'Client Secret'
                }
              >
                <Input.Password
                  placeholder={editRecord?.has_client_secret ? t('留空保持原密钥不变') : t('请输入应用密钥')}
                  autoComplete="new-password"
                />
              </Form.Item>
              {editRecord?.has_client_secret && (
                <Form.Item name="clear_client_secret" valuePropName="checked" style={{ marginTop: -12, marginBottom: 8 }}>
                  <Checkbox>{t('清空已保存的密钥')}</Checkbox>
                </Form.Item>
              )}
            </Col>
          </Row>

          <Row gutter={12}>
            <Col span={12}>
              <Form.Item name="scopes" label={t('授权范围 (Scopes)')}>
                <Input placeholder="openid profile email" />
              </Form.Item>
            </Col>
            <Col span={6}>
              <Form.Item name="sort_order" label={t('排序权重')}>
                <InputNumber style={{ width: '100%' }} min={0} max={9999} />
              </Form.Item>
            </Col>
            <Col span={6}>
              <Form.Item name="enabled" label={t('启用状态')} valuePropName="checked">
                <FluidToggle />
              </Form.Item>
            </Col>
          </Row>

          <Row gutter={12}>
            <Col span={8}>
              <Form.Item name="jit_enabled" label={t('首次登录自动创建账号 (JIT)')} valuePropName="checked">
                <FluidToggle />
              </Form.Item>
            </Col>
            <Col span={16}>
              <Form.Item name="default_role_id" label={t('JIT 默认分配角色')}>
                <Select
                  allowClear
                  disabled={!jitEnabled}
                  placeholder={t('请选择默认角色')}
                  options={[
                    { value: 0, label: t('不分配默认角色') },
                    ...roles.map((r) => ({ value: r.id, label: `${r.name} (${r.code})` })),
                  ]}
                />
              </Form.Item>
            </Col>
          </Row>

          <Form.Item
            name="role_mapping_text"
            label={t('外部组/角色映射 JSON（键为 IdP groups/roles 值，值为本系统角色 ID）')}
          >
            <Input.TextArea rows={3} placeholder='{"platform-admins": 1, "devops": 2}' />
          </Form.Item>
        </Form>
      </Modal>

      <StepUpModal
        open={Boolean(pendingStepUp)}
        scope="sso.provider.manage"
        actionLabel={stepUpActionLabel}
        onCancel={() => setPendingStepUp(null)}
        onSuccess={executeSSOMutationWithStepUp}
      />
    </div>
  )
}
