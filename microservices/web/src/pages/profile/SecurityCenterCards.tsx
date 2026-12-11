import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert, Button, Card, Form, Input, InputNumber, Modal, Popconfirm, Space, Table, Tag, Typography,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  AppstoreOutlined, CopyOutlined, DeleteOutlined, EditOutlined, GithubOutlined, KeyOutlined, LaptopOutlined,
  LinkOutlined, LogoutOutlined, PlusOutlined, ReloadOutlined, SafetyCertificateOutlined, WarningOutlined, WechatOutlined,
} from '@ant-design/icons'
import {
  beginPasskeyRegister,
  createPersonalAccessToken,
  deletePasskey,
  finishPasskeyRegister,
  getOAuthProviders,
  getPasskeyStatus,
  isPrivilegedPATScopes,
  listMyActiveSessions,
  listMyPasskeys,
  listOAuthBindings,
  listPersonalAccessTokens,
  renamePasskey,
  revokeMySession,
  revokeOtherSessions,
  revokePersonalAccessToken,
  unbindOAuthProvider,
  type ActiveSessionItem,
  type OAuthBindingItem,
  type PasskeyItem,
  type PersonalAccessToken,
} from '@/api/auth'
import {
  listMyOAuth2Consents,
  revokeMyOAuth2Consent,
  type OAuth2UserConsent,
} from '@/api/auth/oauth2'
import StepUpModal from '@/components/auth/StepUpModal'
import GlassEmpty from '@/components/common/GlassEmpty'
import { copyToClipboard } from '@/utils/clipboard'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'
import { createPasskeyCredential, isSecureContextForWebAuthn, isWebAuthnSupported } from '@/utils/webauthn'

