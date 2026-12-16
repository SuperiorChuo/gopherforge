import { useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { changePassword } from '@/api/auth'
import { GlassActionButton, GlassButton } from '@/components/liquid-glass'
import { meetsPasswordPolicy, passwordPolicyHint } from '@/utils/password-policy'
import { passwordChangeError } from '@/utils/password-change-error'
import { message } from '@/utils/feedback'
import { MOBILE_GLASS_SECONDARY } from '../nav'

export default function MobilePasswordPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [oldPassword, setOldPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const submitWrapRef = useRef<HTMLDivElement>(null)
  const clickedSubmitRef = useRef(false)

  const handleSubmit = async () => {
    if (!oldPassword) {
      message.error(t('请输入当前密码'))
      throw new Error('validation')
    }
    if (!meetsPasswordPolicy(newPassword)) {
      message.error(t(passwordPolicyHint))
      throw new Error('validation')
    }
    if (newPassword !== confirmPassword) {
      message.error(t('两次输入的密码不一致'))
      throw new Error('validation')
    }
    setSubmitting(true)
    try {
      await changePassword({ old_password: oldPassword, new_password: newPassword }, { silent: true })
      message.success(t('密码修改成功'))
      setOldPassword('')
      setNewPassword('')
      setConfirmPassword('')
      navigate('/m/me', { replace: true })
    } catch (err) {
      message.error(passwordChangeError(err, t).message)
      throw err
    } finally {
      setSubmitting(false)
    }
  }

  const handleFormSubmit = (event: FormEvent) => {
    event.preventDefault()
    if (clickedSubmitRef.current) {
      clickedSubmitRef.current = false
      return
    }
    submitWrapRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')?.click()
  }

  const handleAction = async () => {
    clickedSubmitRef.current = true
    window.setTimeout(() => {
      clickedSubmitRef.current = false
    }, 0)
    await handleSubmit()
  }

  return (
    <main className="m-page">
      <form className="m-sheet-card is-static" onSubmit={handleFormSubmit}>
        <h3>{t('修改密码')}</h3>
        <p className="m-meta">{t(passwordPolicyHint)}</p>
        <label className="m-field">
          <span>{t('当前密码')}</span>
          <input
            className="m-input"
            type="password"
            autoComplete="current-password"
            value={oldPassword}
            onChange={(e) => setOldPassword(e.target.value)}
          />
        </label>
        <label className="m-field">
          <span>{t('新密码')}</span>
          <input
            className="m-input"
            type="password"
            autoComplete="new-password"
            value={newPassword}
            onChange={(e) => setNewPassword(e.target.value)}
          />
        </label>
        <label className="m-field">
          <span>{t('确认新密码')}</span>
          <input
            className="m-input"
            type="password"
            autoComplete="new-password"
            value={confirmPassword}
            onChange={(e) => setConfirmPassword(e.target.value)}
          />
        </label>
        <div ref={submitWrapRef} className="m-actions items-center">
          <GlassActionButton
            type="submit"
            size="md"
            material="tinted"
            className="bg-blue-600 text-white dark:bg-indigo-600"
            disabled={submitting}
            pendingLabel={t('保存中')}
            successLabel={t('已保存')}
            resetAfter={1600}
            onAction={handleAction}
          >
            {t('确认修改')}
          </GlassActionButton>
          <GlassButton
            size="md"
            material="tinted"
            className={MOBILE_GLASS_SECONDARY}
            onClick={() => navigate('/m/me')}
          >
            {t('取消')}
          </GlassButton>
        </div>
      </form>
    </main>
  )
}
