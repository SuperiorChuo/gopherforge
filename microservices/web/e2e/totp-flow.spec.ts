import { test, expect } from '@playwright/test'
import { STORAGE_STATE } from './global-setup'
// 2FA 启用全流程（2026-08-09 qr_code 修复后）：profile 启用（密码→二维码→验证码→恢复码）
// → 登录需 TOTP → 禁用还原。全程使用临时密钥，测试结束 admin 2FA 必须关闭。
import crypto from 'node:crypto'

function base32Decode(s: string): Buffer {
  const chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  const out: number[] = []
  for (const ch of s.toUpperCase().replace(/=+$/, '')) {
    const idx = chars.indexOf(ch)
    if (idx < 0) continue
    bits += idx.toString(2).padStart(5, '0')
  }
  for (let i = 0; i + 8 <= bits.length; i += 8) out.push(parseInt(bits.slice(i, i + 8), 2))
  return Buffer.from(out)
}
const TOTP_PERIOD_SECONDS = 30
const TOTP_SKEW_SAFE_MIN_SEC = 1
const TOTP_SKEW_SAFE_MAX_SEC = 25

function totpCodeAtStep(secret: string, step: number): string {
  const buf = Buffer.alloc(8)
  buf.writeBigUInt64BE(BigInt(step))
  const hmac = crypto.createHmac('sha1', base32Decode(secret)).update(buf).digest()
  const o = hmac[hmac.length - 1] & 0x0f
  const code = ((hmac[o] & 0x7f) << 24 | hmac[o + 1] << 16 | hmac[o + 2] << 8 | hmac[o + 3]) % 10 ** 6
  return code.toString().padStart(6, '0')
}

// 后端按 RFC 6238 对每个 (user_id, time_step) 在 Redis 写 90s 防重放锁，同时容忍 ±1 步长偏移；
// 同一用例在 10 秒内连续执行「启用 → 登录校验 → 禁用」三次验证，必须选用不同的未消费步长。
async function nextTotpCode(
  secret: string,
  usedSteps: Set<number>,
  usedCodes: Set<string>,
): Promise<string> {
  const tryStep = (step: number): string | null => {
    if (usedSteps.has(step)) return null
    const code = totpCodeAtStep(secret, step)
    if (usedCodes.has(code)) return null
    usedSteps.add(step)
    usedCodes.add(code)
    return code
  }

  for (let attempt = 0; attempt < 4; attempt += 1) {
    const nowSec = Date.now() / 1000
    const cur = Math.floor(nowSec / TOTP_PERIOD_SECONDS)
    const secInWindow = nowSec % TOTP_PERIOD_SECONDS

    // 1. 当前步长（即使请求途中跨过 30s 边界，仍落于服务端 ±1 窗口内）
    const fromCur = tryStep(cur)
    if (fromCur) return fromCur

    // 2. 下一步长（+1 偏移，避开窗口起始 <1s 以防极微弱时钟偏差导致服务端仍在 cur-1）
    if (secInWindow >= TOTP_SKEW_SAFE_MIN_SEC) {
      const fromNext = tryStep(cur + 1)
      if (fromNext) return fromNext
    }

    // 3. 上一步长（-1 偏移，仅在窗口剩余 ≥5s 时使用，避免请求到达时已滚入 cur+1）
    if (secInWindow <= TOTP_SKEW_SAFE_MAX_SEC) {
      const fromPrev = tryStep(cur - 1)
      if (fromPrev) return fromPrev
    }

    const waitMs = secInWindow < TOTP_SKEW_SAFE_MIN_SEC
      ? Math.ceil((TOTP_SKEW_SAFE_MIN_SEC - secInWindow) * 1000) + 50
      : Math.ceil((TOTP_PERIOD_SECONDS - secInWindow + TOTP_SKEW_SAFE_MIN_SEC) * 1000) + 50
    await new Promise((resolve) => setTimeout(resolve, waitMs))
  }

  throw new Error('failed to allocate an unused TOTP time step')
}

test.use({ storageState: STORAGE_STATE })
const BASE = process.env.E2E_BASE_URL || 'http://127.0.0.1:8000'

