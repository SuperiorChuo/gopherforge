import { lazy, Suspense, useRef, useState, type FormEvent } from 'react'
import { Form, Input, Modal } from 'antd'
import { useTranslation } from 'react-i18next'
import { useStore } from 'react-redux'
import { changePassword } from '@/api/auth'
import { useAppDispatch, useAppSelector } from '@/hooks/store'
import type { RootState } from '@/store'
import { requiredPasswordChanged } from '@/store/slices/authSlice'
import type { ChangePasswordRequest } from '@/types'
import { message } from '@/utils/feedback'
import { passwordPolicyHint, passwordPolicyRule } from '@/utils/password-policy'
import { passwordChangeError } from '@/utils/password-change-error'

// 桌面端使用 AntD Modal，无需下载 174KB liquid-glass 分包；仅移动端按需使用（MobileLayout 已预加载）。
const LazyGlassActionButton = lazy(() =>
  import('@/components/liquid-glass').then((mod) => ({ default: mod.GlassActionButton })),
)

export default function RequiredPasswordChange({ mobile = false }: { mobile?: boolean }) {
  const userRevision = useAppSelector((state) => state.auth.userRevision)
  return <PasswordChangeForm key={userRevision} userRevision={userRevision} mobile={mobile} />
}

function PasswordChangeForm({ userRevision, mobile }: { userRevision: number; mobile: boolean }) {
  const { t } = useTranslation()
  const dispatch = useAppDispatch()
  const store = useStore<RootState>()
  const [form] = Form.useForm()
  const [submitting, setSubmitting] = useState(false)
  const inFlight = useRef(false)
  const submitWrapRef = useRef<HTMLDivElement>(null)
  const clickedSubmitRef = useRef(false)
  const passwordRule = t(passwordPolicyHint)

  async function submit(values: ChangePasswordRequest): Promise<boolean> {
    if (inFlight.current) return false
    inFlight.current = true
    setSubmitting(true)
    try {
      await changePassword({ old_password: values.old_password, new_password: values.new_password }, { silent: true })
      if (store.getState().auth.userRevision !== userRevision) return true
      dispatch(requiredPasswordChanged(userRevision))
      message.success(t('密码修改成功'))
      return true
    } catch (error) {
      if (store.getState().auth.userRevision !== userRevision) return false
      const failure = passwordChangeError(error, t)
      if (failure.field) form.setFields([{ name: failure.field, errors: [failure.message] }])
      else message.error(failure.message)
      return false
    } finally {
      inFlight.current = false
      setSubmitting(false)
    }
  }

  function handleMobileSubmitCapture(event: FormEvent<HTMLDivElement>) {
    event.preventDefault()
    event.stopPropagation()
    if (clickedSubmitRef.current) {
      clickedSubmitRef.current = false
      return
    }
    submitWrapRef.current?.querySelector<HTMLButtonElement>('button[type="submit"]')?.click()
  }

  async function handleMobileAction() {
    clickedSubmitRef.current = true
    window.setTimeout(() => {
      clickedSubmitRef.current = false
    }, 0)
    const values = (await form.validateFields()) as ChangePasswordRequest
    const ok = await submit(values)
    if (!ok) throw new Error('password-change-failed')
  }

  const fields = (
    <Form
      name="required-password-change"
      form={form}
      layout="vertical"
      onFinish={mobile ? undefined : (values) => { void submit(values) }}
      style={mobile ? undefined : { marginTop: 16 }}
    >
      <Form.Item name="old_password" label={t('当前密码')} rules={[{ required: true, message: t('请输入当前密码') }]}>
        <Input.Password autoComplete="current-password" />
      </Form.Item>
      <Form.Item
        name="new_password"
        label={t('新密码')}
        tooltip={passwordRule}
        rules={[
          { required: true, message: t('请输入新密码') },
          passwordPolicyRule(passwordRule),
        ]}
      >
        <Input.Password autoComplete="new-password" />
      </Form.Item>
      <Form.Item
        name="confirm_password"
        label={t('确认新密码')}
        dependencies={['new_password']}
        rules={[
          { required: true, message: t('请确认新密码') },
          ({ getFieldValue }) => ({
            validator(_, value) {
              if (!value || getFieldValue('new_password') === value) return Promise.resolve()
              return Promise.reject(new Error(t('两次输入的密码不一致')))
            },
          }),
        ]}
      >
        <Input.Password autoComplete="new-password" />
      </Form.Item>
      {mobile && (
        <div ref={submitWrapRef} className="mt-2">
          <Suspense fallback={null}>
            <LazyGlassActionButton
              type="submit"
              size="md"
              material="tinted"
              className="w-full justify-center bg-blue-600 text-white dark:bg-indigo-600"
              disabled={submitting}
              pendingLabel={t('保存中')}
              successLabel={t('已保存')}
              resetAfter={1600}
              onAction={handleMobileAction}
            >
              {t('确认修改')}
            </LazyGlassActionButton>
          </Suspense>
        </div>
      )}
    </Form>
  )

  if (mobile) {
    return (
      <div className="m-app-blocked">
        <div className="m-app-glow" aria-hidden="true" />
        <div className="m-force-card" onSubmitCapture={handleMobileSubmitCapture}>
          <h2>{t('首次登录请修改密码')}</h2>
          <p>{t('修改后即可进入移动控制台')}</p>
          {fields}
        </div>
      </div>
    )
  }
  return (
    <Modal
      title={t('首次登录请修改密码')}
      open
      onOk={() => form.submit()}
      confirmLoading={submitting}
      closable={false}
      maskClosable={false}
      keyboard={false}
      okText={t('确认修改')}
      cancelButtonProps={{ style: { display: 'none' } }}
    >
      {fields}
    </Modal>
  )
}
