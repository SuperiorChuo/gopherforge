import { useRef, useState } from 'react'
import { Button, Form, Input, Modal } from 'antd'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { useStore } from 'react-redux'
import { changePassword } from '@/api/auth'
import { useAppDispatch, useAppSelector } from '@/hooks/store'
import type { RootState } from '@/store'
import { requiredPasswordChanged } from '@/store/slices/authSlice'
import type { ChangePasswordRequest } from '@/types'
import { message } from '@/utils/feedback'
import { meetsPasswordPolicy } from '@/utils/password-policy'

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
  const passwordRule = t('新密码须为 8–32 个 UTF-8 字节，且包含英文大写字母、小写字母和数字。')

  async function submit(values: ChangePasswordRequest) {
    if (inFlight.current) return
    inFlight.current = true
    setSubmitting(true)
    try {
      await changePassword({ old_password: values.old_password, new_password: values.new_password }, { silent: true })
      if (store.getState().auth.userRevision !== userRevision) return
      dispatch(requiredPasswordChanged(userRevision))
      message.success(t('密码修改成功'))
    } catch (error) {
      if (store.getState().auth.userRevision !== userRevision) return
      const body = isAxiosError<{ error_code?: string; message?: string }>(error) ? error.response?.data : undefined
      switch (body?.error_code) {
        case 'AUTH_OLD_PASSWORD_INCORRECT':
          form.setFields([{ name: 'old_password', errors: [t('当前密码不正确')] }])
          break
        case 'AUTH_PASSWORD_RECENTLY_USED':
          form.setFields([{ name: 'new_password', errors: [t('这个密码近期使用过，请选择不同的新密码。')] }])
          break
        case 'AUTH_PASSWORD_VALIDATION_FAILED':
          form.setFields([{ name: 'new_password', errors: [passwordRule] }])
          break
        default:
          message.error(body?.message || (error instanceof Error && error.message) || t('密码修改失败'))
      }
    } finally {
      inFlight.current = false
      setSubmitting(false)
    }
  }

  const fields = (
    <Form
      name="required-password-change"
      form={form}
      layout="vertical"
      onFinish={submit}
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
          {
            validator(_, value) {
              if (!value || meetsPasswordPolicy(value)) return Promise.resolve()
              return Promise.reject(new Error(passwordRule))
            },
          },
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
      {mobile && <Button type="primary" htmlType="submit" loading={submitting} block>{t('确认修改')}</Button>}
    </Form>
  )

  if (mobile) {
    return (
      <div className="m-app-blocked">
        <div className="m-force-card">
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
