import type { InviteInfo } from '@/api/system/invite'
import { menuTree } from './menus'
import { demoUser, settings } from './state'
import { DemoError, daysAgo, nextID, now, paged, unsupported, type DemoRoute } from './types'

const captchaSVG = () => {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="120" height="40"><rect width="120" height="40" fill="#eef4ff"/><text x="60" y="27" font-size="22" font-family="monospace" letter-spacing="6" text-anchor="middle" fill="#3b82f6">DEMO</text></svg>`
  return `data:image/svg+xml;base64,${btoa(svg)}`
}

const demoSsoPresets = [
  { provider_type: 'oidc', label: '通用 OIDC / OAuth2', issuer_url: '', auth_url: '', token_url: '', userinfo_url: '', jwks_url: '', scopes: 'openid profile email', icon: 'safety', supports_oidc: true },
  { provider_type: 'wecom', label: '企业微信', issuer_url: '', auth_url: 'https://login.work.weixin.qq.com/wwlogin/sso/login', token_url: 'https://qyapi.weixin.qq.com/cgi-bin/gettoken', userinfo_url: 'https://qyapi.weixin.qq.com/cgi-bin/auth/getuserinfo', jwks_url: '', scopes: 'snsapi_base', icon: 'wechat', supports_oidc: false },
  { provider_type: 'feishu', label: '飞书', issuer_url: '', auth_url: 'https://open.feishu.cn/open-apis/authen/v1/authorize', token_url: 'https://open.feishu.cn/open-apis/authen/v2/oauth/token', userinfo_url: 'https://open.feishu.cn/open-apis/authen/v1/user_info', jwks_url: '', scopes: 'contact:user.email:readonly', icon: 'send', supports_oidc: false },
  { provider_type: 'dingtalk', label: '钉钉', issuer_url: '', auth_url: 'https://login.dingtalk.com/oauth2/auth', token_url: 'https://api.dingtalk.com/v1.0/oauth2/userAccessToken', userinfo_url: 'https://api.dingtalk.com/v1.0/contact/users/me', jwks_url: '', scopes: 'openid corpid', icon: 'message', supports_oidc: false },
  { provider_type: 'github', label: 'GitHub', issuer_url: '', auth_url: 'https://github.com/login/oauth/authorize', token_url: 'https://github.com/login/oauth/access_token', userinfo_url: 'https://api.github.com/user', jwks_url: '', scopes: 'read:user user:email', icon: 'github', supports_oidc: false },
  { provider_type: 'google', label: 'Google', issuer_url: 'https://accounts.google.com', auth_url: 'https://accounts.google.com/o/oauth2/v2/auth', token_url: 'https://oauth2.googleapis.com/token', userinfo_url: 'https://openidconnect.googleapis.com/v1/userinfo', jwks_url: 'https://www.googleapis.com/oauth2/v3/certs', scopes: 'openid profile email', icon: 'global', supports_oidc: true },
  { provider_type: 'keycloak', label: 'Keycloak', issuer_url: '', auth_url: '', token_url: '', userinfo_url: '', jwks_url: '', scopes: 'openid profile email', icon: 'secured', supports_oidc: true },
  { provider_type: 'okta', label: 'Okta', issuer_url: '', auth_url: '', token_url: '', userinfo_url: '', jwks_url: '', scopes: 'openid profile email', icon: 'safety', supports_oidc: true },
]

const demoSsoProviders = [
  {
    id: 1,
    tenant_id: 1,
    slug: 'corp-okta',
    name: 'Okta 企业单点登录',
    provider_type: 'okta',
    enabled: true,
    issuer_url: 'https://corp.okta.com/oauth2/default',
    auth_url: 'https://corp.okta.com/oauth2/default/v1/authorize',
    token_url: 'https://corp.okta.com/oauth2/default/v1/token',
    userinfo_url: 'https://corp.okta.com/oauth2/default/v1/userinfo',
    jwks_url: 'https://corp.okta.com/oauth2/default/v1/keys',
    client_id: 'demo-okta-client-01',
    has_client_secret: true,
    scopes: 'openid profile email',
    jit_enabled: true,
    default_role_id: 2,
    role_mapping_json: { 'platform-admins': 1, devops: 2 } as Record<string, number>,
    icon: 'safety',
    sort_order: 1,
    created_at: daysAgo(15),
    updated_at: daysAgo(2),
  },
  {
    id: 2,
    tenant_id: 1,
    slug: 'feishu-corp',
    name: '飞书工作台',
    provider_type: 'feishu',
    enabled: true,
    issuer_url: '',
    auth_url: 'https://open.feishu.cn/open-apis/authen/v1/authorize',
    token_url: 'https://open.feishu.cn/open-apis/authen/v2/oauth/token',
    userinfo_url: 'https://open.feishu.cn/open-apis/authen/v1/user_info',
    jwks_url: '',
    client_id: 'cli_demo_feishu_99',
    has_client_secret: true,
    scopes: 'contact:user.email:readonly',
    jit_enabled: false,
    default_role_id: 3,
    role_mapping_json: {} as Record<string, number>,
    icon: 'send',
    sort_order: 2,
    created_at: daysAgo(8),
    updated_at: daysAgo(1),
  },
]

const demoOAuth2Consents = [
  {
    client_id: 'gak_cli_demo_01',
    client_name: 'GopherForge CLI',
    logo: '',
    description: '本地命令行工具与部署助手',
    scopes: ['openid', 'profile', 'email'],
    granted_at: daysAgo(12),
    updated_at: daysAgo(3),
    expires_at: daysAgo(-168),
    last_used_at: daysAgo(0, 1),
  },
  {
    client_id: 'gak_grafana_demo_02',
    client_name: 'Grafana 监控大盘',
    logo: '',
    description: '统一可观测性仪表板 OIDC 登录',
    scopes: ['openid', 'profile'],
    granted_at: daysAgo(25),
    updated_at: daysAgo(25),
    expires_at: daysAgo(-155),
    last_used_at: daysAgo(1, 5),
  },
]

const demoPATs = [
  {
    id: 1,
    name: 'CI/CD Pipeline',
    token_prefix: 'gf_pat_demo01',
    scopes: 'system:user:list,ai:agent:run',
    expires_at: daysAgo(-60) as string | null,
    last_used_at: daysAgo(0, 2) as string | null,
    last_used_ip: '10.0.12.8',
    revoked_at: null as string | null,
    created_at: daysAgo(10),
  },
]

const demoSessions = [
  { token_id: 'demo-session-current', ip: '127.0.0.1', location: '本地演示', browser: 'Chrome 126', os: 'macOS 14', login_time: now(), is_current: true },
  { token_id: 'demo-session-mobile', ip: '203.0.113.42', location: '广东 深圳', browser: 'Safari 17', os: 'iOS 18', login_time: daysAgo(1, 14), is_current: false },
]

const demoPasskeys = [
  {
    id: 1,
    name: 'MacBook Pro Touch ID',
    aaguid: '00000000-0000-0000-0000-000000000000',
    transports: ['internal', 'hybrid'],
    backup_eligible: true,
    backup_state: true,
    sign_count: 14,
    clone_warning: false,
    last_used_at: daysAgo(0, 1) as string | null,
    created_at: daysAgo(18),
  },
  {
    id: 2,
    name: 'YubiKey 5C NFC',
    aaguid: '2fc0579f-8113-47ea-b116-bb5a8db9202a',
    transports: ['usb', 'nfc'],
    backup_eligible: false,
    backup_state: false,
    sign_count: 7,
    clone_warning: false,
    last_used_at: daysAgo(3, 14) as string | null,
    created_at: daysAgo(35),
  },
]

const demoOAuth2Catalog = {
  scopes: ['openid', 'profile', 'email', 'offline_access', 'read:users', 'read:tickets'],
  grant_types: [
    'authorization_code',
    'refresh_token',
    'client_credentials',
    'urn:ietf:params:oauth:grant-type:device_code',
  ],
}

type DemoOAuth2Client = {
  id: number
  tenant_id: number
  client_id: string
  name: string
  logo: string
  description: string
  client_type: number
  redirect_uris: string[]
  scopes: string[]
  grant_types: string[]
  access_token_ttl: number
  refresh_token_ttl: number
  auto_approve: boolean
  status: number
  created_by: number
  access_token_format: 'opaque' | 'jwt'
  token_rate_per_minute: number
  created_at: string
  updated_at: string
}

const demoOAuth2Clients: DemoOAuth2Client[] = [
  {
    id: 1,
    tenant_id: 1,
    client_id: 'gak_portal_demo_01',
    name: '客户自助门户',
    logo: '',
    description: '外部客户门户单点登录与工单查询',
    client_type: 1,
    redirect_uris: ['https://portal.demo.example/oauth/callback'],
    scopes: ['openid', 'profile', 'email', 'read:tickets'],
    grant_types: ['authorization_code', 'refresh_token'],
    access_token_ttl: 3600,
    refresh_token_ttl: 2592000,
    auto_approve: false,
    status: 1,
    created_by: 1,
    access_token_format: 'opaque',
    token_rate_per_minute: 120,
    created_at: daysAgo(21),
    updated_at: daysAgo(4),
  },
  {
    id: 2,
    tenant_id: 1,
    client_id: 'gak_cli_demo_01',
    name: 'GopherForge CLI',
    logo: '',
    description: '本地命令行工具与部署助手（PKCE + 设备授权）',
    client_type: 2,
    redirect_uris: ['http://127.0.0.1:49200/callback'],
    scopes: ['openid', 'profile', 'offline_access'],
    grant_types: ['authorization_code', 'refresh_token', 'urn:ietf:params:oauth:grant-type:device_code'],
    access_token_ttl: 1800,
    refresh_token_ttl: 604800,
    auto_approve: true,
    status: 1,
    created_by: 1,
    access_token_format: 'jwt',
    token_rate_per_minute: 60,
    created_at: daysAgo(14),
    updated_at: daysAgo(2),
  },
]

const demoOAuth2Tokens = [
  {
    id: 1,
    tenant_id: 1,
    client_id: 'gak_portal_demo_01',
    user_id: 1,
    username: 'admin',
    scopes: ['openid', 'profile', 'email'],
    grant_type: 'authorization_code',
    expires_at: daysAgo(-1),
    revoked_at: null as string | null,
    created_at: daysAgo(0, 2),
  },
  {
    id: 2,
    tenant_id: 1,
    client_id: 'gak_cli_demo_01',
    user_id: 2,
    username: 'zhangsan',
    scopes: ['openid', 'profile'],
    grant_type: 'urn:ietf:params:oauth:grant-type:device_code',
    expires_at: daysAgo(-3),
    revoked_at: null as string | null,
    created_at: daysAgo(1, 9),
  },
]

const demoInvites: InviteInfo[] = [
  { id: 1, tenant_id: 1, role_id: 2, email: 'ops-new@example.com', expires_at: daysAgo(-7), created_at: daysAgo(1) },
  { id: 2, tenant_id: 1, role_id: 3, email: 'auditor@example.com', expires_at: daysAgo(-3), used_at: daysAgo(2), created_at: daysAgo(5) },
]

export const authRoutes: DemoRoute[] = [
  // 基础认证
  ['get', /^\/api\/v1\/captcha$/, () => ({ key: `demo-${Date.now()}`, type: 'image', image: captchaSVG(), width: 120, height: 40 })],
  ['post', /^\/api\/v1\/login$/, (_m, body) => ({
    access_token: 'test-demo-access-token',
    refresh_token: 'test-demo-refresh-token',
    user: { ...demoUser(), username: String(body.username || 'admin') || 'admin' },
  })],
  ['post', /^\/api\/v1\/login\/2fa\/verify$/, () => ({
    access_token: 'test-demo-access-token',
    refresh_token: 'test-demo-refresh-token',
    user: demoUser(),
  })],
  ['post', /^\/api\/v1\/register$/, (_m, body) => ({
    user: { ...demoUser(), username: String(body.username || 'demo_member'), email: String(body.email || 'member@example.com') },
  })],
  ['post', /^\/api\/v1\/refresh$/, () => ({ access_token: 'test-demo-access-token', refresh_token: 'test-demo-refresh-token' })],
  ['post', /^\/api\/v1\/logout$/, () => ({})],
  ['post', /^\/api\/v1\/password\/forgot$/, () => ({ message: '演示模式已模拟发送重置邮件' })],
  ['post', /^\/api\/v1\/password\/reset$/, () => ({ message: '演示模式密码重置成功' })],

  // Email / SMS OTP
  ['post', /^\/api\/v1\/auth\/otp\/send$/, () => ({ expires_in: 300, cooldown_seconds: 60 })],
  ['post', /^\/api\/v1\/auth\/otp\/login$/, () => ({
    access_token: 'test-demo-access-token',
    refresh_token: 'test-demo-refresh-token',
    user: demoUser(),
  })],
  ['post', /^\/api\/v1\/auth\/otp\/reset-password$/, () => ({})],

  // Passkey / WebAuthn
  ['get', /^\/api\/v1\/auth\/passkeys\/status$/, () => {
    const row = settings.find((s) => s.setting_key === 'security.webauthn')
    const enabled = row?.value_json && typeof row.value_json.enabled === 'boolean' ? row.value_json.enabled : true
    return { enabled }
  }],
  ['get', /^\/api\/v1\/auth\/passkeys$/, () => ({ list: [...demoPasskeys] })],
  ['post', /^\/api\/v1\/auth\/passkeys\/register\/begin$/, () => ({
    challenge_id: `demo-passkey-reg-${Date.now()}`,
    options: { publicKey: { challenge: 'ZGVtby1jaGFsbGVuZ2U', rp: { id: 'localhost', name: 'GopherForge' } } },
  })],
  ['post', /^\/api\/v1\/auth\/passkeys\/register\/finish$/, (_m, body) => {
    const item = {
      id: nextID(),
      name: String(body.name || 'Passkey'),
      aaguid: '00000000-0000-0000-0000-000000000000',
      transports: ['internal'],
      backup_eligible: true,
      backup_state: true,
      sign_count: 1,
      clone_warning: false,
      last_used_at: null as string | null,
      created_at: now(),
    }
    demoPasskeys.unshift(item)
    return item
  }],
  ['patch', /^\/api\/v1\/auth\/passkeys\/(\d+)$/, (m, body) => {
    const item = demoPasskeys.find((p) => p.id === Number(m[1]))
    if (!item) throw new DemoError(404, 'Passkey not found')
    item.name = String(body.name || item.name).trim()
    return { id: item.id, name: item.name }
  }],
  ['delete', /^\/api\/v1\/auth\/passkeys\/(\d+)$/, (m) => {
    const idx = demoPasskeys.findIndex((p) => p.id === Number(m[1]))
    if (idx >= 0) demoPasskeys.splice(idx, 1)
    return { deleted: true }
  }],
  ['post', /^\/api\/v1\/auth\/passkeys\/login\/begin$/, () => ({
    challenge_id: `demo-passkey-login-${Date.now()}`,
    options: { publicKey: { challenge: 'ZGVtby1jaGFsbGVuZ2U', rpId: 'localhost' } },
  })],
  ['post', /^\/api\/v1\/auth\/passkeys\/login\/finish$/, () => ({
    access_token: 'test-demo-access-token',
    refresh_token: 'test-demo-refresh-token',
    user: demoUser(),
  })],
  ['post', /^\/api\/v1\/auth\/passkeys\/2fa\/begin$/, () => ({
    ceremony_id: `demo-passkey-2fa-${Date.now()}`,
    options: { publicKey: { challenge: 'ZGVtby1jaGFsbGVuZ2U', rpId: 'localhost' } },
  })],
  ['post', /^\/api\/v1\/auth\/passkeys\/2fa\/finish$/, () => ({
    access_token: 'test-demo-access-token',
    refresh_token: 'test-demo-refresh-token',
    user: demoUser(),
  })],

  // Step-Up Verification
  ['get', /^\/api\/v1\/auth\/step-up\/methods$/, () => ({
    has_passkey: demoPasskeys.length > 0,
    has_totp: false,
    has_password: true,
    methods: demoPasskeys.length > 0 ? ['passkey', 'password'] : ['password'],
  })],
  ['post', /^\/api\/v1\/auth\/step-up\/verify$/, (_m, body) => ({
    step_up_token: `demo-step-up-token-${Date.now()}`,
    scope: String(body.scope || ''),
    method: 'password',
    expires_in: 120,
  })],
  ['post', /^\/api\/v1\/auth\/step-up\/passkey\/begin$/, () => ({
    ceremony_id: `demo-step-up-passkey-${Date.now()}`,
    options: { publicKey: { challenge: 'ZGVtby1jaGFsbGVuZ2U', rpId: 'localhost' } },
  })],
  ['post', /^\/api\/v1\/auth\/step-up\/passkey\/finish$/, () => ({
    step_up_token: `demo-step-up-passkey-token-${Date.now()}`,
    scope: 'demo',
    method: 'passkey',
    expires_in: 120,
  })],
  ['post', /^\/api\/v1\/auth\/step-up\/edge-cert-export$/, () => ({
    proof: `demo-edge-cert-proof-${Date.now()}`,
    step_up_proof: `demo-edge-cert-proof-${Date.now()}`,
    expires_in_seconds: 120,
  })],

  // Enterprise SSO Providers
  ['get', /^\/api\/v1\/auth\/sso\/providers$/, () => ({
    list: demoSsoProviders.filter((p) => p.enabled).map((p) => ({
      slug: p.slug,
      name: p.name,
      provider_type: p.provider_type,
      icon: p.icon,
      authorize_path: `/api/v1/auth/sso/${p.slug}/authorize`,
    })),
  })],
  ['get', /^\/api\/v1\/auth\/sso\/([^/]+)\/authorize$/, (m) => ({
    authorize_url: `/oauth/sso/callback?provider=${encodeURIComponent(m[1])}&code=demo-code&state=demo-state`,
    state: 'demo-state',
  })],
  ['get', /^\/api\/v1\/auth\/sso\/([^/]+)\/callback$/, () => ({
    access_token: 'test-demo-access-token',
    refresh_token: 'test-demo-refresh-token',
    user: demoUser(),
  })],
  ['get', /^\/api\/v1\/auth\/sso\/admin\/presets$/, () => ({ list: demoSsoPresets })],
  ['get', /^\/api\/v1\/auth\/sso\/admin\/providers$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = kw
      ? demoSsoProviders.filter((p) => p.name.toLowerCase().includes(kw) || p.slug.toLowerCase().includes(kw) || p.provider_type.toLowerCase().includes(kw))
      : demoSsoProviders
    return paged(filtered, q)
  }],
  ['post', /^\/api\/v1\/auth\/sso\/admin\/providers\/discover$/, (_m, body) => {
    const issuer = String(body.issuer_url || 'https://idp.demo.example').replace(/\/+$/, '')
    return {
      issuer_url: issuer,
      auth_url: `${issuer}/protocol/openid-connect/auth`,
      token_url: `${issuer}/protocol/openid-connect/token`,
      userinfo_url: `${issuer}/protocol/openid-connect/userinfo`,
      jwks_url: `${issuer}/protocol/openid-connect/certs`,
      scopes_supported: ['openid', 'profile', 'email', 'groups'],
    }
  }],
  ['post', /^\/api\/v1\/auth\/sso\/admin\/providers$/, (_m, body) => {
    const item = {
      id: nextID(),
      tenant_id: 1,
      slug: String(body.slug || `idp-${Date.now()}`),
      name: String(body.name || 'New SSO Provider'),
      provider_type: String(body.provider_type || 'oidc'),
      enabled: body.enabled !== false,
      issuer_url: String(body.issuer_url || ''),
      auth_url: String(body.auth_url || ''),
      token_url: String(body.token_url || ''),
      userinfo_url: String(body.userinfo_url || ''),
      jwks_url: String(body.jwks_url || ''),
      client_id: String(body.client_id || ''),
      has_client_secret: Boolean(body.client_secret),
      scopes: String(body.scopes || 'openid profile email'),
      jit_enabled: Boolean(body.jit_enabled),
      default_role_id: Number(body.default_role_id || 0),
      role_mapping_json: (body.role_mapping_json as Record<string, number>) || {},
      icon: String(body.icon || ''),
      sort_order: Number(body.sort_order || 0),
      created_at: now(),
      updated_at: now(),
    }
    demoSsoProviders.unshift(item)
    return item
  }],
  ['put', /^\/api\/v1\/auth\/sso\/admin\/providers\/(\d+)$/, (m, body) => {
    const idx = demoSsoProviders.findIndex((p) => p.id === Number(m[1]))
    if (idx < 0) throw new DemoError(404, 'SSO provider not found')
    const cur = demoSsoProviders[idx]
    const updated = {
      ...cur,
      ...body,
      has_client_secret: body.clear_client_secret ? false : (Boolean(body.client_secret) || cur.has_client_secret),
      updated_at: now(),
    }
    demoSsoProviders[idx] = updated
    return updated
  }],
  ['delete', /^\/api\/v1\/auth\/sso\/admin\/providers\/(\d+)$/, (m) => {
    const idx = demoSsoProviders.findIndex((p) => p.id === Number(m[1]))
    if (idx >= 0) demoSsoProviders.splice(idx, 1)
    return null
  }],

  // OAuth2 Consents / Clients / Tokens / Authorize / Device
  ['get', /^\/api\/v1\/auth\/oauth2\/consents$/, () => ({ list: [...demoOAuth2Consents] })],
  ['delete', /^\/api\/v1\/auth\/oauth2\/consents\/([^/]+)$/, (m) => {
    const cid = decodeURIComponent(m[1])
    const idx = demoOAuth2Consents.findIndex((c) => c.client_id === cid)
    if (idx >= 0) demoOAuth2Consents.splice(idx, 1)
    return null
  }],
  ['get', /^\/api\/v1\/oauth2\/catalog$/, () => demoOAuth2Catalog],
  ['get', /^\/api\/v1\/oauth2\/clients$/, (_m, _b, q) => {
    const kw = (q.get('keyword') || '').trim().toLowerCase()
    const filtered = kw
      ? demoOAuth2Clients.filter((c) => c.name.toLowerCase().includes(kw) || c.client_id.toLowerCase().includes(kw))
      : demoOAuth2Clients
    return paged(filtered, q)
  }],
  ['get', /^\/api\/v1\/oauth2\/clients\/(\d+)$/, (m) => {
    const item = demoOAuth2Clients.find((c) => c.id === Number(m[1]))
    if (!item) throw new DemoError(404, 'OAuth2 应用不存在')
    return item
  }],
  ['post', /^\/api\/v1\/oauth2\/clients$/, (_m, body) => {
    const id = nextID()
    const clientType = Number(body.client_type || 1)
    const client: DemoOAuth2Client = {
      id,
      tenant_id: 1,
      client_id: `gak_demo_${id}`,
      name: String(body.name || `演示应用 #${id}`),
      logo: String(body.logo || ''),
      description: String(body.description || ''),
      client_type: clientType,
      redirect_uris: Array.isArray(body.redirect_uris) ? body.redirect_uris.map(String) : [],
      scopes: Array.isArray(body.scopes) ? body.scopes.map(String) : ['profile'],
      grant_types: Array.isArray(body.grant_types) ? body.grant_types.map(String) : ['authorization_code'],
      access_token_ttl: Number(body.access_token_ttl || 3600),
      refresh_token_ttl: Number(body.refresh_token_ttl || 2592000),
      auto_approve: Boolean(body.auto_approve),
      status: Number(body.status ?? 1),
      created_by: 1,
      access_token_format: body.access_token_format === 'jwt' ? 'jwt' : 'opaque',
      token_rate_per_minute: Number(body.token_rate_per_minute || 0),
      created_at: now(),
      updated_at: now(),
    }
    demoOAuth2Clients.unshift(client)
    return { client, client_secret: clientType === 2 ? '' : 'demo-oauth2-secret-placeholder' }
  }],
  ['put', /^\/api\/v1\/oauth2\/clients\/(\d+)$/, (m, body) => {
    const i = demoOAuth2Clients.findIndex((c) => c.id === Number(m[1]))
    if (i < 0) throw new DemoError(404, 'OAuth2 应用不存在')
    demoOAuth2Clients[i] = { ...demoOAuth2Clients[i], ...body, updated_at: now() } as DemoOAuth2Client
    return demoOAuth2Clients[i]
  }],
  ['post', /^\/api\/v1\/oauth2\/clients\/(\d+)\/reset-secret$/, (m) => {
    const item = demoOAuth2Clients.find((c) => c.id === Number(m[1]))
    if (!item) throw new DemoError(404, 'OAuth2 应用不存在')
    return { client_secret: 'demo-oauth2-secret-rotated-placeholder' }
  }],
  ['delete', /^\/api\/v1\/oauth2\/clients\/(\d+)$/, (m) => {
    const i = demoOAuth2Clients.findIndex((c) => c.id === Number(m[1]))
    if (i >= 0) demoOAuth2Clients.splice(i, 1)
    return {}
  }],
  ['get', /^\/api\/v1\/oauth2\/tokens$/, (_m, _b, q) => {
    const cid = (q.get('client_id') || '').trim().toLowerCase()
    const filtered = cid
      ? demoOAuth2Tokens.filter((t) => t.client_id.toLowerCase().includes(cid))
      : demoOAuth2Tokens
    return paged(filtered, q)
  }],
  ['delete', /^\/api\/v1\/oauth2\/tokens\/(\d+)$/, (m) => {
    const tok = demoOAuth2Tokens.find((t) => t.id === Number(m[1]))
    if (tok) tok.revoked_at = now()
    return {}
  }],
  ['get', /^\/api\/v1\/oauth2\/authorize$/, (_m, _b, q) => ({
    client_id: q.get('client_id') || 'gak_portal_demo_01',
    client_name: '客户自助门户',
    logo: '',
    description: '外部客户门户单点登录与工单查询',
    scopes: (q.get('scope') || 'openid profile email').split(/\s+/).filter(Boolean),
    state: q.get('state') || 'demo-state',
    redirect_uri: q.get('redirect_uri') || 'https://portal.demo.example/oauth/callback',
    auto_approve: false,
    already_approved: false,
  })],
  ['post', /^\/api\/v1\/oauth2\/authorize$/, (_m, body) => ({
    redirect_url: `${String(body.redirect_uri || 'https://portal.demo.example/oauth/callback')}?code=demo_auth_code&state=${encodeURIComponent(String(body.state || ''))}`,
  })],
  ['get', /^\/api\/v1\/oauth2\/device$/, (_m, _b, q) => ({
    user_code: (q.get('user_code') || 'BCDF-GHJK').toUpperCase(),
    client_id: 'gak_cli_demo_01',
    client_name: 'GopherForge CLI',
    logo: '',
    description: '本地命令行工具与部署助手（演示设备授权）',
    scopes: ['openid', 'profile', 'email'],
    expires_at: new Date(Date.now() + 600_000).toISOString(),
  })],
  ['post', /^\/api\/v1\/oauth2\/device\/decision$/, (_m, body) => ({
    client_id: 'gak_cli_demo_01',
    decision: String(body.decision || 'approve'),
  })],
  ['get', /^\/api\/v1\/oauth\/providers$/, () => ({ providers: { github: false, wechat: false } })],
  ['get', /^\/api\/v1\/oauth\/bindings$/, () => ({ list: [] })],
  ['post', /^\/api\/v1\/oauth\/unbind$/, () => null],

  // 个人访问令牌 / 会话 / 个人资料 / 邀请
  ['get', /^\/api\/v1\/user\/tokens$/, () => ({ list: [...demoPATs] })],
  ['post', /^\/api\/v1\/user\/tokens$/, (_m, body) => {
    const item = {
      id: nextID(),
      name: String(body.name || 'CLI Token'),
      token_prefix: 'gf_pat_demo99',
      scopes: Array.isArray(body.scopes) ? body.scopes.join(',') : '*',
      expires_at: null,
      last_used_at: null,
      last_used_ip: '',
      revoked_at: null,
      created_at: now(),
    }
    demoPATs.unshift(item)
    return { token: item, plain_token: 'gf_pat_demo99_placeholder_only_for_demo' }
  }],
  ['delete', /^\/api\/v1\/user\/tokens\/(\d+)$/, (m) => {
    const item = demoPATs.find((t) => t.id === Number(m[1]))
    if (item) item.revoked_at = now()
    return { revoked: true }
  }],
  ['get', /^\/api\/v1\/user\/sessions$/, () => ({ list: [...demoSessions], total: demoSessions.length })],
  ['post', /^\/api\/v1\/user\/sessions\/revoke-others$/, () => {
    for (let i = demoSessions.length - 1; i >= 0; i--) {
      if (!demoSessions[i].is_current) demoSessions.splice(i, 1)
    }
    return { revoked_others: true }
  }],
  ['delete', /^\/api\/v1\/user\/sessions\/([^/]+)$/, (m) => {
    const tid = decodeURIComponent(m[1])
    const i = demoSessions.findIndex((s) => s.token_id === tid && !s.is_current)
    if (i >= 0) demoSessions.splice(i, 1)
    return { revoked: true }
  }],
  ['get', /^\/api\/v1\/user\/me$/, () => demoUser()],
  ['get', /^\/api\/v1\/user\/menus$/, () => menuTree()],
  ['put', /^\/api\/v1\/user\/profile$/, () => demoUser()],
  ['put', /^\/api\/v1\/user\/password$/, () => unsupported('修改密码')],
  ['post', /^\/api\/v1\/user\/2fa\/\w+/, () => unsupported('两步验证配置')],
  ['post', /^\/api\/v1\/ws\/notifications\/ticket$/, () => ({ ticket: 'demo-ticket' })],

  // 邀请注册链接
  ['get', /^\/api\/v1\/invites$/, () => [...demoInvites]],
  ['post', /^\/api\/v1\/invites$/, (_m, body) => {
    const id = nextID()
    const token = `demo-invite-${id}`
    const item = {
      id,
      tenant_id: 1,
      role_id: body.role_id ? Number(body.role_id) : 2,
      email: body.email ? String(body.email) : undefined,
      expires_at: daysAgo(-7),
      created_at: now(),
    }
    demoInvites.unshift(item)
    return { ...item, token, link: `/register?invite=${token}` }
  }],
  ['delete', /^\/api\/v1\/invites\/(\d+)$/, (m) => {
    const i = demoInvites.findIndex((x) => x.id === Number(m[1]))
    if (i >= 0) demoInvites.splice(i, 1)
    return {}
  }],
]
