import { type MouseEvent, useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Avatar, Button, Input, Space, Spin, Typography } from 'antd'
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  LaptopOutlined,
  MailOutlined,
  MoonOutlined,
  SafetyOutlined,
  SunOutlined,
  UserOutlined,
} from '@ant-design/icons'
import {
  GlassActionButton,
  GlassButton,
  GlassButtonGroup,
  GlassButtonGroupItem,
  GlassButtonGroupSeparator,
} from '@/components/liquid-glass'
import { useLocale } from '@/i18n/LocaleContext'
import { useThemeMode } from '@/theme/ThemeContext'
import { getToken } from '@/utils/request'
import { getOAuth2Device, postOAuth2DeviceDecision, type OAuth2DeviceView } from '@/api/auth/oauth2'

const SCOPE_META: Record<string, { title: string; desc: string; icon: React.ReactNode }> = {
  openid: { title: '身份标识 (OpenID)', desc: '验证你的唯一身份标识', icon: <SafetyOutlined /> },
  profile: { title: '基本资料', desc: '读取你的用户名、昵称与头像', icon: <UserOutlined /> },
  email: { title: '邮箱地址', desc: '读取你的邮箱地址', icon: <MailOutlined /> },
}

function formatUserCodeInput(raw: string): string {
  const cleaned = raw.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 8)
  if (cleaned.length > 4) {
    return `${cleaned.slice(0, 4)}-${cleaned.slice(4)}`
  }
  return cleaned
}

