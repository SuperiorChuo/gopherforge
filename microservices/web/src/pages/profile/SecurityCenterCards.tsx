import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Alert, Button, Card, Form, Input, InputNumber, Modal, Popconfirm, Space, Table, Tag, Typography,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  CopyOutlined, DeleteOutlined, GithubOutlined, KeyOutlined, LaptopOutlined,
  LinkOutlined, LogoutOutlined, PlusOutlined, ReloadOutlined, WechatOutlined,
} from '@ant-design/icons'
import {
  createPersonalAccessToken,
  getOAuthProviders,
  listMyActiveSessions,
  listOAuthBindings,
  listPersonalAccessTokens,
  revokeMySession,
  revokeOtherSessions,
  revokePersonalAccessToken,
  unbindOAuthProvider,
  type ActiveSessionItem,
  type OAuthBindingItem,
  type PersonalAccessToken,
} from '@/api/auth'
import GlassEmpty from '@/components/common/GlassEmpty'
import { copyToClipboard } from '@/utils/clipboard'
import { message } from '@/utils/feedback'
import { formatDateTime } from '@/utils/format'

export default function SecurityCenterCards() {
  const { t } = useTranslation()

  // ---- Personal Access Tokens ----
  const [tokens, setTokens] = useState<PersonalAccessToken[]>([])
  const [tokensLoading, setTokensLoading] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const [creating, setCreating] = useState(false)
  const [createdPlain, setCreatedPlain] = useState<string | null>(null)
  const [patForm] = Form.useForm()

  // ---- Active Sessions ----
  const [sessions, setSessions] = useState<ActiveSessionItem[]>([])
  const [sessionsLoading, setSessionsLoading] = useState(false)
  const [revokingOthers, setRevokingOthers] = useState(false)

  // ---- OAuth Bindings ----
  const [providers, setProviders] = useState<{ github: boolean; wechat: boolean }>({ github: false, wechat: false })
  const [bindings, setBindings] = useState<OAuthBindingItem[]>([])
  const [oauthLoading, setOauthLoading] = useState(false)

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

  useEffect(() => {
    void Promise.resolve().then(() => {
      void loadTokens()
      void loadSessions()
      void loadOAuth()
    })
  }, [loadTokens, loadSessions, loadOAuth])

  const handleCreatePAT = async () => {
    const vals = await patForm.validateFields().catch(() => null)
    if (!vals) return
    setCreating(true)
    try {
      const rawScopes = String(vals.scopes || '*')
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
      const res = await createPersonalAccessToken({
        name: String(vals.name).trim(),
        scopes: rawScopes.length > 0 ? rawScopes : ['*'],
        expires_in_days: Number(vals.expires_in_days || 0),
      })
      setCreatedPlain(res.plain_token)
      setCreateOpen(false)
      patForm.resetFields()
      message.success(t('访问令牌已创建，请立即复制保存'))
      void loadTokens()
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('创建失败'))
    } finally {
      setCreating(false)
    }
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
        </Form>
      </Modal>
    </>
  )
}
