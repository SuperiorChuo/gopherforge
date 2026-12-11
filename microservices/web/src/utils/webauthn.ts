/**
 * Zero-dependency WebAuthn / Passkey browser ceremony helpers.
 * Converts base64url payloads from go-webauthn into ArrayBuffer/Uint8Array options
 * for navigator.credentials.create/get and serializes credential responses back to JSON.
 */

export interface WebAuthnCredentialDescriptorInput {
  id: string
  type: PublicKeyCredentialType
  transports?: AuthenticatorTransport[]
}

export interface WebAuthnSerializedRegistration {
  id: string
  rawId: string
  type: string
  authenticatorAttachment?: string | null
  response: {
    attestationObject: string
    clientDataJSON: string
    transports?: string[]
  }
}

export interface WebAuthnSerializedAssertion {
  id: string
  rawId: string
  type: string
  authenticatorAttachment?: string | null
  response: {
    authenticatorData: string
    clientDataJSON: string
    signature: string
    userHandle?: string
  }
}

const BASE64URL_ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'

/** Decode base64url (with or without '=' padding) to Uint8Array without relying on Buffer. */
export function base64UrlToUint8Array(input: string): Uint8Array {
  const cleaned = input.trim().replace(/-/g, '+').replace(/_/g, '/').replace(/\s+/g, '')
  if (!cleaned) return new Uint8Array(0)
  const padLen = (4 - (cleaned.length % 4)) % 4
  const padded = cleaned + '='.repeat(padLen)

  if (typeof atob === 'function') {
    const bin = atob(padded)
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) {
      out[i] = bin.charCodeAt(i)
    }
    return out
  }

  // Fallback for runtimes without atob
  const bytes: number[] = []
  let buffer = 0
  let bits = 0
  for (let i = 0; i < cleaned.length; i++) {
    const ch = cleaned[i]
    if (ch === '=') break
    const stdIdx = ch === '+' ? 62 : ch === '/' ? 63 : BASE64URL_ALPHABET.indexOf(ch)
    if (stdIdx < 0) {
      throw new Error(`Invalid base64url character: ${ch}`)
    }
    buffer = (buffer << 6) | stdIdx
    bits += 6
    if (bits >= 8) {
      bits -= 8
      bytes.push((buffer >> bits) & 0xff)
    }
  }
  return new Uint8Array(bytes)
}

/** Encode bytes or ArrayBuffer into unpadded base64url string. */
export function uint8ArrayToBase64Url(input: ArrayBuffer | ArrayBufferView): string {
  const bytes =
    input instanceof ArrayBuffer
      ? new Uint8Array(input)
      : new Uint8Array(input.buffer, input.byteOffset, input.byteLength)
  if (bytes.length === 0) return ''

  let out = ''
  let i = 0
  for (; i + 2 < bytes.length; i += 3) {
    const n = (bytes[i] << 16) | (bytes[i + 1] << 8) | bytes[i + 2]
    out +=
      BASE64URL_ALPHABET[(n >> 18) & 63] +
      BASE64URL_ALPHABET[(n >> 12) & 63] +
      BASE64URL_ALPHABET[(n >> 6) & 63] +
      BASE64URL_ALPHABET[n & 63]
  }
  const rem = bytes.length - i
  if (rem === 1) {
    const n = bytes[i] << 16
    out += BASE64URL_ALPHABET[(n >> 18) & 63] + BASE64URL_ALPHABET[(n >> 12) & 63]
  } else if (rem === 2) {
    const n = (bytes[i] << 16) | (bytes[i + 1] << 8)
    out +=
      BASE64URL_ALPHABET[(n >> 18) & 63] +
      BASE64URL_ALPHABET[(n >> 12) & 63] +
      BASE64URL_ALPHABET[(n >> 6) & 63]
  }
  return out
}

function toArrayBuffer(bytes: Uint8Array): ArrayBuffer {
  const copy = new Uint8Array(bytes.byteLength)
  copy.set(bytes)
  return copy.buffer
}

function unwrapPublicKeyOptions(raw: Record<string, unknown>): Record<string, unknown> {
  if (raw && typeof raw.publicKey === 'object' && raw.publicKey !== null) {
    return raw.publicKey as Record<string, unknown>
  }
  return raw
}

export function isSecureContextForWebAuthn(): boolean {
  if (typeof window === 'undefined') return false
  return window.isSecureContext !== false
}

export function isWebAuthnSupported(): boolean {
  if (typeof window === 'undefined' || typeof navigator === 'undefined') return false
  if (window.isSecureContext === false) return false
  return (
    typeof window.PublicKeyCredential !== 'undefined' &&
    typeof navigator.credentials?.create === 'function' &&
    typeof navigator.credentials?.get === 'function'
  )
}

/**
 * Convert server-issued PublicKeyCredentialCreationOptions JSON (either `{ publicKey: ... }`
 * from go-webauthn or a flat creation options object) into browser-ready options.
 */
