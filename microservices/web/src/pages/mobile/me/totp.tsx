import { useRef, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { generateTotpSetup, regenerateTotpRecoveryCodes } from '@/api/auth'
import { GlassActionButton, GlassButton } from '@/components/liquid-glass'
import { useAppDispatch, useAppSelector } from '@/hooks/store'
import { changeTotpStatus } from '@/store/slices/authSlice'
import { copyToClipboard } from '@/utils/clipboard'
import { message } from '@/utils/feedback'
import { MOBILE_GLASS_SECONDARY } from '../nav'

type Mode = 'idle' | 'enable' | 'disable' | 'regen'

export default function MobileTotpPage() {
  const { t } = useTranslation()
  const dispatch = useAppDispatch()
  const enabled = !!useAppSelector((s) => s.auth.userInfo)?.totp_enabled
  const [mode, setMode] = useState<Mode>('idle')
  const [step, setStep] = useState(0)
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [qrCode, setQrCode] = useState('')
  const [totpSecret, setTotpSecret] = useState('')
  const [otpAuthUrl, setOtpAuthUrl] = useState('')
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const submitWrapRef = useRef<HTMLDivElement>(null)
  const clickedSubmitRef = useRef(false)

  const resetForm = () => {
    setPassword('')
    setCode('')
    setQrCode('')
    setTotpSecret('')
    setOtpAuthUrl('')
    setStep(0)
    setMode('idle')
  }

  const handleFormSubmit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (clickedSubmitRef.current) {
      clickedSubmitRef.current = false
      return
    }
    submitWrapRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')?.click()
  }

  const runAction = async (fn: () => Promise<void>) => {
    clickedSubmitRef.current = true
    window.setTimeout(() => {
      clickedSubmitRef.current = false
    }, 0)
    await fn()
  }

  const handleEnableNext = async () => {
    if (!password) {
      message.error(t('请输入当前密码'))
      throw new Error('validation')
    }
    setSubmitting(true)
    try {
      const res = await generateTotpSetup({ current_password: password }) as {
        qr_code?: string
        secret?: string
        otp_auth_url?: string
      }
      setQrCode(String(res.qr_code ?? ''))
      setTotpSecret(String(res.secret ?? ''))
      setOtpAuthUrl(String(res.otp_auth_url ?? ''))
      setStep(1)
    } catch (err) {
      message.error(t('获取二维码失败'))
      throw err
    } finally {
      setSubmitting(false)
    }
  }

  const handleEnableConfirm = async () => {
    if (!code) {
      message.error(t('请输入 6 位验证码'))
      throw new Error('validation')
    }
    setSubmitting(true)
    try {
      const result = await dispatch(changeTotpStatus(true, { code, current_password: password }))
      if (!result) throw new Error('verify-failed')
      message.success(t('TOTP 已启用'))
      resetForm()
      if (result.recoveryCodes.length) setRecoveryCodes(result.recoveryCodes)
    } catch (err) {
      message.error(t('验证失败'))
      throw err
    } finally {
      setSubmitting(false)
    }
  }

  const handleDisable = async () => {
    if (!password || !code) {
      message.error(t('请输入验证码'))
      throw new Error('validation')
    }
    setSubmitting(true)
    try {
      const result = await dispatch(changeTotpStatus(false, { code, current_password: password }))
      if (!result) throw new Error('disable-failed')
      message.success(t('TOTP 已禁用'))
      resetForm()
    } catch (err) {
      message.error(t('操作失败'))
      throw err
    } finally {
      setSubmitting(false)
    }
  }

  const handleRegen = async () => {
    if (!password || !code) {
      message.error(t('请输入验证码'))
      throw new Error('validation')
    }
    setSubmitting(true)
    try {
      const res = await regenerateTotpRecoveryCodes({ code, current_password: password }) as { recovery_codes?: string[] } | null
      resetForm()
      if (res?.recovery_codes?.length) {
        setRecoveryCodes(res.recovery_codes)
      } else {
        message.success(t('恢复码已重新生成'))
      }
    } catch (err) {
      message.error(t('操作失败，请检查验证码和密码'))
      throw err
    } finally {
      setSubmitting(false)
    }
  }

  const copyCodes = async () => {
    if (!recoveryCodes) return
    const ok = await copyToClipboard(recoveryCodes.join('\n'))
    if (ok) message.success(t('已复制到剪贴板'))
    else message.error(t('复制失败，请手动选择复制'))
  }

  return (
    <main className="m-page">
      <article className="m-sheet-card is-static">
        <div className="m-row-top" style={{ marginBottom: 8 }}>
          <span className={`m-pill ${enabled ? 'is-ok' : ''}`}>
            {t('当前状态')} · {enabled ? t('已开启') : t('未开启')}
          </span>
        </div>
        <p className="m-meta">
          {enabled
            ? t('登录时需要输入 Authenticator 动态验证码，账号受两步验证保护。')
            : t('启用后，登录除密码外还需验证器动态验证码，可有效防止密码泄露带来的风险。')}
        </p>
        {mode === 'idle' && !recoveryCodes ? (
          <div className="m-actions items-center">
            {enabled ? (
              <>
                <GlassButton
                  size="md"
                  material="tinted"
                  className="bg-red-600 text-white dark:bg-rose-600"
                  onClick={() => setMode('disable')}
                >
                  {t('禁用 TOTP')}
                </GlassButton>
                <GlassButton
                  size="md"
                  material="tinted"
                  className={MOBILE_GLASS_SECONDARY}
                  onClick={() => setMode('regen')}
                >
                  {t('重新生成恢复码')}
                </GlassButton>
              </>
            ) : (
              <GlassButton
                size="md"
                material="tinted"
                className="bg-blue-600 text-white dark:bg-indigo-600"
                onClick={() => setMode('enable')}
              >
                {t('启用 TOTP')}
              </GlassButton>
            )}
          </div>
        ) : null}
      </article>

      {mode === 'enable' && (
        <form
          className="m-sheet-card is-static"
          onSubmit={handleFormSubmit}
        >
          <h3>{step === 0 ? t('验证身份') : t('扫描二维码')}</h3>
          {step === 0 ? (
            <label className="m-field">
              <span>{t('当前密码')}</span>
              <input
                className="m-input"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </label>
          ) : (
            <>
              {qrCode ? (
                <div className="m-qr-box">
                  <img src={qrCode} alt={t('TOTP 二维码')} width={200} height={200} />
                </div>
              ) : null}
              {totpSecret ? (
                <div className="m-field" style={{ gap: 6 }}>
                  <span>{t('手动密钥（手机端可直接复制添加）')}</span>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                    <code style={{ fontSize: 13, wordBreak: 'break-all', userSelect: 'all' }}>{totpSecret}</code>
                    <GlassButton
                      size="sm"
                      material="tinted"
                      className={MOBILE_GLASS_SECONDARY}
                      onClick={async () => {
                        const ok = await copyToClipboard(totpSecret)
                        if (ok) message.success(t('密钥已复制'))
                        else message.error(t('复制失败，请手动选择复制'))
                      }}
                    >
                      {t('复制密钥')}
                    </GlassButton>
                    {otpAuthUrl ? (
                      <a href={otpAuthUrl} style={{ fontSize: 13, textDecoration: 'underline' }}>
                        {t('打开验证器')}
                      </a>
                    ) : null}
                  </div>
                </div>
              ) : null}
              <label className="m-field">
                <span>{t('验证码')}</span>
                <input
                  className="m-input"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  maxLength={6}
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                />
              </label>
            </>
          )}
          <div ref={submitWrapRef} className="m-actions items-center">
            {step === 1 ? (
              <GlassButton
                size="md"
                material="tinted"
                className={MOBILE_GLASS_SECONDARY}
                onClick={() => setStep(0)}
              >
                {t('上一步')}
              </GlassButton>
            ) : (
              <GlassButton
                size="md"
                material="tinted"
                className={MOBILE_GLASS_SECONDARY}
                onClick={resetForm}
              >
                {t('取消')}
              </GlassButton>
            )}
            <GlassActionButton
              key={`enable-${step}`}
              type="submit"
              size="md"
              material="tinted"
              className="bg-blue-600 text-white dark:bg-indigo-600"
              disabled={submitting}
              pendingLabel={step === 0 ? t('验证中') : t('处理中')}
              onAction={() => runAction(step === 0 ? handleEnableNext : handleEnableConfirm)}
            >
              {step === 0 ? t('下一步') : t('确认启用')}
            </GlassActionButton>
          </div>
        </form>
      )}

      {mode === 'disable' && (
        <form className="m-sheet-card is-static" onSubmit={handleFormSubmit}>
          <h3>{t('禁用 TOTP')}</h3>
          <label className="m-field">
            <span>{t('TOTP 验证码')}</span>
            <input
              className="m-input"
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              value={code}
              onChange={(e) => setCode(e.target.value)}
            />
          </label>
          <label className="m-field">
            <span>{t('当前密码')}</span>
            <input
              className="m-input"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </label>
          <div ref={submitWrapRef} className="m-actions items-center">
            <GlassActionButton
              type="submit"
              size="md"
              material="tinted"
              className="bg-red-600 text-white dark:bg-rose-600"
              disabled={submitting}
              pendingLabel={t('处理中')}
              onAction={() => runAction(handleDisable)}
            >
              {t('确认关闭')}
            </GlassActionButton>
            <GlassButton
              size="md"
              material="tinted"
              className={MOBILE_GLASS_SECONDARY}
              onClick={resetForm}
            >
              {t('取消')}
            </GlassButton>
          </div>
        </form>
      )}

      {mode === 'regen' && (
        <form className="m-sheet-card is-static" onSubmit={handleFormSubmit}>
          <h3>{t('重新生成恢复码')}</h3>
          <p className="m-meta">{t('重新生成后，旧的恢复码将全部失效。')}</p>
          <label className="m-field">
            <span>{t('TOTP 验证码')}</span>
            <input
              className="m-input"
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              value={code}
              onChange={(e) => setCode(e.target.value)}
            />
          </label>
          <label className="m-field">
            <span>{t('当前密码')}</span>
            <input
              className="m-input"
              type="password"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </label>
          <div ref={submitWrapRef} className="m-actions items-center">
            <GlassActionButton
              type="submit"
              size="md"
              material="tinted"
              className="bg-blue-600 text-white dark:bg-indigo-600"
              disabled={submitting}
              pendingLabel={t('处理中')}
              onAction={() => runAction(handleRegen)}
            >
              {t('确认生成')}
            </GlassActionButton>
            <GlassButton
              size="md"
              material="tinted"
              className={MOBILE_GLASS_SECONDARY}
              onClick={resetForm}
            >
              {t('取消')}
            </GlassButton>
          </div>
        </form>
      )}

      {recoveryCodes && (
        <article className="m-sheet-card is-static">
          <h3>{t('请保存您的恢复码')}</h3>
          <p className="m-meta">{t('恢复码仅显示这一次。丢失验证器设备时，它是找回账号的唯一途径，请妥善离线保存。')}</p>
          <div className="m-code-grid">
            {recoveryCodes.map((item) => (
              <code key={item}>{item}</code>
            ))}
          </div>
          <div className="m-actions items-center">
            <GlassButton
              size="md"
              material="tinted"
              className="bg-blue-600 text-white dark:bg-indigo-600"
              onClick={() => void copyCodes()}
            >
              {t('复制全部')}
            </GlassButton>
            <GlassButton
              size="md"
              material="tinted"
              className={MOBILE_GLASS_SECONDARY}
              onClick={() => setRecoveryCodes(null)}
            >
              {t('我已保存')}
            </GlassButton>
          </div>
        </article>
      )}
    </main>
  )
}
