import assert from 'node:assert/strict'
import test from 'node:test'
import { meetsPasswordPolicy } from '../src/utils/password-policy.ts'

test('强制改密按 UTF-8 字节数及 ASCII 大小写和数字校验', () => {
  for (const valid of ['Ab1abcde', 'Aa1' + 'x'.repeat(29), 'Aa1中文', 'Aa1' + 'x'.repeat(125), 'Aa1' + '界'.repeat(41) + 'xy', 'Aa1' + '界'.repeat(9) + 'xy']) {
    assert.equal(meetsPasswordPolicy(valid), true, valid)
  }
  for (const invalid of ['Aa1abcd', '123456789', 'alllower1234', 'ALLUPPER1234', 'MixedCase', 'Aa1' + '界'.repeat(42), 'Aa1' + 'x'.repeat(126), 'Ａlower1234', 'MixedCase１']) {
    assert.equal(meetsPasswordPolicy(invalid), false, invalid)
  }
})
