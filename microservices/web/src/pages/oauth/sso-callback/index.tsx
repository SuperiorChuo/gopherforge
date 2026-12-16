import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Alert, Button, Form, Input, Spin } from 'antd'
import AuthShell from '@/components/auth/AuthShell'
import { GlassActionButton } from '@/components/liquid-glass'
import { exchangeSSOCallback, verifyTotpLogin } from '@/api/auth'
import { useAppDispatch } from '@/hooks/store'
import { applyLoginResult, fetchCurrentUser, fetchUserMenus } from '@/store/slices/authSlice'
import { setTokens } from '@/utils/request'
import { message } from '@/utils/feedback'

type SSOCallbackInit =
  | { kind: 'error'; error: string }
  | { kind: 'exchange'; slug: string; code: string; state: string }

function parseSSOCallbackInit(paramSlug: string | undefined, incompleteMessage: string): SSOCallbackInit {
  const qs = new URLSearchParams(window.location.search)
  const errParam = qs.get('error')
  if (errParam) {
    return { kind: 'error', error: qs.get('error_description') || errParam }
  }
  const slug = paramSlug || qs.get('provider') || ''
  const code = qs.get('code') || ''
  const state = qs.get('state') || ''
  if (!slug || !code || !state) {
    return { kind: 'error', error: incompleteMessage }
  }
  return { kind: 'exchange', slug, code, state }
}

export default function SSOCallbackPage() {
  const { t } = useTranslation()
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const params = useParams<{ slug?: string }>()
  const [totpForm] = Form.useForm()

  const [init] = useState<SSOCallbackInit>(() =>
    parseSSOCallbackInit(params.slug, t('SSO 回调参数不完整，请返回登录页重试')),
  )
  const [loading, setLoading] = useState(() => init.kind === 'exchange')
  const [error, setError] = useState<string | null>(() => (init.kind === 'error' ? init.error : null))
  const [challengeId, setChallengeId] = useState<string | null>(null)
  const [useRecoveryCode, setUseRecoveryCode] = useState(false)
  const ranRef = useRef(false)

  useEffect(() => {
    if (init.kind !== 'exchange') return
    if (ranRef.current) return
    ranRef.current = true

    exchangeSSOCallback(init.slug, { code: init.code, state: init.state })
      .then(async (res) => {
        if (res.requires_totp && res.totp_challenge_id) {
          setChallengeId(res.totp_challenge_id)
          setLoading(false)
          return
        }
        if (res.access_token && res.refresh_token) {
          setTokens(res.access_token, res.refresh_token)
          dispatch(applyLoginResult(res))
        }
        if (res.user) {
          void dispatch(fetchUserMenus())
        } else {
          await dispatch(fetchCurrentUser()).unwrap().catch(() => undefined)
        }
        message.success(t('SSO 登录成功'))
        navigate('/dashboard', { replace: true })
      })
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : t('SSO 登录失败'))
        setLoading(false)
      })
  }, [dispatch, init, navigate, t])

  const handleTotpVerify = async () => {
    if (!challengeId) return
    const values = (await totpForm.validateFields()) as { code: string }
    setError(null)
    try {
      const res = await verifyTotpLogin({ challenge_id: challengeId, code: values.code })
      if (res.access_token && res.refresh_token) {
        setTokens(res.access_token, res.refresh_token)
        dispatch(applyLoginResult(res))
      }
      if (res.user) {
        void dispatch(fetchUserMenus())
      } else {
        await dispatch(fetchCurrentUser()).unwrap().catch(() => undefined)
      }
      message.success(t('登录成功'))
      navigate('/dashboard', { replace: true })
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : t('验证码不正确，请重试'))
      throw err
    }
  }

  return (
    <AuthShell
      title={challengeId ? t('身份核验') : t('企业 SSO 登录')}
      subtitle={
        challengeId
          ? useRecoveryCode
            ? t('请输入一次性恢复码（如 ABCDE-FGHIJ-KLMNO）')
            : t('请输入身份验证器中的 6 位动态码')
          : t('正在完成外部身份源认证…')
      }
    >
      {loading && (
        <div style={{ textAlign: 'center', padding: '32px 0' }}>
          <Spin size="large" />
        </div>
      )}

      {!loading && error && (
        <Alert type="error" showIcon title={error} style={{ marginBottom: 16 }} />
      )}

      {!loading && challengeId && (
        <Form form={totpForm} size="large" className="login-form" requiredMark={false}>
          <Form.Item
            name="code"
            rules={[{ required: true, message: useRecoveryCode ? t('请输入恢复码') : t('请输入 6 位验证码') }]}
          >
            <Input
              placeholder={useRecoveryCode ? 'XXXXX-XXXXX-XXXXX' : '······'}
              maxLength={useRecoveryCode ? 24 : 6}
              aria-label={useRecoveryCode ? t('恢复码') : t('6 位动态验证码')}
            />
          </Form.Item>
          <Form.Item className="login-submit-item">
            <GlassActionButton
              type="submit"
              size="lg"
              material="tinted"
              className="bg-blue-600 text-white dark:bg-indigo-600"
              pendingLabel={t('验证中')}
              successLabel={t('已验证')}
              onAction={handleTotpVerify}
            >
              {t('验 证')}
            </GlassActionButton>
          </Form.Item>
          <Button
            type="link"
            block
            className="login-back-link"
            onClick={() => {
              setUseRecoveryCode((v) => !v)
              totpForm.resetFields()
            }}
          >
            {useRecoveryCode ? t('改用 6 位动态验证码') : t('无法访问验证器？改用恢复码')}
          </Button>
        </Form>
      )}

      <div className="login-form-links">
        <Link to="/login" className="login-back-link">
          {t('返回登录')}
        </Link>
      </div>
    </AuthShell>
  )
}