export default function OAuth2DevicePage() {
  const { t } = useTranslation()
  const { mode, toggle: toggleTheme } = useThemeMode()
  const { locale, setLocale } = useLocale()
  const initialCode = formatUserCodeInput(new URLSearchParams(window.location.search).get('user_code') ?? '')

  const onThemeClick = (event: MouseEvent<HTMLButtonElement>) => {
    if (event.clientX || event.clientY) {
      toggleTheme({ x: event.clientX, y: event.clientY })
      return
    }
    const rect = event.currentTarget.getBoundingClientRect()
    toggleTheme({ x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 })
  }

  const [codeInput, setCodeInput] = useState(initialCode)
  const [view, setView] = useState<OAuth2DeviceView | null>(null)
  const [loading, setLoading] = useState(Boolean(initialCode))
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [result, setResult] = useState<'approved' | 'denied' | null>(null)

  const inspect = useCallback(
    async (rawCode: string) => {
      const normalized = formatUserCodeInput(rawCode)
      if (!normalized || normalized.replace('-', '').length < 8) {
        setError(t('请输入完整的 8 位设备授权码（如 BCDF-GHJK）'))
        return
      }
      setLoading(true)
      setError(null)
      try {
        const res = await getOAuth2Device(normalized)
        setView(res)
      } catch (err: unknown) {
        setView(null)
        setError(err instanceof Error ? err.message : t('设备授权码无效或已过期'))
      } finally {
        setLoading(false)
      }
    },
    [t],
  )

  useEffect(() => {
    if (!getToken()) {
      const back = window.location.pathname + window.location.search
      window.location.replace(`/login?redirect=${encodeURIComponent(back)}`)
      return
    }
    if (!initialCode) return
    let active = true
    void Promise.resolve().then(() => {
      if (active) void inspect(initialCode)
    })
    return () => {
      active = false
    }
  }, [initialCode, inspect])

  const submitDecision = async (decision: 'approve' | 'deny') => {
    if (!view) return
    setSubmitting(true)
    setError(null)
    try {
      await postOAuth2DeviceDecision({ user_code: view.user_code, decision })
      setResult(decision === 'approve' ? 'approved' : 'denied')
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('操作失败，请重试'))
      throw err
    } finally {
      setSubmitting(false)
    }
  }

  const renderContent = () => {
    if (loading) {
      return (
        <div className="oauth-consent-loading">
          <Spin size="large" />
        </div>
      )
    }

    if (result === 'approved') {
      return (
        <div className="oauth-consent-app">
          <CheckCircleOutlined style={{ fontSize: 48, color: '#34d399', marginBottom: 12 }} />
          <h2 className="login-form-title">{t('设备已批准登录')}</h2>
          <p className="login-form-sub">{t('你现在可以关闭此页面并返回终端设备继续使用。')}</p>
        </div>
      )
    }

    if (result === 'denied') {
      return (
        <div className="oauth-consent-app">
          <CloseCircleOutlined style={{ fontSize: 48, color: '#f87171', marginBottom: 12 }} />
          <h2 className="login-form-title">{t('已拒绝设备授权')}</h2>
          <p className="login-form-sub">{t('该设备将无法访问你的账户权限。')}</p>
        </div>
      )
    }

    if (!view) {
      return (
        <div>
          <div className="oauth-consent-app">
            <Avatar size={52} icon={<LaptopOutlined />} style={{ background: 'rgba(99,102,241,.28)' }} />
            <h2 className="login-form-title" style={{ marginTop: 12 }}>{t('设备授权确认')}</h2>
            <p className="login-form-sub">{t('请输入终端或 CLI 设备上显示的 8 位确认码')}</p>
          </div>
          {error && <Alert type="error" showIcon title={error} style={{ marginBottom: 14 }} />}
          <Space orientation="vertical" style={{ width: '100%' }} size={14}>
            <Input
              size="large"
              value={codeInput}
              placeholder="BCDF-GHJK"
              maxLength={9}
              aria-label={t('设备授权码')}
              style={{ textAlign: 'center', letterSpacing: '0.18em', fontSize: 20, fontWeight: 600 }}
              onChange={(e) => setCodeInput(formatUserCodeInput(e.target.value))}
              onPressEnter={() => void inspect(codeInput)}
            />
            <GlassActionButton
              size="lg"
              material="tinted"
              className="bg-blue-600 text-white dark:bg-indigo-600"
              pendingLabel={t('查询中')}
              successLabel={t('已获取')}
              onAction={() => inspect(codeInput)}
            >
              {t('验证设备码')}
            </GlassActionButton>
          </Space>
        </div>
      )
    }

    const scopes = view.scopes?.length ? view.scopes : ['profile']
    return (
      <>
        <div className="oauth-consent-app">
          <Avatar
            size={56}
            src={view.logo || undefined}
            icon={<LaptopOutlined />}
            style={{ background: view.logo ? undefined : 'rgba(99,102,241,.28)' }}
          />
          <h2 className="login-form-title" style={{ marginTop: 12 }}>{view.client_name}</h2>
          <p className="login-form-sub">{t('请求通过设备码访问你的 GopherForge 账户')}</p>
          <Typography.Text code style={{ fontSize: 15, letterSpacing: '0.12em' }}>
            {view.user_code}
          </Typography.Text>
          {view.description && <p className="oauth-consent-desc">{view.description}</p>}
        </div>

        {error && <Alert type="error" showIcon title={error} style={{ marginBottom: 12 }} />}

        <ul className="oauth-consent-scopes">
          {scopes.map((s) => {
            const meta = SCOPE_META[s]
            return (
              <li key={s}>
                <span className="oauth-consent-scope-icon">{meta?.icon ?? <CheckCircleOutlined />}</span>
                <span>
                  <b>{meta?.title ? t(meta.title) : s}</b>
                  <em>{meta?.desc ? t(meta.desc) : t('授予 {{scope}} 权限', { scope: s })}</em>
                </span>
              </li>
            )
          })}
        </ul>

        <div className="oauth-consent-actions">
          <GlassButton
            size="lg"
            material="clear"
            disabled={submitting}
            onClick={() => void submitDecision('deny').catch(() => undefined)}
          >
            {t('拒绝')}
          </GlassButton>
          <GlassActionButton
            size="lg"
            material="tinted"
            className="bg-blue-600 text-white dark:bg-indigo-600"
            disabled={submitting}
            pendingLabel={t('授权中')}
            successLabel={t('已批准')}
            onAction={() => submitDecision('approve')}
          >
            {t('批准授权')}
          </GlassActionButton>
        </div>

        <div style={{ textAlign: 'center', marginTop: 10 }}>
          <Button
            type="link"
            size="small"
            onClick={() => {
              setView(null)
              setError(null)
            }}
          >
            {t('更换其他设备码')}
          </Button>
        </div>
      </>
    )
  }

  return (
    <div className="login-page">
      <div className="login-aurora login-aurora-1" data-glass-skip="" />
      <div className="login-aurora login-aurora-2" data-glass-skip="" />
      <div className="login-aurora login-aurora-3" data-glass-skip="" />
      <div className="login-grid" data-glass-skip="" />

      <div className="login-chrome-toggles">
        <GlassButtonGroup size="md" material="clear" aria-label={t('显示与语言')}>
          <GlassButtonGroupItem
            className="login-locale-toggle"
            title={t('切换语言')}
            aria-label={t('切换语言')}
            onClick={() => setLocale(locale === 'en' ? 'zh' : 'en')}
          >
            {locale === 'zh' ? 'EN' : '中文'}
          </GlassButtonGroupItem>
          <GlassButtonGroupSeparator />
          <GlassButtonGroupItem
            className="login-theme-toggle"
            title={mode === 'dark' ? t('切换亮色') : t('切换深色')}
            aria-label={mode === 'dark' ? t('切换亮色') : t('切换深色')}
            onClick={onThemeClick}
          >
            {mode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
          </GlassButtonGroupItem>
        </GlassButtonGroup>
      </div>

      <div className="oauth-consent-card login-liquid is-alive">
        <div className="oauth-consent-brand">
          <span className="login-logo-mark"><SafetyOutlined /></span>
          <span className="login-logo-name">GopherForge</span>
        </div>
        {renderContent()}
      </div>
    </div>
  )
}
