const utf8 = new TextEncoder()

export const passwordPolicyHint = '新密码须为 8–128 个 UTF-8 字节，且包含英文大写字母、小写字母和数字。'

/** Mirrors auth.ValidatePasswordStrength, including Go's UTF-8 byte length. */
export function meetsPasswordPolicy(value: string): boolean {
  const length = utf8.encode(value).length
  return length >= 8 && length <= 128 && /[A-Z]/.test(value) && /[a-z]/.test(value) && /[0-9]/.test(value)
}

export function passwordPolicyRule(message: string) {
  return {
    async validator(_: unknown, value?: string) {
      if (value && !meetsPasswordPolicy(value)) throw new Error(message)
    },
  }
}
