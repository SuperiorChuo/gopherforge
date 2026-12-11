import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Form, Input, Segmented } from 'antd'
import { LockOutlined, MailOutlined, MobileOutlined, SafetyOutlined } from '@ant-design/icons'
import { message } from '@/utils/feedback'
import { forgotPassword, resetPasswordWithOTP, sendAuthOTP, type OTPChannel } from '@/api/auth'
import AuthShell from '@/components/auth/AuthShell'
import { GlassActionButton } from '@/components/liquid-glass'

export default function ForgotPasswordPage() {
  const { t } = useTranslation()
  const [mode, setMode] = useState<'link' | 'otp'>('link')
  const [channel, setChannel] = useState<OTPChannel>('email')
  const [form] = Form.useForm()
  const [otpForm] = Form.useForm()

  const [loading, setLoading] = useState(false)
  const [sent, setSent] = useState(false)
  const [otpResetDone, setOtpResetDone] = useState(false)
  const [cooldown, setCooldown] = useState(0)
  const [sendingOtp, setSendingOtp] = useState(false)

  const submitWrapRef = useRef<HTMLDivElement>(null)
  const clickedSubmitRef = useRef(false)
  const otpSubmitWrapRef = useRef<HTMLDivElement>(null)
  const clickedOtpSubmitRef = useRef(false)

  useEffect(() => {
    if (cooldown <= 0) return
    const timer = window.setInterval(() => {
      setCooldown((prev) => (prev <= 1 ? 0 : prev - 1))
    }, 1000)
    return () => window.clearInterval(timer)
  }, [cooldown])

  const onFinishLink = async (values: { email: string }) => {
    setLoading(true)
    try {
      await forgotPassword({ email: values.email })
      setSent(true)
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('发送失败，请稍后再试'))
      throw e
    } finally {
      setLoading(false)
    }
  }

  const handleSendOtp = async () => {
    const target = String(otpForm.getFieldValue('target') || '').trim()
    if (!target) {
      message.warning(channel === 'email' ? t('请输入邮箱地址') : t('请输入手机号'))
      return
    }
    setSendingOtp(true)
    try {
      const res = await sendAuthOTP({
        channel,
        purpose: 'reset_password',
        target,
      })
      setCooldown(res?.cooldown_seconds || 60)
      message.success(t('验证码已发送，请注意查收'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('验证码发送失败，请稍后重试'))
    } finally {
      setSendingOtp(false)
    }
  }

  const onFinishOtpReset = async (values: { target: string; code: string; new_password: string }) => {
    setLoading(true)
    try {
      await resetPasswordWithOTP({
        channel,
        target: values.target.trim(),
        code: values.code.trim(),
        new_password: values.new_password,
      })
      setOtpResetDone(true)
      message.success(t('密码重置成功，请重新登录'))
    } catch (e: unknown) {
      message.error(e instanceof Error ? e.message : t('密码重置失败，请检查验证码'))
      throw e
    } finally {
      setLoading(false)
    }
  }

  const handleFormSubmitCapture = (
    e: FormEvent<HTMLDivElement>,
    clickedRef: React.RefObject<boolean>,
    wrapRef: React.RefObject<HTMLDivElement | null>,
  ) => {
    e.preventDefault()
    e.stopPropagation()
    if (clickedRef.current) {
      clickedRef.current = false
      return
    }
    wrapRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')?.click()
  }

  const handleSendAction = async () => {
    clickedSubmitRef.current = true
    window.setTimeout(() => {
      clickedSubmitRef.current = false
    }, 0)
    const values = (await form.validateFields()) as { email: string }
    await onFinishLink(values)
  }

  const handleOtpResetAction = async () => {
    clickedOtpSubmitRef.current = true
    window.setTimeout(() => {
      clickedOtpSubmitRef.current = false
    }, 0)
    const values = (await otpForm.validateFields()) as { target: string; code: string; new_password: string }
    await onFinishOtpReset(values)
  }

  return (
    <AuthShell
      title={t('忘记密码')}
      subtitle={
        mode === 'link'
          ? t('输入注册邮箱，我们将发送密码重置链接（30 分钟内有效）。')
          : t('通过邮箱或短信 6 位验证码立即重置密码（所有已登录会话将自动失效）。')
      }
    >
      {!sent && !otpResetDone && (
        <div style={{ marginBottom: 14 }}>
          <Segmented
            block
            value={mode}
            onChange={(v) => setMode(v as 'link' | 'otp')}
            options={[
              { label: t('邮件重置链接'), value: 'link' },
              { label: t('验证码重置密码'), value: 'otp' },
            ]}
          />
        </div>
      )}

      {mode === 'link' ? (
        sent ? (
          <Alert
            className="login-inline-alert"
            type="success"
            showIcon
            title={t('重置邮件已发送')}
            description={t('如果该邮箱存在，你会收到一封含重置链接的邮件。请检查收件箱（含垃圾邮件）。')}
          />
        ) : (
          <div onSubmitCapture={(e) => handleFormSubmitCapture(e, clickedSubmitRef, submitWrapRef)}>
            <Form form={form} size="large" className="login-form" requiredMark={false} disabled={loading}>
              <Form.Item
                name="email"
                rules={[
                  { required: true, message: t('请输入邮箱') },
                  { type: 'email', message: t('邮箱格式不正确') },
                ]}
              >
                <Input prefix={<MailOutlined />} placeholder={t('注册邮箱')} autoComplete="email" aria-label={t('注册邮箱')} />
              </Form.Item>
              <Form.Item className="login-submit-item">
                <div ref={submitWrapRef} className="login-submit-wrap">
                  <GlassActionButton
                    type="submit"
                    size="lg"
                    material="tinted"
                    className="bg-blue-600 text-white dark:bg-indigo-600"
                    pendingLabel={t('发送中')}
                    successLabel={t('已发送')}
                    onAction={handleSendAction}
                  >
                    {t('发送重置链接')}
                  </GlassActionButton>
                </div>
              </Form.Item>
            </Form>
          </div>
        )
      ) : otpResetDone ? (
        <Alert
          className="login-inline-alert"
          type="success"
          showIcon
          title={t('密码已重置')}
          description={t('你的密码已更新，所有旧设备会话已自动失效，请使用新密码登录。')}
        />
      ) : (
        <div onSubmitCapture={(e) => handleFormSubmitCapture(e, clickedOtpSubmitRef, otpSubmitWrapRef)}>
          <Form form={otpForm} size="large" className="login-form" requiredMark={false} disabled={loading}>
            <div style={{ marginBottom: 12 }}>
              <Segmented
                size="small"
                value={channel}
                onChange={(v) => {
                  setChannel(v as OTPChannel)
                  otpForm.resetFields(['target', 'code'])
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
                channel === 'email'
                  ? [
                      { required: true, message: t('请输入邮箱地址') },
                      { type: 'email', message: t('邮箱格式不正确') },
                    ]
                  : [{ required: true, message: t('请输入手机号') }]
              }
            >
              <Input
                prefix={channel === 'email' ? <MailOutlined /> : <MobileOutlined />}
                placeholder={channel === 'email' ? t('注册邮箱地址') : t('绑定手机号')}
                aria-label={channel === 'email' ? t('注册邮箱地址') : t('绑定手机号')}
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
                <Input prefix={<SafetyOutlined />} placeholder={t('6 位验证码')} maxLength={6} inputMode="numeric" aria-label={t('6 位验证码')} />
              </Form.Item>
              <Button
                size="large"
                loading={sendingOtp}
                disabled={cooldown > 0}
                onClick={() => void handleSendOtp()}
                style={{ minWidth: 118 }}
              >
                {cooldown > 0 ? t('{{s}}s 后重发', { s: cooldown }) : t('获取验证码')}
              </Button>
            </div>
            <Form.Item
              name="new_password"
              rules={[
                { required: true, message: t('请输入新密码') },
                { min: 8, max: 128, message: t('密码长度需为 8-128 位') },
              ]}
            >
              <Input.Password prefix={<LockOutlined />} placeholder={t('新密码（8-128 位，含大小写字母与数字）')} autoComplete="new-password" />
            </Form.Item>
            <Form.Item
              name="confirm_password"
              dependencies={['new_password']}
              rules={[
                { required: true, message: t('请再次输入新密码') },
                ({ getFieldValue }) => ({
                  validator(_, value) {
                    if (!value || getFieldValue('new_password') === value) return Promise.resolve()
                    return Promise.reject(new Error(t('两次输入的密码不一致')))
                  },
                }),
              ]}
            >
              <Input.Password prefix={<LockOutlined />} placeholder={t('确认新密码')} autoComplete="new-password" />
            </Form.Item>
            <Form.Item className="login-submit-item">
              <div ref={otpSubmitWrapRef} className="login-submit-wrap">
                <GlassActionButton
                  type="submit"
                  size="lg"
                  material="tinted"
                  className="bg-blue-600 text-white dark:bg-indigo-600"
                  pendingLabel={t('重置中')}
                  successLabel={t('已重置')}
                  onAction={handleOtpResetAction}
                >
                  {t('重置密码')}
                </GlassActionButton>
              </div>
            </Form.Item>
          </Form>
        </div>
      )}

      <div className="login-form-links">
        <Link to="/login" className="login-back-link">
          {t('返回登录')}
        </Link>
      </div>
    </AuthShell>
  )
}
