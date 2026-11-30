const utf8 = new TextEncoder()

/** Mirrors auth.ValidatePasswordStrength, including Go's UTF-8 byte length. */
export function meetsPasswordPolicy(value: string): boolean {
  const length = utf8.encode(value).length
  return length >= 8 && length <= 32 && /[A-Z]/.test(value) && /[a-z]/.test(value) && /[0-9]/.test(value)
}
