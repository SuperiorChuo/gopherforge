import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
  type KeyboardEvent,
  type RefObject,
} from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Form, Input, Button, Spin, Segmented } from 'antd'
import type { InputRef } from 'antd'
import { message } from '@/utils/feedback'
import {
  UserOutlined,
  LockOutlined,
  SafetyOutlined,
  ReloadOutlined,
  CloudOutlined,
  DownOutlined,
  UpOutlined,
  WarningOutlined,
  GithubOutlined,
  WechatOutlined,
  MailOutlined,
  MobileOutlined,
  SafetyCertificateOutlined,
  GlobalOutlined,
  SendOutlined,
  MessageOutlined,
  KeyOutlined,
} from '@ant-design/icons'
import { GlassActionButton } from '@/components/liquid-glass'
import { useAppDispatch } from '@/hooks/store'
import { applyLoginResult, fetchCurrentUser, fetchUserMenus, login } from '@/store/slices/authSlice'
import {
  beginPasskey2FA,
  beginPasskeyLogin,
  finishPasskey2FA,
  finishPasskeyLogin,
  getCaptcha,
  getPasskeyStatus,
  getSSOAuthorizeURL,
  listPublicSSOProviders,
  loginWithOTP,
  sendAuthOTP,
  type OTPChannel,
  type PublicSSOProvider,
} from '@/api/auth'
import { getPasskeyAssertion, isSecureContextForWebAuthn, isWebAuthnSupported } from '@/utils/webauthn'
import { setTokens } from '@/utils/request'
import { prefetchMainLayout } from '@/router'
import AuthShell from '@/components/auth/AuthShell'
import { MOBILE_BASE, isMobileAppPath } from '@/utils/mobile-path'

/**
 * 读取 ?redirect= 并做开放重定向防护：只接受站内绝对路径（单个前导斜杠，
 * 拒绝 //host、http(s):// 等外站跳转）。用于登录后回到来源页（如 OAuth2 授权页）。
 * 从 /m/login 进来时默认回移动控制台，避免管理员落到桌面骨架。
 */
function safeRedirectTarget(): string {
  const raw = new URLSearchParams(window.location.search).get('redirect')
  if (raw && /^\/(?!\/)/.test(raw)) {
    const base = import.meta.env.BASE_URL.replace(/\/+$/, '')
    if (base && (raw === base || raw.startsWith(base + '/'))) {
      return raw.slice(base.length) || '/'
    }
    return raw
  }
  return isMobileAppPath() ? MOBILE_BASE : '/dashboard'
}

function detectInitialTenantCode(): string | undefined {
  const params = new URLSearchParams(window.location.search)
  const q = params.get('tenant') || params.get('tenant_code')
  if (q) return q
  const host = window.location.hostname.toLowerCase()
  const parts = host.split('.')
  if (parts.length >= 2) {
    const label = parts[0]
    if (label && !['www', 'api', 'app', 'admin', 'localhost'].includes(label) && !/^\d+$/.test(label)) {
      return label
    }
  }
  return undefined
}

function ssoProviderIcon(provider: PublicSSOProvider) {
  switch (provider.provider_type) {
    case 'github':
      return <GithubOutlined />
    case 'wecom':
      return <WechatOutlined style={{ color: '#07c160' }} />
    case 'feishu':
      return <SendOutlined style={{ color: '#3370ff' }} />
    case 'dingtalk':
      return <MessageOutlined style={{ color: '#0089ff' }} />
    case 'google':
      return <GlobalOutlined />
    default:
      return <SafetyCertificateOutlined />
  }
}

