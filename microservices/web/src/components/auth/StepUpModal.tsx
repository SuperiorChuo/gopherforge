import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Form, Input, Modal, Segmented, Space, Spin, Typography } from 'antd'
import { KeyOutlined, LockOutlined, SafetyCertificateOutlined, SafetyOutlined } from '@ant-design/icons'
import {
  beginStepUpPasskey,
  finishStepUpPasskey,
  getStepUpMethods,
  verifyStepUpPassword,
  type StepUpMethodsResult,
  type StepUpScope,
} from '@/api/auth'
import { getPasskeyAssertion, isWebAuthnSupported } from '@/utils/webauthn'

export interface StepUpModalProps {
  open: boolean
  scope: StepUpScope
  actionLabel: string
  onCancel: () => void
  onSuccess: (stepUpToken: string) => void | Promise<void>
}

export default function StepUpModal({
  open,
  scope,
  actionLabel,
  onCancel,
  onSuccess,
}: StepUpModalProps) {
  const { t } = useTranslation()
  const [form] = Form.useForm()
  const [loadingMethods, setLoadingMethods] = useState(false)
  const [methods, setMethods] = useState<StepUpMethodsResult | null>(null)
  const [mode, setMode] = useState<'passkey' | 'password'>('password')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const webAuthnReady = isWebAuthnSupported() || import.meta.env.VITE_DEMO === '1'
  const canUsePasskey = Boolean(methods?.has_passkey && webAuthnReady)
  const canUsePassword = methods ? methods.has_password : true

  useEffect(() => {
    if (!open) return
    let alive = true
    void Promise.resolve().then(async () => {
      if (!alive) return
      setLoadingMethods(true)
      setError(null)
      form.resetFields()
      try {
        const res = await getStepUpMethods()
        if (!alive) return
        setMethods(res)
        if (res.has_passkey && (isWebAuthnSupported() || import.meta.env.VITE_DEMO === '1')) {
          setMode('passkey')
        } else {
          setMode('password')
        }
      } catch {
        if (!alive) return
        setMethods({ has_passkey: false, has_totp: false, has_password: true, methods: ['password'] })
        setMode('password')
      } finally {
        if (alive) setLoadingMethods(false)
      }
    })
    return () => {
      alive = false
    }
  }, [open, form])

  const handlePasskeyVerify = async () => {
    setError(null)
    setSubmitting(true)
    try {
      const begin = await beginStepUpPasskey(scope)
      let credential: unknown
      if (import.meta.env.VITE_DEMO === '1' && begin.ceremony_id.startsWith('demo-')) {
        credential = { id: 'demo-passkey-cred', type: 'public-key' }
      } else {
        credential = await getPasskeyAssertion(begin.options)
      }
      const res = await finishStepUpPasskey({
        ceremony_id: begin.ceremony_id,
        credential,
      })
      await onSuccess(res.step_up_token)
    } catch (err: unknown) {
      if (err instanceof Error && err.message === 'WEBAUTHN_UNSUPPORTED') {
        setError(t('当前浏览器或非 HTTPS 环境不支持通行密钥，请改用密码验证'))
      } else if (
        err instanceof Error &&
        (err.name === 'NotAllowedError' || err.message === 'WEBAUTHN_CANCELLED')
      ) {
        setError(t('已取消通行密钥验证，可重试或改用密码验证'))
      } else {
        setError(err instanceof Error ? err.message : t('二次身份验证失败，请重试'))
      }
    } finally {
      setSubmitting(false)
    }
  }

  const handlePasswordVerify = async () => {
    const values = await form.validateFields().catch(() => null)
    if (!values) return
    setError(null)
    setSubmitting(true)
    try {
      const res = await verifyStepUpPassword({
        scope,
        current_password: String(values.current_password || ''),
        totp_code: values.totp_code ? String(values.totp_code).trim() : undefined,
      })
      await onSuccess(res.step_up_token)
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('密码或动态验证码不正确'))
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Modal
      open={open}
      onCancel={submitting ? undefined : onCancel}
      footer={null}
      destroyOnHidden
      width={440}
      title={
        <Space>
          <SafetyCertificateOutlined style={{ color: 'var(--ant-color-primary)' }} />
          <span>{t('高敏操作二次确认')}</span>
        </Space>
      }
    >
      <Space orientation="vertical" style={{ width: '100%', marginTop: 8 }} size={14}>
        <Alert
          type="info"
          showIcon
          title={t('正在执行：{{action}}', { action: actionLabel })}
          description={t('请完成实时身份核验以签发一次性操作凭证（120 秒内有效）。')}
        />

        {error && (
          <Alert type="error" showIcon closable onClose={() => setError(null)} title={error} />
        )}

        {loadingMethods ? (
          <div style={{ textAlign: 'center', padding: '24px 0' }}>
            <Spin />
          </div>
        ) : (
          <>
            {canUsePasskey && canUsePassword && (
              <Segmented
                block
                value={mode}
                onChange={(v) => {
                  setMode(v as 'passkey' | 'password')
                  setError(null)
                }}
                options={[
                  { label: t('通行密钥 (一键验证)'), value: 'passkey', icon: <KeyOutlined /> },
                  {
                    label: methods?.has_totp ? t('密码 + 动态码') : t('账号密码'),
                    value: 'password',
                    icon: <LockOutlined />,
                  },
                ]}
              />
            )}

            {mode === 'passkey' && canUsePasskey ? (
              <div style={{ padding: '12px 0 4px', textAlign: 'center' }}>
                <Typography.Paragraph type="secondary" style={{ marginBottom: 16 }}>
                  {t('请轻触设备指纹（Touch ID / Face ID）或安全密钥完成本次高敏操作确认。')}
                </Typography.Paragraph>
                <Space orientation="vertical" style={{ width: '100%' }} size={10}>
                  <Button
                    type="primary"
                    size="large"
                    block
                    icon={<KeyOutlined />}
                    loading={submitting}
                    onClick={() => void handlePasskeyVerify()}
                  >
                    {t('使用通行密钥确认')}
                  </Button>
                  <Button block disabled={submitting} onClick={onCancel}>
                    {t('取消')}
                  </Button>
                </Space>
              </div>
            ) : (
              <Form
                form={form}
                layout="vertical"
                requiredMark={false}
                onFinish={() => void handlePasswordVerify()}
              >
                <Form.Item
                  name="current_password"
                  label={t('当前账号密码')}
                  rules={[{ required: true, message: t('请输入当前密码') }]}
                >
                  <Input.Password
                    prefix={<LockOutlined />}
                    placeholder={t('请输入当前账号密码')}
                    autoComplete="current-password"
                  />
                </Form.Item>
                {methods?.has_totp && (
                  <Form.Item
                    name="totp_code"
                    label={t('6 位动态验证码 (TOTP)')}
                    rules={[
                      { required: true, message: t('请输入 6 位动态验证码') },
                      { len: 6, message: t('请输入 6 位数字') },
                    ]}
                  >
                    <Input
                      prefix={<SafetyOutlined />}
                      maxLength={6}
                      inputMode="numeric"
                      placeholder={t('请输入身份验证器中的 6 位动态码')}
                    />
                  </Form.Item>
                )}
                <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8, marginTop: 8 }}>
                  <Button disabled={submitting} onClick={onCancel}>
                    {t('取消')}
                  </Button>
                  <Button type="primary" htmlType="submit" loading={submitting}>
                    {t('验证并继续')}
                  </Button>
                </div>
              </Form>
            )}
          </>
        )}
      </Space>
    </Modal>
  )
}