export function prepareCreationOptions(
  serverOptions: Record<string, unknown>,
): PublicKeyCredentialCreationOptions {
  const pk = unwrapPublicKeyOptions(serverOptions)
  const user = (pk.user ?? {}) as Record<string, unknown>
  const excludeList = Array.isArray(pk.excludeCredentials)
    ? (pk.excludeCredentials as WebAuthnCredentialDescriptorInput[])
    : undefined

  return {
    ...(pk as unknown as PublicKeyCredentialCreationOptions),
    challenge: toArrayBuffer(base64UrlToUint8Array(String(pk.challenge ?? ''))),
    user: {
      ...(user as unknown as PublicKeyCredentialUserEntity),
      id: toArrayBuffer(base64UrlToUint8Array(String(user.id ?? ''))),
    },
    ...(excludeList
      ? {
          excludeCredentials: excludeList.map((cred) => ({
            ...cred,
            id: toArrayBuffer(base64UrlToUint8Array(String(cred.id ?? ''))),
          })),
        }
      : {}),
  }
}

/**
 * Convert server-issued PublicKeyCredentialRequestOptions JSON (either `{ publicKey: ... }`
 * from go-webauthn or a flat request options object) into browser-ready options.
 */
export function prepareRequestOptions(
  serverOptions: Record<string, unknown>,
): PublicKeyCredentialRequestOptions {
  const pk = unwrapPublicKeyOptions(serverOptions)
  const allowList = Array.isArray(pk.allowCredentials)
    ? (pk.allowCredentials as WebAuthnCredentialDescriptorInput[])
    : undefined

  return {
    ...(pk as unknown as PublicKeyCredentialRequestOptions),
    challenge: toArrayBuffer(base64UrlToUint8Array(String(pk.challenge ?? ''))),
    ...(allowList
      ? {
          allowCredentials: allowList.map((cred) => ({
            ...cred,
            id: toArrayBuffer(base64UrlToUint8Array(String(cred.id ?? ''))),
          })),
        }
      : {}),
  }
}

export function serializeRegistrationCredential(
  cred: PublicKeyCredential,
): WebAuthnSerializedRegistration {
  const resp = cred.response as AuthenticatorAttestationResponse
  const transports = typeof resp.getTransports === 'function' ? resp.getTransports() : undefined
  return {
    id: cred.id,
    rawId: uint8ArrayToBase64Url(cred.rawId),
    type: cred.type,
    ...(cred.authenticatorAttachment ? { authenticatorAttachment: cred.authenticatorAttachment } : {}),
    response: {
      attestationObject: uint8ArrayToBase64Url(resp.attestationObject),
      clientDataJSON: uint8ArrayToBase64Url(resp.clientDataJSON),
      ...(transports && transports.length > 0 ? { transports } : {}),
    },
  }
}

export function serializeAssertionCredential(
  cred: PublicKeyCredential,
): WebAuthnSerializedAssertion {
  const resp = cred.response as AuthenticatorAssertionResponse
  const userHandle =
    resp.userHandle && resp.userHandle.byteLength > 0
      ? uint8ArrayToBase64Url(resp.userHandle)
      : undefined
  return {
    id: cred.id,
    rawId: uint8ArrayToBase64Url(cred.rawId),
    type: cred.type,
    ...(cred.authenticatorAttachment ? { authenticatorAttachment: cred.authenticatorAttachment } : {}),
    response: {
      authenticatorData: uint8ArrayToBase64Url(resp.authenticatorData),
      clientDataJSON: uint8ArrayToBase64Url(resp.clientDataJSON),
      signature: uint8ArrayToBase64Url(resp.signature),
      ...(userHandle ? { userHandle } : {}),
    },
  }
}

export async function createPasskeyCredential(
  serverOptions: Record<string, unknown>,
): Promise<WebAuthnSerializedRegistration> {
  if (!isWebAuthnSupported()) {
    throw new Error('WEBAUTHN_UNSUPPORTED')
  }
  const publicKey = prepareCreationOptions(serverOptions)
  const credential = await navigator.credentials.create({ publicKey })
  if (!credential || credential.type !== 'public-key') {
    throw new Error('WEBAUTHN_CANCELLED')
  }
  return serializeRegistrationCredential(credential as PublicKeyCredential)
}

export async function getPasskeyAssertion(
  serverOptions: Record<string, unknown>,
): Promise<WebAuthnSerializedAssertion> {
  if (!isWebAuthnSupported()) {
    throw new Error('WEBAUTHN_UNSUPPORTED')
  }
  const publicKey = prepareRequestOptions(serverOptions)
  const credential = await navigator.credentials.get({ publicKey })
  if (!credential || credential.type !== 'public-key') {
    throw new Error('WEBAUTHN_CANCELLED')
  }
  return serializeAssertionCredential(credential as PublicKeyCredential)
}