export default function LoginPage() {
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const { t } = useTranslation()

  useEffect(() => {
    if (isMobileAppPath()) return
    return prefetchMainLayout()
  }, [])

  const [form] = Form.useForm()
  const [otpForm] = Form.useForm()
  const [totpForm] = Form.useForm()
  const [loginMode, setLoginMode] = useState<'password' | 'otp'>('password')
  const [otpChannel, setOtpChannel] = useState<OTPChannel>('email')
  const [otpCooldown, setOtpCooldown] = useState(0)
  const [otpSending, setOtpSending] = useState(false)

  const [error, setError] = useState<string | null>(null)
  const [errorNonce, setErrorNonce] = useState(0)
  const [totpStep, setTotpStep] = useState(false)
  const [useRecoveryCode, setUseRecoveryCode] = useState(false)
  const [challengeId, setChallengeId] = useState<string | null>(null)
  const [hasPasskey2FA, setHasPasskey2FA] = useState(false)
  const [passkeyEnabled, setPasskeyEnabled] = useState(false)
  const [passkeyLoading, setPasskeyLoading] = useState(false)

  const [initialFormValues] = useState<{ tenant_code: string } | undefined>(() => {
    const tenantCode = detectInitialTenantCode()
    return tenantCode ? { tenant_code: tenantCode } : undefined
  })
  const [tenantOpen, setTenantOpen] = useState(() => Boolean(initialFormValues))
  const [tenantCodeState, setTenantCodeState] = useState<string>(() => initialFormValues?.tenant_code ?? '')
  const [success, setSuccess] = useState(false)
  const [capsLock, setCapsLock] = useState(false)

  const [captchaImg, setCaptchaImg] = useState('')
  const [captchaId, setCaptchaId] = useState('')
  const [captchaLoading, setCaptchaLoading] = useState(false)
  const [captchaFlash, setCaptchaFlash] = useState(false)
  const [ssoProviders, setSsoProviders] = useState<PublicSSOProvider[]>([])
  const [ssoRedirecting, setSsoRedirecting] = useState<string | null>(null)

  useEffect(() => {
    if (otpCooldown <= 0) return
    const timer = window.setInterval(() => {
      setOtpCooldown((prev) => (prev <= 1 ? 0 : prev - 1))
    }, 1000)
    return () => window.clearInterval(timer)
  }, [otpCooldown])

  useEffect(() => {
    let alive = true
    const tenantParam = tenantCodeState.trim() || undefined
    void listPublicSSOProviders(tenantParam ? { tenant_code: tenantParam } : undefined)
      .then((res) => {
        if (alive) setSsoProviders(res?.list ?? [])
      })
      .catch(() => {
        if (alive) setSsoProviders([])
      })
    return () => {
      alive = false
    }
  }, [tenantCodeState])

  useEffect(() => {
    let alive = true
    getPasskeyStatus()
      .then((res) => {
        if (alive) setPasskeyEnabled(Boolean(res?.enabled))
      })
      .catch(() => {
        if (alive) setPasskeyEnabled(false)
      })
    return () => {
      alive = false
    }
  }, [])

  const usernameRef = useRef<InputRef>(null)
  const captchaRef = useRef<InputRef>(null)
  const totpRef = useRef<InputRef>(null)
  const totpSubmitting = useRef(false)
  const loginSubmitWrapRef = useRef<HTMLDivElement>(null)
  const clickedLoginSubmitRef = useRef(false)
  const otpSubmitWrapRef = useRef<HTMLDivElement>(null)
  const clickedOtpSubmitRef = useRef(false)
  const totpSubmitWrapRef = useRef<HTMLDivElement>(null)
  const clickedTotpSubmitRef = useRef(false)

  const showError = useCallback((msg: string) => {
    setError(msg)
    setErrorNonce((n) => n + 1)
  }, [])

  const onPasswordKey = (e: KeyboardEvent<HTMLInputElement>) => {
    setCapsLock(e.getModifierState?.('CapsLock') ?? false)
  }

  const finishWithSuccess = useCallback(() => {
    setSuccess(true)
    message.success(t('登录成功'))
    navigate(safeRedirectTarget(), { replace: true })
  }, [navigate, t])

  const refreshCaptcha = useCallback(async () => {
    setCaptchaLoading(true)
    setCaptchaFlash(true)
    try {
      const res = await getCaptcha()
      setCaptchaId(res.key)
      setCaptchaImg(res.image.startsWith('data:') ? res.image : `data:image/png;base64,${res.image}`)
      form.setFieldValue('captcha_code', '')
    } catch {
      showError(t('验证码加载失败，请点击刷新'))
    } finally {
      setCaptchaLoading(false)
      window.setTimeout(() => setCaptchaFlash(false), 450)
    }
  }, [form, showError, t])

  useEffect(() => {
    let active = true
    void Promise.resolve().then(() => {
      if (active) void refreshCaptcha()
    })
    return () => {
      active = false
    }
  }, [refreshCaptcha])

  useEffect(() => {
    if (!totpStep && loginMode === 'password') {
      const timer = window.setTimeout(() => usernameRef.current?.focus(), 80)
      return () => window.clearTimeout(timer)
    }
  }, [totpStep, loginMode])

  useEffect(() => {
    if (totpStep) {
      const timer = window.setTimeout(() => totpRef.current?.focus(), 80)
      return () => window.clearTimeout(timer)
    }
  }, [totpStep])

  const onFinish = async (values: {
    username: string
    password: string
    captcha_code: string
    tenant_code?: string
  }) => {
    setError(null)
    try {
      const result = await dispatch(
        login({
          username: values.username,
          password: values.password,
          captcha_id: captchaId,
          captcha_code: values.captcha_code,
          tenant_code: (values.tenant_code ?? tenantCodeState)?.trim() || undefined,
        }),
      ).unwrap()
      if (result.requires_totp && result.totp_challenge_id) {
        setChallengeId(result.totp_challenge_id)
        setHasPasskey2FA(Boolean(result.has_passkey))
        setTotpStep(true)
        totpForm.resetFields()
        return
      }
      if (result.user) {
        void dispatch(fetchUserMenus())
      } else {
        try {
          await dispatch(fetchCurrentUser()).unwrap()
        } catch {
          // 登录已成功，拉取失败时仍进入系统
        }
      }
      finishWithSuccess()
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : t('用户名或密码错误')
      showError(msg)
      refreshCaptcha()
      window.setTimeout(() => captchaRef.current?.focus(), 80)
      throw err
    }
  }

  const handleSendLoginOTP = async () => {
    setError(null)
    const targetVal = String(otpForm.getFieldValue('target') || '').trim()
    if (!targetVal) {
      showError(otpChannel === 'email' ? t('请输入邮箱地址') : t('请输入手机号'))
      return
    }
    setOtpSending(true)
    try {
      const res = await sendAuthOTP({
        channel: otpChannel,
        purpose: 'login',
        target: targetVal,
        tenant_code: tenantCodeState.trim() || undefined,
      })
      setOtpCooldown(res?.cooldown_seconds || 60)
      message.success(t('验证码已发送，请注意查收'))
    } catch (err: unknown) {
      showError(err instanceof Error ? err.message : t('验证码发送失败，请稍后重试'))
    } finally {
      setOtpSending(false)
    }
  }

  const onOtpFinish = async (values: { target: string; code: string }) => {
    setError(null)
    try {
      const result = await loginWithOTP({
        channel: otpChannel,
        target: values.target.trim(),
        code: values.code.trim(),
        tenant_code: tenantCodeState.trim() || undefined,
      })
      if (result.requires_totp && result.totp_challenge_id) {
        setChallengeId(result.totp_challenge_id)
        setHasPasskey2FA(Boolean(result.has_passkey))
        setTotpStep(true)
        totpForm.resetFields()
        return
      }
      if (result.access_token && result.refresh_token) {
        setTokens(result.access_token, result.refresh_token)
        dispatch(applyLoginResult(result))
      }
      if (result.user) {
        void dispatch(fetchUserMenus())
      } else {
        await dispatch(fetchCurrentUser()).unwrap().catch(() => undefined)
      }
      finishWithSuccess()
    } catch (err: unknown) {
      showError(err instanceof Error ? err.message : t('验证码不正确或已过期'))
      throw err
    }
  }

  const onTotpFinish = async (values: { code: string }) => {
    if (!challengeId || totpSubmitting.current || success) return
    totpSubmitting.current = true
    setError(null)
    try {
      const { verifyTotpLogin } = await import('@/api/auth')
      const res = await verifyTotpLogin({ challenge_id: challengeId, code: values.code })
      if (res.access_token && res.refresh_token) {
        setTokens(res.access_token, res.refresh_token)
        dispatch(applyLoginResult(res))
      }
      if (res.user) {
        void dispatch(fetchUserMenus())
      }
      finishWithSuccess()
    } catch (err: unknown) {
      showError(t('验证码不正确，请重试'))
      totpForm.setFieldValue('code', '')
      window.setTimeout(() => totpRef.current?.focus(), 40)
      totpSubmitting.current = false
      throw err
    }
  }

  const handleSSOClick = async (provider: PublicSSOProvider) => {
    if (provider.legacy) {
      window.location.href = provider.authorize_path
      return
    }
    setError(null)
    setSsoRedirecting(provider.slug)
    try {
      const redirectURI = `${window.location.origin}/oauth/sso/callback?provider=${encodeURIComponent(provider.slug)}`
      const res = await getSSOAuthorizeURL(provider.slug, {
        tenant_code: tenantCodeState.trim() || undefined,
        redirect_uri: redirectURI,
      })
      window.location.href = res.authorize_url
    } catch (err: unknown) {
      showError(err instanceof Error ? err.message : t('发起 SSO 登录失败'))
      setSsoRedirecting(null)
    }
  }

  const handlePasskeyLogin = async () => {
    setError(null)
    if (!isWebAuthnSupported() && import.meta.env.VITE_DEMO !== '1') {
      showError(
        !isSecureContextForWebAuthn()
          ? t('通行密钥需要 HTTPS 或 localhost 安全上下文环境')
          : t('当前浏览器不支持 WebAuthn 通行密钥，请使用密码或验证码登录'),
      )
      return
    }
    setPasskeyLoading(true)
    try {
      const usernameVal = String(form.getFieldValue('username') || '').trim()
      const begin = await beginPasskeyLogin({
        username: usernameVal || undefined,
        tenant_code: tenantCodeState.trim() || undefined,
      })
      let credential: unknown
      if (import.meta.env.VITE_DEMO === '1' && begin.challenge_id.startsWith('demo-')) {
        credential = { id: 'demo-passkey-cred', type: 'public-key' }
      } else {
        credential = await getPasskeyAssertion(begin.options)
      }
      const res = await finishPasskeyLogin({
        challenge_id: begin.challenge_id,
        credential,
      })
      if (res.access_token && res.refresh_token) {
        setTokens(res.access_token, res.refresh_token)
        dispatch(applyLoginResult(res))
      }
      if (res.user) {
        void dispatch(fetchUserMenus())
      } else {
        await dispatch(fetchCurrentUser()).unwrap().catch(() => undefined)
      }
      finishWithSuccess()
    } catch (err: unknown) {
      if (err instanceof Error && (err.name === 'NotAllowedError' || err.message === 'WEBAUTHN_CANCELLED')) {
        showError(t('已取消通行密钥验证'))
      } else {
        showError(err instanceof Error ? err.message : t('通行密钥登录失败，请重试'))
      }
    } finally {
      setPasskeyLoading(false)
    }
  }

  const handlePasskey2FA = async () => {
    if (!challengeId || passkeyLoading || success) return
    setError(null)
    if (!isWebAuthnSupported() && import.meta.env.VITE_DEMO !== '1') {
      showError(
        !isSecureContextForWebAuthn()
          ? t('通行密钥需要 HTTPS 或 localhost 安全上下文环境')
          : t('当前浏览器不支持 WebAuthn 通行密钥，请输入 6 位动态码'),
      )
      return
    }
    setPasskeyLoading(true)
    try {
      const begin = await beginPasskey2FA(challengeId)
      let credential: unknown
      if (import.meta.env.VITE_DEMO === '1' && begin.ceremony_id.startsWith('demo-')) {
        credential = { id: 'demo-passkey-cred', type: 'public-key' }
      } else {
        credential = await getPasskeyAssertion(begin.options)
      }
      const res = await finishPasskey2FA({
        ceremony_id: begin.ceremony_id,
        credential,
      })
      if (res.access_token && res.refresh_token) {
        setTokens(res.access_token, res.refresh_token)
        dispatch(applyLoginResult(res))
      }
      if (res.user) {
        void dispatch(fetchUserMenus())
      }
      finishWithSuccess()
    } catch (err: unknown) {
      if (err instanceof Error && (err.name === 'NotAllowedError' || err.message === 'WEBAUTHN_CANCELLED')) {
        showError(t('已取消通行密钥验证，可改用 6 位动态码'))
      } else {
        showError(err instanceof Error ? err.message : t('通行密钥二次验证失败，请重试'))
      }
    } finally {
      setPasskeyLoading(false)
    }
  }

  const handleFormSubmitCapture = (
    e: FormEvent<HTMLDivElement>,
    clickedRef: RefObject<boolean>,
    submitWrapRef: RefObject<HTMLDivElement | null>,
  ) => {
    e.preventDefault()
    e.stopPropagation()
    if (clickedRef.current) {
      clickedRef.current = false
      return
    }
    submitWrapRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')?.click()
  }

  const handleLoginAction = async () => {
    clickedLoginSubmitRef.current = true
    window.setTimeout(() => {
      clickedLoginSubmitRef.current = false
    }, 0)
    const values = (await form.validateFields()) as {
      username: string
      password: string
      captcha_code: string
      tenant_code?: string
    }
    await onFinish(values)
  }

  const handleOtpAction = async () => {
    clickedOtpSubmitRef.current = true
    window.setTimeout(() => {
      clickedOtpSubmitRef.current = false
    }, 0)
    const values = (await otpForm.validateFields()) as { target: string; code: string }
    await onOtpFinish(values)
  }

  const handleTotpAction = async () => {
    clickedTotpSubmitRef.current = true
    window.setTimeout(() => {
      clickedTotpSubmitRef.current = false
    }, 0)
    const values = (await totpForm.validateFields()) as { code: string }
    await onTotpFinish(values)
  }

  const onTotpCodeChange = (e: ChangeEvent<HTMLInputElement>) => {
    if (useRecoveryCode) {
      const cleaned = e.target.value.toUpperCase().replace(/[^A-Z0-9-]/g, '').slice(0, 24)
      totpForm.setFieldValue('code', cleaned)
      return
    }
    const raw = e.target.value.replace(/\D/g, '').slice(0, 6)
    totpForm.setFieldValue('code', raw)
    if (raw.length === 6) {
      totpSubmitWrapRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')?.click()
    }
  }

  const header = !totpStep ? (
    <>
      <h2 className="login-form-title">{t('进入控制台')}</h2>
      <p className="login-form-sub">{t('使用企业账户继续')}</p>
    </>
  ) : (
    <>
      <div className="login-step-rail" aria-hidden="true">
        <span className="login-step done">{t('1 凭证')}</span>
        <span className="login-step-line" />
        <span className="login-step active">{t('2 二次验证')}</span>
      </div>
      <h2 className="login-form-title">{t('身份核验')}</h2>
      <p className="login-form-sub">
        {useRecoveryCode ? t('请输入一次性恢复码（如 ABCDE-FGHIJ-KLMNO）') : t('请输入身份验证器中的 6 位动态码')}
      </p>
    </>
  )

  return (
    <AuthShell header={header} shellClassName={success ? 'is-success' : undefined}>
      {error && (
        <div className="login-error" role="alert" key={errorNonce}>
          <span className="login-error-text">{error}</span>
          <button
            type="button"
            className="login-error-close"
            aria-label={t('关闭错误提示')}
            onClick={() => setError(null)}
          >
            ×
          </button>
        </div>
      )}

      {!totpStep ? (
        <div>
          <div style={{ marginBottom: 14 }}>
            <Segmented
              block
              value={loginMode}
              onChange={(v) => {
                setLoginMode(v as 'password' | 'otp')
                setError(null)
              }}
              options={[
                { label: t('密码登录'), value: 'password' },
                { label: t('验证码登录'), value: 'otp' },
              ]}
            />
          </div>

          <div className="login-tenant">
            <button
              type="button"
              className="login-tenant-toggle"
              onClick={() => setTenantOpen((v) => !v)}
              aria-expanded={tenantOpen}
            >
              <CloudOutlined />
              <span>{t('切换组织')}</span>
              {tenantOpen ? <UpOutlined /> : <DownOutlined />}
            </button>
            {tenantOpen && (
              <div className="login-tenant-field" style={{ marginBottom: 12 }}>
                <Input
                  size="large"
                  prefix={<CloudOutlined />}
                  value={tenantCodeState}
                  onChange={(e) => {
                    setTenantCodeState(e.target.value)
                    form.setFieldValue('tenant_code', e.target.value)
                  }}
                  placeholder={t('组织标识（可选，默认 default）')}
                  aria-label={t('组织标识')}
                />
              </div>
            )}
          </div>

          {loginMode === 'password' ? (
            <div onSubmitCapture={(e) => handleFormSubmitCapture(e, clickedLoginSubmitRef, loginSubmitWrapRef)}>
              <Form
                key="login"
                form={form}
                name="login"
                initialValues={initialFormValues}
                autoComplete="off"
                size="large"
                className="login-form"
                requiredMark={false}
              >
                <Form.Item name="username" rules={[{ required: true, message: t('请输入用户名') }]}>
                  <Input
                    ref={usernameRef}
                    prefix={<UserOutlined />}
                    placeholder={t('用户名')}
                    aria-label={t('用户名')}
                    autoComplete="username"
                  />
                </Form.Item>
                <Form.Item name="password" rules={[{ required: true, message: t('请输入密码') }]}>
                  <Input.Password
                    prefix={<LockOutlined />}
                    placeholder={t('密码')}
                    aria-label={t('密码')}
                    autoComplete="current-password"
                    onKeyDown={onPasswordKey}
                    onKeyUp={onPasswordKey}
                    onBlur={() => setCapsLock(false)}
                  />
                </Form.Item>
                <div className="login-forgot-row">
                  <Link className="login-forgot-link" to="/forgot-password">
                    {t('忘记密码？')}
                  </Link>
                </div>
                {capsLock && (
                  <div className="login-caps-hint" role="status">
                    <WarningOutlined />
                    {t('大写锁定已开启')}
                  </div>
                )}
                <div className="login-captcha-row">
                  <Form.Item
                    name="captcha_code"
                    rules={[{ required: true, message: t('请输入验证码') }]}
                    className="login-captcha-field"
                  >
                    <Input
                      ref={captchaRef}
                      prefix={<SafetyOutlined />}
                      placeholder={t('验证码')}
                      maxLength={6}
                      aria-label={t('验证码')}
                    />
                  </Form.Item>
                  <button
                    type="button"
                    className={`login-captcha-img${captchaFlash ? ' is-flash' : ''}`}
                    onClick={refreshCaptcha}
                    title={t('点击刷新验证码')}
                    aria-label={t('刷新验证码')}
                  >
                    {captchaImg && !captchaLoading ? (
                      <img src={captchaImg} alt={t('图形验证码')} />
                    ) : (
                      <Spin size="small" indicator={<ReloadOutlined spin />} />
                    )}
                  </button>
                </div>
                <Form.Item className="login-submit-item">
                  <div ref={loginSubmitWrapRef} className="login-submit-wrap">
                    <GlassActionButton
                      type="submit"
                      size="lg"
                      material="tinted"
                      aria-label={t('登 录')}
                      className="bg-blue-600 text-white dark:bg-blue-600"
                      pendingLabel={t('登录中')}
                      successLabel={t('已验证')}
                      onAction={handleLoginAction}
                    >
                      {t('登 录')}
                    </GlassActionButton>
                  </div>
                </Form.Item>
              </Form>
            </div>
          ) : (
            <div onSubmitCapture={(e) => handleFormSubmitCapture(e, clickedOtpSubmitRef, otpSubmitWrapRef)}>
              <Form
                key="otp-login"
                form={otpForm}
                name="otp-login"
                autoComplete="off"
                size="large"
                className="login-form"
                requiredMark={false}
              >
                <div style={{ marginBottom: 12 }}>
                  <Segmented
                    size="small"
                    value={otpChannel}
                    onChange={(v) => {
                      setOtpChannel(v as OTPChannel)
                      otpForm.resetFields(['target', 'code'])
                      setError(null)
                    }}
                    options={[
                      { label: t('邮箱验证码'), value: 'email', icon: <MailOutlined /> },
                      { label: t('短信验证码'), value: 'sms', icon: <MobileOutlined /> },
                    ]}
                  />
                </div>
                <Form.Item
                  name="target"
                  rules={
                    otpChannel === 'email'
                      ? [
                          { required: true, message: t('请输入邮箱地址') },
                          { type: 'email', message: t('邮箱格式不正确') },
                        ]
                      : [{ required: true, message: t('请输入手机号') }]
                  }
                >
                  <Input
                    prefix={otpChannel === 'email' ? <MailOutlined /> : <MobileOutlined />}
                    placeholder={otpChannel === 'email' ? t('注册邮箱地址') : t('绑定手机号')}
                    aria-label={otpChannel === 'email' ? t('注册邮箱地址') : t('绑定手机号')}
                  />
                </Form.Item>
                <div className="login-captcha-row">
                  <Form.Item
                    name="code"
                    rules={[
                      { required: true, message: t('请输入 6 位验证码') },
                      { len: 6, message: t('请输入 6 位数字') },
                    ]}
                    className="login-captcha-field"
                  >
                    <Input
                      prefix={<SafetyOutlined />}
                      placeholder={t('6 位验证码')}
                      maxLength={6}
                      inputMode="numeric"
                      aria-label={t('6 位验证码')}
                    />
                  </Form.Item>
                  <Button
                    size="large"
                    loading={otpSending}
                    disabled={otpCooldown > 0}
                    onClick={() => void handleSendLoginOTP()}
                    style={{ minWidth: 118 }}
                  >
                    {otpCooldown > 0 ? t('{{s}}s 后重发', { s: otpCooldown }) : t('获取验证码')}
                  </Button>
                </div>
                <Form.Item className="login-submit-item">
                  <div ref={otpSubmitWrapRef} className="login-submit-wrap">
                    <GlassActionButton
                      type="submit"
                      size="lg"
                      material="tinted"
                      aria-label={t('验证码登录')}
                      className="bg-blue-600 text-white dark:bg-blue-600"
                      pendingLabel={t('登录中')}
                      successLabel={t('已验证')}
                      onAction={handleOtpAction}
                    >
                      {t('验证码登录')}
                    </GlassActionButton>
                  </div>
                </Form.Item>
              </Form>
            </div>
          )}

          {passkeyEnabled && (
            <div style={{ marginTop: 12 }}>
              <Button
                block
                size="large"
                icon={<KeyOutlined />}
                loading={passkeyLoading}
                onClick={() => void handlePasskeyLogin()}
                title={t('支持 Touch ID、Face ID、Windows Hello 或硬件安全密钥')}
              >
                {t('使用通行密钥 (Passkey) 登录')}
              </Button>
            </div>
          )}

          {ssoProviders.length > 0 && (
            <div style={{ marginTop: 12 }}>
              <div style={{ fontSize: 12, opacity: 0.7, textAlign: 'center', marginBottom: 8 }}>
                {t('或使用企业单点登录 (SSO)')}
              </div>
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
                {ssoProviders.map((provider) => (
                  <Button
                    key={provider.slug}
                    block={ssoProviders.length <= 2}
                    style={{ flex: ssoProviders.length > 2 ? '1 1 calc(50% - 4px)' : 1 }}
                    icon={ssoProviderIcon(provider)}
                    loading={ssoRedirecting === provider.slug}
                    onClick={() => void handleSSOClick(provider)}
                  >
                    {t('使用 {{name}} 登录', { name: provider.name })}
                  </Button>
                ))}
              </div>
            </div>
          )}
        </div>
      ) : (
        <div onSubmitCapture={(e) => handleFormSubmitCapture(e, clickedTotpSubmitRef, totpSubmitWrapRef)}>
          <Form
            key="totp"
            form={totpForm}
            name="totp"
            autoComplete="one-time-code"
            size="large"
            className="login-form"
            requiredMark={false}
          >
            <Form.Item
              name="code"
              rules={
                useRecoveryCode
                  ? [{ required: true, message: t('请输入恢复码') }]
                  : [
                      { required: true, message: t('请输入 6 位验证码') },
                      { len: 6, message: t('请输入 6 位数字') },
                    ]
              }
            >
              <Input
                ref={totpRef}
                className={useRecoveryCode ? undefined : 'login-totp-input'}
                placeholder={useRecoveryCode ? 'XXXXX-XXXXX-XXXXX' : '······'}
                maxLength={useRecoveryCode ? 24 : 6}
                inputMode={useRecoveryCode ? 'text' : 'numeric'}
                aria-label={useRecoveryCode ? t('恢复码') : t('6 位动态验证码')}
                onChange={onTotpCodeChange}
                disabled={success}
              />
            </Form.Item>
            <Form.Item className="login-submit-item">
              <div ref={totpSubmitWrapRef} className="login-submit-wrap">
                <GlassActionButton
                  type="submit"
                  size="lg"
                  material="tinted"
                  aria-label={t('验 证')}
                  className="bg-blue-600 text-white dark:bg-blue-600"
                  pendingLabel={t('验证中')}
                  successLabel={t('已验证')}
                  onAction={handleTotpAction}
                >
                  {t('验 证')}
                </GlassActionButton>
              </div>
            </Form.Item>
            <Button
              type="link"
              block
              className="login-back-link"
              onClick={() => {
                setUseRecoveryCode((v) => !v)
                setError(null)
                totpForm.resetFields()
                window.setTimeout(() => totpRef.current?.focus(), 0)
              }}
            >
              {useRecoveryCode ? t('改用 6 位动态验证码') : t('无法访问验证器？改用恢复码')}
            </Button>
            {passkeyEnabled && hasPasskey2FA && (
              <div style={{ marginBottom: 12 }}>
                <Button
                  block
                  size="large"
                  icon={<KeyOutlined />}
                  loading={passkeyLoading}
                  disabled={success}
                  onClick={() => void handlePasskey2FA()}
                >
                  {t('使用通行密钥 (Passkey) 一键完成二次验证')}
                </Button>
              </div>
            )}
            <Button
              type="link"
              block
              className="login-back-link"
              onClick={() => {
                setTotpStep(false)
                setUseRecoveryCode(false)
                setHasPasskey2FA(false)
                setChallengeId(null)
                setError(null)
                totpForm.resetFields()
                refreshCaptcha()
              }}
            >
              {t('返回登录')}
            </Button>
          </Form>
        </div>
      )}
    </AuthShell>
  )
}