export default function SecurityCenterCards() {
  const { t } = useTranslation()

  // ---- Passkeys (WebAuthn) ----
  const [passkeys, setPasskeys] = useState<PasskeyItem[]>([])
  const [passkeyEnabled, setPasskeyEnabled] = useState(true)
  const [passkeysLoading, setPasskeysLoading] = useState(false)
  const [addPasskeyOpen, setAddPasskeyOpen] = useState(false)
  const [registeringPasskey, setRegisteringPasskey] = useState(false)
  const [passkeyForm] = Form.useForm()
  const [renameTarget, setRenameTarget] = useState<PasskeyItem | null>(null)
  const [renamingPasskey, setRenamingPasskey] = useState(false)
  const [renameForm] = Form.useForm()

  // ---- Personal Access Tokens ----
  const [tokens, setTokens] = useState<PersonalAccessToken[]>([])
  const [tokensLoading, setTokensLoading] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [creating, setCreating] = useState(false)
  const [createdPlain, setCreatedPlain] = useState<string | null>(null)
  const [patForm] = Form.useForm()
  const [pendingPrivilegedPAT, setPendingPrivilegedPAT] = useState<{
    name: string
    scopes: string[]
    expires_in_days: number
  } | null>(null)

  // ---- Active Sessions ----
  const [sessions, setSessions] = useState<ActiveSessionItem[]>([])
  const [sessionsLoading, setSessionsLoading] = useState(false)
  const [revokingOthers, setRevokingOthers] = useState(false)

  // ---- OAuth Bindings ----
  const [providers, setProviders] = useState<{ github: boolean; wechat: boolean }>({ github: false, wechat: false })
  const [bindings, setBindings] = useState<OAuthBindingItem[]>([])
  const [oauthLoading, setOauthLoading] = useState(false)

  // ---- Authorized Third-Party Apps (OAuth2 Consents) ----
  const [consents, setConsents] = useState<OAuth2UserConsent[]>([])
  const [consentsLoading, setConsentsLoading] = useState(false)

  const loadPasskeys = useCallback(async () => {
    setPasskeysLoading(true)
    try {
      const [statusRes, listRes] = await Promise.all([
        getPasskeyStatus().catch(() => ({ enabled: true })),
        listMyPasskeys().catch(() => ({ list: [] })),
      ])
      setPasskeyEnabled(statusRes?.enabled !== false)
      setPasskeys(listRes?.list ?? [])
    } finally {
      setPasskeysLoading(false)
    }
  }, [])

  const loadTokens = useCallback(async () => {
    setTokensLoading(true)
    try {
      const res = await listPersonalAccessTokens()
      setTokens(res?.list ?? [])
    } catch {
      setTokens([])
    } finally {
      setTokensLoading(false)
    }
  }, [])

  const loadSessions = useCallback(async () => {
    setSessionsLoading(true)
    try {
      const res = await listMyActiveSessions()
      setSessions(res?.list ?? [])
    } catch {
      setSessions([])
    } finally {
      setSessionsLoading(false)
    }
  }, [])

  const loadOAuth = useCallback(async () => {
    setOauthLoading(true)
    try {
      const [provRes, bindRes] = await Promise.all([
        getOAuthProviders().catch(() => ({ providers: { github: false, wechat: false } })),
        listOAuthBindings().catch(() => ({ list: [] })),
      ])
      setProviders(provRes?.providers ?? { github: false, wechat: false })
      setBindings(bindRes?.list ?? [])
    } finally {
      setOauthLoading(false)
    }
  }, [])

  const loadConsents = useCallback(async () => {
    setConsentsLoading(true)
    try {
      const res = await listMyOAuth2Consents()
      setConsents(res?.list ?? [])
    } catch {
      setConsents([])
    } finally {
      setConsentsLoading(false)
    }
  }, [])

  useEffect(() => {
    void Promise.resolve().then(() => {
      void loadPasskeys()
      void loadTokens()
      void loadSessions()
      void loadOAuth()
      void loadConsents()
    })
  }, [loadPasskeys, loadTokens, loadSessions, loadOAuth, loadConsents])

  const handleRegisterPasskey = async () => {
    const vals = await passkeyForm.validateFields().catch(() => null)
    if (!vals) return
    if (!isWebAuthnSupported() && import.meta.env.VITE_DEMO !== '1') {
      message.error(
        !isSecureContextForWebAuthn()
          ? t('通行密钥需要 HTTPS 或 localhost 安全上下文环境')
          : t('当前浏览器不支持 WebAuthn 通行密钥'),
      )
      return
    }
    setRegisteringPasskey(true)
    try {
      const begin = await beginPasskeyRegister()
      let credential: unknown
      if (import.meta.env.VITE_DEMO === '1' && begin.challenge_id.startsWith('demo-')) {
        credential = { id: `demo-passkey-${Date.now()}`, type: 'public-key' }
      } else {
        credential = await createPasskeyCredential(begin.options)
      }
      await finishPasskeyRegister({
        challenge_id: begin.challenge_id,
        name: String(vals.name || '').trim(),
        credential,
      })
      message.success(t('通行密钥添加成功'))
      setAddPasskeyOpen(false)
      passkeyForm.resetFields()
      void loadPasskeys()
    } catch (e: unknown) {
      if (e instanceof Error && (e.name === 'NotAllowedError' || e.message === 'WEBAUTHN_CANCELLED')) {
        message.warning(t('已取消通行密钥注册'))
      } else {
        message.error(e instanceof Error ? e.message : t('通行密钥注册失败'))
      }
    } finally {
      setRegisteringPasskey(false)
    }
  }

  const handleRenamePasskey = async () => {
    if (!renameTarget) return
    const vals = await renameForm.validateFields().catch(() => null)
    if (!vals) return
    setRenamingPasskey(true)
    try {
      await renamePasskey(renameTarget.id, String(vals.name).trim())
      message.success(t('通行密钥名称已更新'))
      setRenameTarget(null)
      void loadPasskeys()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('重命名失败'))
    } finally {
      setRenamingPasskey(false)
    }
  }

  const handleDeletePasskey = async (id: number) => {
    try {
      await deletePasskey(id)
      message.success(t('通行密钥已移除'))
      void loadPasskeys()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('删除失败'))
    }
  }

  const submitCreatePAT = async (
    payload: { name: string; scopes: string[]; expires_in_days: number },
    stepUpToken?: string,
  ) => {
    setCreating(true)
    try {
      const res = await createPersonalAccessToken(payload, stepUpToken)
      setCreatedPlain(res.plain_token)
      setCreateOpen(false)
      setPendingPrivilegedPAT(null)
      patForm.resetFields()
      message.success(t('访问令牌已创建，请立即复制保存'))
      void loadTokens()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('创建失败'))
    } finally {
      setCreating(false)
    }
  }

  const handleCreatePAT = async () => {
    const vals = await patForm.validateFields().catch(() => null)
    if (!vals) return
    const rawScopes = String(vals.scopes || '*')
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
    const payload = {
      name: String(vals.name).trim(),
      scopes: rawScopes.length > 0 ? rawScopes : ['*'],
      expires_in_days: Number(vals.expires_in_days || 0),
    }
    if (isPrivilegedPATScopes(payload.scopes)) {
      setPendingPrivilegedPAT(payload)
      return
    }
    await submitCreatePAT(payload)
  }

  const handleRevokePAT = async (id: number) => {
    try {
      await revokePersonalAccessToken(id)
      message.success(t('令牌已吊销'))
      void loadTokens()
    } catch {
      message.error(t('吊销失败'))
    }
  }

  const handleRevokeSession = async (tokenId: string) => {
    try {
      await revokeMySession(tokenId)
      message.success(t('已强制下线该设备'))
      void loadSessions()
    } catch {
      message.error(t('操作失败'))
    }
  }

  const handleRevokeOthers = async () => {
    setRevokingOthers(true)
    try {
      await revokeOtherSessions()
      message.success(t('已踢出除当前设备外的所有其他登录会话'))
      void loadSessions()
    } catch {
      message.error(t('操作失败'))
    } finally {
      setRevokingOthers(false)
    }
  }

  const handleUnbindOAuth = async (provider: string) => {
    try {
      await unbindOAuthProvider(provider)
      message.success(t('已解绑 {{provider}}', { provider }))
      void loadOAuth()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('解绑失败'))
    }
  }

  const handleRevokeConsent = async (clientId: string) => {
    try {
      await revokeMyOAuth2Consent(clientId)
      message.success(t('已撤销应用授权并吊销其令牌'))
      void loadConsents()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('撤销授权失败'))
    }
  }

  const hasCloneWarning = passkeys.some((p) => p.clone_warning)

  const passkeyColumns: ColumnsType<PasskeyItem> = [
    {
      title: t('密钥名称'),
      dataIndex: 'name',
      width: 210,
      render: (name: string, row) => (
        <Space size={6} wrap>
          <Typography.Text strong>{name || t('未命名通行密钥')}</Typography.Text>
          {row.clone_warning && (
            <Tag color="red" icon={<WarningOutlined />}>
              {t('疑似克隆风险')}
            </Tag>
          )}
        </Space>
      ),
    },
    {
      title: t('类型 / 同步'),
      width: 200,
      render: (_, row) => (
        <Space size={4} wrap>
          {row.backup_state ? (
            <Tag color="green" variant="filled">{t('已云端同步')}</Tag>
          ) : row.backup_eligible ? (
            <Tag color="blue" variant="filled">{t('可同步')}</Tag>
          ) : (
            <Tag variant="filled">{t('硬件绑定')}</Tag>
          )}
          {(row.transports ?? []).map((tr) => (
            <Tag key={tr}>{tr}</Tag>
          ))}
        </Space>
      ),
    },
    {
      title: t('最近使用'),
      dataIndex: 'last_used_at',
      width: 165,
      render: (v: string | null | undefined) => (v ? formatDateTime(v) : t('尚未使用')),
    },
    {
      title: t('添加时间'),
      dataIndex: 'created_at',
      width: 165,
      render: formatDateTime,
    },
    {
      title: t('操作'),
      width: 130,
      render: (_, row) => (
        <Space size={4}>
          <Button
            type="link"
            size="small"
            icon={<EditOutlined />}
            onClick={() => {
              setRenameTarget(row)
              renameForm.setFieldsValue({ name: row.name })
            }}
          >
            {t('重命名')}
          </Button>
          <Popconfirm
            title={t('确认删除该通行密钥？删除后将无法使用该设备进行无密码或二次验证。')}
            onConfirm={() => void handleDeletePasskey(row.id)}
          >
            <Button type="link" size="small" danger icon={<DeleteOutlined />}>
              {t('删除')}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  const consentColumns: ColumnsType<OAuth2UserConsent> = [
    {
      title: t('应用名称'),
      width: 220,
      render: (_, row) => (
        <Space orientation="vertical" size={0}>
          <Typography.Text strong>{row.client_name || row.client_id}</Typography.Text>
          <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
            {row.client_id}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: t('已授权限 (Scopes)'),
      dataIndex: 'scopes',
      width: 200,
      render: (scopes: string[]) => (
        <Space size={4} wrap>
          {(scopes ?? []).map((sc) => (
            <Tag key={sc} color="blue" variant="filled">{sc}</Tag>
          ))}
        </Space>
      ),
    },
    { title: t('授权时间'), dataIndex: 'granted_at', width: 165, render: formatDateTime },
    {
      title: t('最近使用'),
      dataIndex: 'last_used_at',
      width: 165,
      render: (v: string | null | undefined) => (v ? formatDateTime(v) : t('未使用')),
    },
    {
      title: t('操作'),
      width: 110,
      render: (_, row) => (
        <Popconfirm
          title={t('确认撤销对 {{name}} 的授权？其所有访问令牌与刷新令牌将立即失效。', { name: row.client_name || row.client_id })}
          onConfirm={() => void handleRevokeConsent(row.client_id)}
        >
          <Button type="link" size="small" danger icon={<DeleteOutlined />}>
            {t('撤销授权')}
          </Button>
        </Popconfirm>
      ),
    },
  ]

  const patColumns: ColumnsType<PersonalAccessToken> = [
    { title: t('名称'), dataIndex: 'name', width: 160 },
    {
      title: t('令牌前缀'),
      dataIndex: 'token_prefix',
      width: 170,
      render: (v: string) => <Typography.Text code>{v}</Typography.Text>,
    },
    {
      title: t('权限范围'),
      dataIndex: 'scopes',
      width: 180,
      ellipsis: true,
      render: (v: string) => (v === '*' ? <Tag color="blue">{t('全部权限 (*)')}</Tag> : <Typography.Text code>{v}</Typography.Text>),
    },
    {
      title: t('状态'),
      width: 96,
      render: (_, row) => {
        if (row.revoked_at) return <Tag color="default">{t('已吊销')}</Tag>
        if (row.expires_at && Date.parse(row.expires_at) < Date.now()) return <Tag color="red">{t('已过期')}</Tag>
        return <Tag color="green">{t('生效中')}</Tag>
      },
    },
    {
      title: t('最近使用'),
      dataIndex: 'last_used_at',
      width: 180,
      render: (v: string | null | undefined, row) =>
        v ? `${formatDateTime(v)}${row.last_used_ip ? ` · ${row.last_used_ip}` : ''}` : t('未使用'),
    },
    {
      title: t('过期时间'),
      dataIndex: 'expires_at',
      width: 160,
      render: (v: string | null | undefined) => (v ? formatDateTime(v) : t('永不过期')),
    },
    {
      title: t('操作'),
      width: 90,
      render: (_, row) =>
        !row.revoked_at ? (
          <Popconfirm title={t('确认吊销该访问令牌？吊销后使用该令牌的脚本将立即失效。')} onConfirm={() => void handleRevokePAT(row.id)}>
            <Button type="link" size="small" danger icon={<DeleteOutlined />}>
              {t('吊销')}
            </Button>
          </Popconfirm>
        ) : null,
    },
  ]

  const sessionColumns: ColumnsType<ActiveSessionItem> = [
    {
      title: t('设备 / 浏览器'),
      width: 220,
      render: (_, row) => (
        <Space size={6} wrap>
          <span>{row.browser || t('未知浏览器')} · {row.os || t('未知系统')}</span>
          {row.is_current && <Tag color="blue">{t('当前设备')}</Tag>}
        </Space>
      ),
    },
    {
      title: 'IP',
      dataIndex: 'ip',
      width: 180,
      render: (v: string, row) => (
        <span className="cell-mono">
          {v || '—'}
          {row.location ? <span className="cell-muted" style={{ marginLeft: 6 }}>{row.location}</span> : null}
        </span>
      ),
    },
    { title: t('登录时间'), dataIndex: 'login_time', width: 170, render: formatDateTime },
    {
      title: t('操作'),
      width: 110,
      render: (_, row) =>
        row.is_current ? (
          <Typography.Text type="secondary">{t('当前会话')}</Typography.Text>
        ) : (
          <Popconfirm title={t('确认强制下线该设备？')} onConfirm={() => void handleRevokeSession(row.token_id)}>
            <Button type="link" size="small" danger icon={<LogoutOutlined />}>
              {t('踢出')}
            </Button>
          </Popconfirm>
        ),
    },
  ]

  const bindingByProvider = new Map(bindings.map((b) => [b.provider, b]))

  return (
    <>
      <Card
        className="card-clean"
        style={{ marginTop: 16 }}
        title={
          <Space>
            <SafetyCertificateOutlined />
            <span>{t('通行密钥 (Passkey / WebAuthn)')}</span>
          </Space>
        }
        extra={
          <Space>
            <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadPasskeys()} loading={passkeysLoading}>
              {t('刷新')}
            </Button>
            <Button
              type="primary"
              size="small"
              icon={<PlusOutlined />}
              disabled={!passkeyEnabled}
              onClick={() => {
                passkeyForm.resetFields()
                setAddPasskeyOpen(true)
              }}
            >
              {t('添加通行密钥')}
            </Button>
          </Space>
        }
      >
        {!passkeyEnabled && (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 14 }}
            title={t('管理员已关闭通行密钥功能')}
            description={t('当前无法添加新的通行密钥或使用通行密钥登录；已绑定的密钥会保留，仍可查看或删除，重新启用后自动恢复。')}
          />
        )}
        {hasCloneWarning && (
          <Alert
            type="error"
            showIcon
            style={{ marginBottom: 14 }}
            title={t('检测到通行密钥签名计数异常（疑似密钥被克隆）')}
            description={t('带有风险标记的密钥已被禁止继续登录，请立即删除该密钥并重新注册硬件安全密钥。')}
          />
        )}
        <Table
          rowKey="id"
          size="small"
          loading={passkeysLoading}
          columns={passkeyColumns}
          dataSource={passkeys}
          pagination={false}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: <GlassEmpty text={t('尚未添加通行密钥（支持 Touch ID / Face ID / Windows Hello / YubiKey 无密码登录与硬件 2FA）')} compact /> }}
        />
      </Card>

      <Card
        className="card-clean"
        style={{ marginTop: 16 }}
        title={
          <Space>
            <KeyOutlined />
            <span>{t('个人访问令牌 (PAT)')}</span>
          </Space>
        }
        extra={
          <Space>
            <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadTokens()} loading={tokensLoading}>
              {t('刷新')}
            </Button>
            <Button type="primary" size="small" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
              {t('生成新令牌')}
            </Button>
          </Space>
        }
      >
        {createdPlain && (
          <Alert
            type="success"
            showIcon
            closable
            onClose={() => setCreatedPlain(null)}
            style={{ marginBottom: 14 }}
            title={t('新令牌仅显示这一次，请立即复制保存：')}
            description={
              <Space wrap style={{ marginTop: 4 }}>
                <Typography.Text code style={{ fontSize: 13 }}>{createdPlain}</Typography.Text>
                <Button
                  size="small"
                  icon={<CopyOutlined />}
                  onClick={async () => {
                    if (await copyToClipboard(createdPlain)) message.success(t('已复制'))
                    else message.error(t('复制失败'))
                  }}
                >
                  {t('复制')}
                </Button>
              </Space>
            }
          />
        )}
        <Table
          rowKey="id"
          size="small"
          loading={tokensLoading}
          columns={patColumns}
          dataSource={tokens}
          pagination={false}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: <GlassEmpty text={t('暂未生成个人访问令牌（可用于 CLI / API 自动化调用）')} compact /> }}
        />
      </Card>

      <Card
        className="card-clean"
        style={{ marginTop: 16 }}
        title={
          <Space>
            <LaptopOutlined />
            <span>{t('活跃会话与登录设备')}</span>
          </Space>
        }
        extra={
          <Space>
            <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadSessions()} loading={sessionsLoading}>
              {t('刷新')}
            </Button>
            <Popconfirm title={t('确认踢出除当前设备外的所有活跃会话？')} onConfirm={() => void handleRevokeOthers()}>
              <Button size="small" danger icon={<LogoutOutlined />} loading={revokingOthers} disabled={sessions.length <= 1}>
                {t('一键踢出其他设备')}
              </Button>
            </Popconfirm>
          </Space>
        }
      >
        <Table
          rowKey="token_id"
          size="small"
          loading={sessionsLoading}
          columns={sessionColumns}
          dataSource={sessions}
          pagination={false}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: <GlassEmpty text={t('暂无其他活跃设备')} compact /> }}
        />
      </Card>

      <Card
        className="card-clean"
        style={{ marginTop: 16 }}
        title={
          <Space>
            <AppstoreOutlined />
            <span>{t('已授权第三方应用 (OAuth2)')}</span>
          </Space>
        }
        extra={
          <Button size="small" icon={<ReloadOutlined />} onClick={() => void loadConsents()} loading={consentsLoading}>
            {t('刷新')}
          </Button>
        }
      >
        <Table
          rowKey="client_id"
          size="small"
          loading={consentsLoading}
          columns={consentColumns}
          dataSource={consents}
          pagination={false}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: <GlassEmpty text={t('暂未授权任何第三方 OAuth2 应用')} compact /> }}
        />
      </Card>

      <Card
        className="card-clean"
        style={{ marginTop: 16 }}
        loading={oauthLoading}
        title={
          <Space>
            <LinkOutlined />
            <span>{t('第三方账号绑定 (OAuth)')}</span>
          </Space>
        }
      >
        <Space orientation="vertical" style={{ width: '100%' }} size={12}>
          {(['github', 'wechat'] as const).map((provider) => {
            const bound = bindingByProvider.get(provider)
            const enabled = providers[provider]
            const label = provider === 'github' ? 'GitHub' : t('微信')
            const icon = provider === 'github' ? <GithubOutlined /> : <WechatOutlined style={{ color: '#07c160' }} />
            return (
              <div
                key={provider}
                style={{
                  display: 'flex',
                  justifyContent: 'space-between',
                  alignItems: 'center',
                  padding: '10px 14px',
                  borderRadius: 8,
                  border: '1px solid var(--ant-color-border-secondary)',
                }}
              >
                <Space>
                  {icon}
                  <Typography.Text strong>{label}</Typography.Text>
                  {bound ? (
                    <Tag color="green">{t('已绑定')} ({bound.provider_user_id})</Tag>
                  ) : enabled ? (
                    <Tag>{t('未绑定')}</Tag>
                  ) : (
                    <Tag color="default">{t('服务端未配置')}</Tag>
                  )}
                </Space>
                <div>
                  {bound ? (
                    <Popconfirm title={t('确认解绑 {{name}} 账号？', { name: label })} onConfirm={() => void handleUnbindOAuth(provider)}>
                      <Button size="small" danger>
                        {t('解除绑定')}
                      </Button>
                    </Popconfirm>
                  ) : (
                    <Button
                      size="small"
                      disabled={!enabled}
                      onClick={() => {
                        window.location.href = `/api/v1/oauth/${provider}/login`
                      }}
                    >
                      {t('前往绑定')}
                    </Button>
                  )}
                </div>
              </div>
            )
          })}
        </Space>
      </Card>

      <Modal
        title={t('生成个人访问令牌 (gf_pat_*)')}
        open={createOpen}
        onOk={() => void handleCreatePAT()}
        onCancel={() => setCreateOpen(false)}
        confirmLoading={creating}
        destroyOnHidden
      >
        <Form form={patForm} layout="vertical" initialValues={{ scopes: '*', expires_in_days: 90 }} style={{ marginTop: 12 }}>
          <Form.Item name="name" label={t('令牌名称')} rules={[{ required: true, message: t('请输入令牌名称') }]}>
            <Input maxLength={100} placeholder={t('例如：CI/CD 部署脚本、本机 CLI')} />
          </Form.Item>
          <Form.Item name="scopes" label={t('权限作用域（逗号分隔，* 表示继承当前用户全部权限）')}>
            <Input placeholder={t('* 或 ticket:read,ai:agent:run')} />
          </Form.Item>
          <Form.Item name="expires_in_days" label={t('有效天数（0 表示永不过期）')}>
            <InputNumber min={0} max={3650} style={{ width: '100%' }} />
          </Form.Item>
          <Alert
            type="info"
            showIcon
            title={t('创建包含 *、admin:*、system:*、auth:* 或写入/删除权限的高危令牌时，将触发二次身份确认 (Step-Up)。')}
          />
        </Form>
      </Modal>

      <Modal
        title={t('添加通行密钥 (Passkey)')}
        open={addPasskeyOpen}
        onOk={() => void handleRegisterPasskey()}
        onCancel={() => setAddPasskeyOpen(false)}
        confirmLoading={registeringPasskey}
        okText={t('开始注册')}
        destroyOnHidden
      >
        <Form form={passkeyForm} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item
            name="name"
            label={t('设备 / 密钥名称')}
            rules={[{ required: true, message: t('请为该通行密钥命名') }]}
          >
            <Input maxLength={128} placeholder={t('例如：MacBook Pro Touch ID、YubiKey 5C')} />
          </Form.Item>
          <Alert
            type="info"
            showIcon
            title={t('点击“开始注册”后，请按浏览器提示完成指纹、面容或安全密钥验证。注册后可用于无密码登录、硬件 2FA 及高敏操作一键确认。')}
          />
        </Form>
      </Modal>

      <Modal
        title={t('重命名通行密钥')}
        open={Boolean(renameTarget)}
        onOk={() => void handleRenamePasskey()}
        onCancel={() => setRenameTarget(null)}
        confirmLoading={renamingPasskey}
        destroyOnHidden
      >
        <Form form={renameForm} layout="vertical" style={{ marginTop: 12 }}>
          <Form.Item
            name="name"
            label={t('密钥名称')}
            rules={[{ required: true, message: t('请输入新名称') }]}
          >
            <Input maxLength={128} />
          </Form.Item>
        </Form>
      </Modal>

      <StepUpModal
        open={Boolean(pendingPrivilegedPAT)}
        scope="pat.create.privileged"
        actionLabel={t('创建高权限个人访问令牌 ({{name}})', { name: pendingPrivilegedPAT?.name ?? '' })}
        onCancel={() => setPendingPrivilegedPAT(null)}
        onSuccess={async (stepUpToken) => {
          if (!pendingPrivilegedPAT) return
          await submitCreatePAT(pendingPrivilegedPAT, stepUpToken)
        }}
      />
    </>
  )
}
