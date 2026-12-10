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
import { Form, Input, Button, Spin } from 'antd'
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
} from '@ant-design/icons'
import { GlassActionButton } from '@/components/liquid-glass'
import { useAppDispatch } from '@/hooks/store'
import { fetchCurrentUser, fetchUserMenus, login } from '@/store/slices/authSlice'
import { getCaptcha, getOAuthProviders } from '@/api/auth'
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
    // 守卫用 window.location.pathname 拼来源，会带部署 base（如
    // /gopherforge/system/user）；而 navigate() 会自动补 base，直接使用会双计
    // base 落到 404。先剥掉前缀（仅精确 base 或 base + "/" 边界）。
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

export default function LoginPage() {
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const { t } = useTranslation()

  // 桌面登录才预取管理台骨架；移动端登录不要把 MainLayout 拉进首屏。
  useEffect(() => {
    if (isMobileAppPath()) return
    return prefetchMainLayout()
  }, [])
  const [form] = Form.useForm()
  const [totpForm] = Form.useForm()
  const [error, setError] = useState<string | null>(null)
  // 同一条错误重复出现时靠 nonce 重挂载横幅，重新触发摇晃动画
  const [errorNonce, setErrorNonce] = useState(0)
  const [totpStep, setTotpStep] = useState(false)
  const [useRecoveryCode, setUseRecoveryCode] = useState(false)
  const [challengeId, setChallengeId] = useState<string | null>(null)
  // 租户：URL / 子域预填时自动展开；否则默认折叠
  const [initialFormValues] = useState<{ tenant_code: string } | undefined>(() => {
    const tenantCode = detectInitialTenantCode()
    return tenantCode ? { tenant_code: tenantCode } : undefined
  })
  const [tenantOpen, setTenantOpen] = useState(() => Boolean(initialFormValues))
  const [success, setSuccess] = useState(false)
  const [capsLock, setCapsLock] = useState(false)

  const [captchaImg, setCaptchaImg] = useState('')
  const [captchaId, setCaptchaId] = useState('')
  const [captchaLoading, setCaptchaLoading] = useState(false)
  const [captchaFlash, setCaptchaFlash] = useState(false)
  const [oauthProviders, setOAuthProviders] = useState<{ github: boolean; wechat: boolean }>({ github: false, wechat: false })

  useEffect(() => {
    let alive = true
    void getOAuthProviders()
      .then((res) => {
        if (alive && res?.providers) setOAuthProviders(res.providers)
      })
      .catch(() => {})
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
  const totpSubmitWrapRef = useRef<HTMLDivElement>(null)
  const clickedTotpSubmitRef = useRef(false)

  const showError = useCallback((msg: string) => {
    setError(msg)
    setErrorNonce((n) => n + 1)
  }, [])

  // Caps Lock 开着打密码时给出警示
  const onPasswordKey = (e: KeyboardEvent<HTMLInputElement>) => {
    setCapsLock(e.getModifierState?.('CapsLock') ?? false)
  }

  /** 立即切入目标页，避免人为阻塞首屏跳转（AntD message.success 跨路由保留） */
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

  // 首焦：用户名
  useEffect(() => {
    if (!totpStep) {
      const timer = window.setTimeout(() => usernameRef.current?.focus(), 80)
      return () => window.clearTimeout(timer)
    }
  }, [totpStep])

  // 2FA：进入后聚焦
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
          tenant_code: values.tenant_code?.trim() || undefined,
        }),
      ).unwrap()
      if (result.requires_totp && result.totp_challenge_id) {
        setChallengeId(result.totp_challenge_id)
        setTotpStep(true)
        totpForm.resetFields()
        return
      }
      if (result.user) {
        // 登录响应已携带 user 与 permissions，后台异步拉取动态菜单即可，消除 1 跳串行 /user/me 阻塞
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
      // 失败后把焦点送回验证码框，重试免鼠标
      window.setTimeout(() => captchaRef.current?.focus(), 80)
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
        <div
          onSubmitCapture={(e) => handleFormSubmitCapture(e, clickedLoginSubmitRef, loginSubmitWrapRef)}
        >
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
                <Form.Item name="tenant_code" className="login-tenant-field">
                  <Input
                    prefix={<CloudOutlined />}
                    placeholder={t('组织标识（可选，默认 default）')}
                    aria-label={t('组织标识')}
                  />
                </Form.Item>
              )}
            </div>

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
            {(oauthProviders.github || oauthProviders.wechat) && (
              <div style={{ marginTop: 12, display: 'flex', gap: 10 }}>
                {oauthProviders.github && (
                  <Button
                    block
                    icon={<GithubOutlined />}
                    onClick={() => {
                      window.location.href = '/api/v1/oauth/github/login'
                    }}
                  >
                    {t('使用 GitHub 登录')}
                  </Button>
                )}
                {oauthProviders.wechat && (
                  <Button
                    block
                    icon={<WechatOutlined style={{ color: '#07c160' }} />}
                    onClick={() => {
                      window.location.href = '/api/v1/oauth/wechat/login'
                    }}
                  >
                    {t('使用微信登录')}
                  </Button>
                )}
              </div>
            )}
          </Form>
        </div>
      ) : (
        <div
          onSubmitCapture={(e) => handleFormSubmitCapture(e, clickedTotpSubmitRef, totpSubmitWrapRef)}
        >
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
            <Button
              type="link"
              block
              className="login-back-link"
              onClick={() => {
                setTotpStep(false)
                setUseRecoveryCode(false)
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