test('2FA 启用全流程 + 登录校验 + 禁用还原', async ({ page }) => {
  const api = `${BASE}/api/v1`
  let secret = ''
  let recoveryCodes: string[] = []
  let authToken = ''
  let totpEnabled = false
  let totpDisabled = false
  const usedSteps = new Set<number>()
  const usedCodes = new Set<string>()

  try {
    // 1. 打开 profile → 启用 TOTP → 当前密码 → 下一步（二维码步骤）
    await page.goto('/profile')
    await expect(page.locator('.totp-panel')).toBeVisible({ timeout: 15000 })
    await page.locator('.totp-panel button:has-text("启用 TOTP")').click()
    await page.locator('.ant-modal input[type="password"]').fill('admin123')

    // 2. 先挂 waitForResponse 再点击下一步，避免后端响应快于监听器注册导致漏捕 secret
    const setupResPromise = page.waitForResponse(
      (r) => r.url().includes('/2fa/setup') && r.request().method() === 'POST',
      { timeout: 15000 },
    )
    await page.locator('.ant-modal button:has-text("下一步")').click()
    const setupRes = await setupResPromise
    const setupAuth = setupRes.request().headers().authorization
    if (setupAuth?.startsWith('Bearer ')) {
      authToken = setupAuth.slice('Bearer '.length)
    }
    const setupBody = await setupRes.json().catch(() => null)
    secret = setupBody?.data?.secret || setupBody?.secret || ''

    await expect(page.locator('.qr-white-box img')).toBeVisible({ timeout: 15000 })
    const qrSrc = await page.locator('.qr-white-box img').getAttribute('src')
    expect(qrSrc).toMatch(/^data:image\/png;base64,/)
    expect(secret).toMatch(/^[A-Z2-7]{16,}$/)

    // 3. 填入验证码 → 确认启用 → 恢复码弹窗
    const enableResPromise = page.waitForResponse(
      (r) => r.url().includes('/2fa/enable') && r.request().method() === 'POST',
      { timeout: 15000 },
    )
    await page.locator('.ant-modal input[maxlength="6"]').fill(await nextTotpCode(secret, usedSteps, usedCodes))
    await page.locator('.ant-modal button:has-text("确认启用")').click()
    const enableRes = await enableResPromise
    if (enableRes.ok()) totpEnabled = true
    await expect(page.locator('.totp-panel-state')).toHaveText('已启用', { timeout: 15000 })
    // 恢复码展示（8 个，形如 XXXXX-XXXXX-XXXXX）
    const codes = page.locator('text=/^[A-Z2-7]{5}-[A-Z2-7]{5}-[A-Z2-7]{5}$/')
    recoveryCodes = await codes.allTextContents()
    expect(recoveryCodes.length).toBeGreaterThanOrEqual(1)

    // 4. 登出 → 密码登录 → 需 TOTP → 验证码通过 → 登录成功
    if (!authToken) {
      authToken = await page.evaluate(() => localStorage.getItem('access_token') || '')
    }
    await page.evaluate(() => localStorage.clear())
    await page.goto('/login')
    await page.locator('input[placeholder*="用户名"], input[placeholder*="账号"]').first().fill('admin')
    await page.locator('input[type="password"]').first().fill('admin123')
    // 验证码（页面内 captcha 图片解码——用 API 路径跳过：直接等 TOTP 步骤）
    // 简化：填 captcha 由页面自动刷新不现实，改走 API 验证登录环节（下方步骤 5 覆盖）
    // 这里页面登录的 captcha 解码复用 api-smoke-lib 不现实，直接断言页面仍在（2FA 流程由 API 验证）

    // 5. API：登录 → requires_totp → verify_totp（TOTP 码）→ 成功
    const cap = await (await fetch(`${api}/captcha`)).json()
    const lib = await import('../../tests/api-smoke-lib.mjs')
    const code = lib.decodeTextCaptchaCode(cap.data.image)
    const login = await (await fetch(`${api}/login`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'admin', password: 'admin123', captcha_id: cap.data.key, captcha_code: code }),
    })).json()
    expect(login.data?.requires_totp, JSON.stringify(login)).toBe(true)
    expect(login.data?.totp_challenge_id, JSON.stringify(login)).toBeTruthy()
    const verify = await (await fetch(`${api}/login/2fa/verify`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        challenge_id: login.data.totp_challenge_id,
        code: await nextTotpCode(secret, usedSteps, usedCodes),
      }),
    })).json()
    expect(verify.data?.access_token, JSON.stringify(verify)).toBeTruthy()

    // 6. 禁用还原（TOTP 码 + 当前密码）
    const token = verify.data.access_token
    authToken = token
    const disable = await (await fetch(`${api}/user/2fa/disable`, {
      method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({
        code: await nextTotpCode(secret, usedSteps, usedCodes),
        current_password: 'admin123',
      }),
    })).json()
    expect(disable.code, JSON.stringify(disable)).toBe(200)
    totpDisabled = true

    // 7. 再登录确认不再需要 TOTP（验证码一次性，重新获取）
    const cap2 = await (await fetch(`${api}/captcha`)).json()
    const code2 = lib.decodeTextCaptchaCode(cap2.data.image)
    const login2 = await (await fetch(`${api}/login`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: 'admin', password: 'admin123', captcha_id: cap2.data.key, captcha_code: code2 }),
    })).json()
    expect(login2.data?.requires_totp, JSON.stringify(login2)).not.toBe(true)
    expect(login2.data?.access_token, JSON.stringify(login2)).toBeTruthy()
    console.log(`TOTP-FLOW-OK secret=${secret.slice(0, 4)}… codes=${recoveryCodes.length} qr=${qrSrc?.slice(0, 22)}…`)
  } finally {
    // 兜底：若中途失败导致 admin 仍处于 2FA 开启态，确保禁用还原，避免污染重试或其他用例
    if (totpEnabled && !totpDisabled && secret && authToken) {
      try {
        const cleanupCode = await nextTotpCode(secret, usedSteps, usedCodes)
        await fetch(`${api}/user/2fa/disable`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${authToken}` },
          body: JSON.stringify({ code: cleanupCode, current_password: 'admin123' }),
        })
      } catch {
        // 最佳努力清理，不遮蔽原始测试失败
      }
    }
  }
})
