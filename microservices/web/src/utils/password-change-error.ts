import { isAxiosError } from 'axios'
import type { TFunction } from 'i18next'
import { passwordPolicyHint } from './password-policy'

type PasswordError = { field?: 'old_password' | 'new_password'; message: string }

export function passwordChangeError(error: unknown, t: TFunction): PasswordError {
  const body = isAxiosError<{ error_code?: string; message?: string }>(error) ? error.response?.data : undefined
  switch (body?.error_code) {
    case 'AUTH_OLD_PASSWORD_INCORRECT':
      return { field: 'old_password', message: t('当前密码不正确') }
    case 'AUTH_PASSWORD_RECENTLY_USED':
      return { field: 'new_password', message: t('这个密码近期使用过，请选择不同的新密码。') }
    case 'AUTH_PASSWORD_VALIDATION_FAILED':
      return { field: 'new_password', message: t(passwordPolicyHint) }
    default:
      return { message: body?.message || (error instanceof Error && error.message) || t('密码修改失败') }
  }
}
