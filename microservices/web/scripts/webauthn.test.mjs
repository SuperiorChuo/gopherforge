import assert from 'node:assert/strict'
import test from 'node:test'
import {
  base64UrlToUint8Array,
  uint8ArrayToBase64Url,
  prepareCreationOptions,
  prepareRequestOptions,
  serializeRegistrationCredential,
  serializeAssertionCredential,
  isWebAuthnSupported,
  createPasskeyCredential,
  getPasskeyAssertion,
} from '../src/utils/webauthn.ts'

test('base64url encode/decode round-trips arbitrary binary bytes without padding', () => {
  const samples = [
    new Uint8Array([]),
    new Uint8Array([0]),
    new Uint8Array([0, 255]),
    new Uint8Array([0xfb, 0xff, 0xfe, 0x01, 0x80, 0x7f, 0x3e, 0x3f]),
    new TextEncoder().encode('gopherforge-passkey-challenge-2026'),
  ]
  for (const bytes of samples) {
    const encoded = uint8ArrayToBase64Url(bytes)
    assert.equal(encoded.includes('='), false, 'encoded base64url must not contain padding')
    assert.equal(encoded.includes('+'), false, 'encoded base64url must not contain +')
    assert.equal(encoded.includes('/'), false, 'encoded base64url must not contain /')
    const decoded = base64UrlToUint8Array(encoded)
    assert.deepEqual(Array.from(decoded), Array.from(bytes))
  }
})

test('prepareCreationOptions unwraps go-webauthn publicKey envelope and decodes binary fields', () => {
  const challengeBytes = new Uint8Array([1, 2, 3, 4, 250, 251, 252])
  const userIdBytes = new Uint8Array([0, 0, 0, 0, 0, 0, 0, 42])
  const excludeBytes = new Uint8Array([9, 8, 7, 6])

  const opts = prepareCreationOptions({
    publicKey: {
      rp: { id: 'localhost', name: 'GopherForge' },
      challenge: uint8ArrayToBase64Url(challengeBytes),
      user: {
        id: uint8ArrayToBase64Url(userIdBytes),
        name: 'alice',
        displayName: 'Alice',
      },
      pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
      excludeCredentials: [
        { type: 'public-key', id: uint8ArrayToBase64Url(excludeBytes), transports: ['internal'] },
      ],
    },
  })

  assert.equal(opts.rp.name, 'GopherForge')
  assert.deepEqual(Array.from(new Uint8Array(opts.challenge)), Array.from(challengeBytes))
  assert.deepEqual(Array.from(new Uint8Array(opts.user.id)), Array.from(userIdBytes))
  assert.equal(opts.excludeCredentials?.length, 1)
  assert.deepEqual(
    Array.from(new Uint8Array(opts.excludeCredentials[0].id)),
    Array.from(excludeBytes),
  )
})

test('prepareRequestOptions decodes challenge and allowCredentials while supporting discoverable flow', () => {
  const challengeBytes = new Uint8Array([11, 22, 33, 44])
  const allowBytes = new Uint8Array([55, 66, 77])

  const targeted = prepareRequestOptions({
    publicKey: {
      challenge: uint8ArrayToBase64Url(challengeBytes),
      rpId: 'localhost',
      allowCredentials: [{ type: 'public-key', id: uint8ArrayToBase64Url(allowBytes) }],
    },
  })
  assert.deepEqual(Array.from(new Uint8Array(targeted.challenge)), Array.from(challengeBytes))
  assert.equal(targeted.allowCredentials?.length, 1)
  assert.deepEqual(Array.from(new Uint8Array(targeted.allowCredentials[0].id)), Array.from(allowBytes))

  const discoverable = prepareRequestOptions({
    publicKey: {
      challenge: uint8ArrayToBase64Url(challengeBytes),
      rpId: 'localhost',
    },
  })
  assert.equal(discoverable.allowCredentials, undefined)
})

test('serializeRegistrationCredential and serializeAssertionCredential emit go-webauthn JSON', () => {
  const rawId = new Uint8Array([10, 20, 30]).buffer
  const attObj = new Uint8Array([101, 102, 103]).buffer
  const clientData = new Uint8Array([104, 105]).buffer

  const reg = serializeRegistrationCredential({
    id: uint8ArrayToBase64Url(rawId),
    rawId,
    type: 'public-key',
    authenticatorAttachment: 'platform',
    response: {
      attestationObject: attObj,
      clientDataJSON: clientData,
      getTransports: () => ['internal', 'hybrid'],
    },
  })
  assert.equal(reg.rawId, uint8ArrayToBase64Url(rawId))
  assert.equal(reg.response.attestationObject, uint8ArrayToBase64Url(attObj))
  assert.equal(reg.response.clientDataJSON, uint8ArrayToBase64Url(clientData))
  assert.deepEqual(reg.response.transports, ['internal', 'hybrid'])

  const authData = new Uint8Array([1, 2, 3, 4]).buffer
  const sig = new Uint8Array([5, 6, 7, 8]).buffer
  const userHandle = new Uint8Array([0, 0, 0, 0, 0, 0, 0, 7]).buffer

  const assertion = serializeAssertionCredential({
    id: uint8ArrayToBase64Url(rawId),
    rawId,
    type: 'public-key',
    response: {
      authenticatorData: authData,
      clientDataJSON: clientData,
      signature: sig,
      userHandle,
    },
  })
  assert.equal(assertion.response.authenticatorData, uint8ArrayToBase64Url(authData))
  assert.equal(assertion.response.signature, uint8ArrayToBase64Url(sig))
  assert.equal(assertion.response.userHandle, uint8ArrayToBase64Url(userHandle))
})

test('createPasskeyCredential and getPasskeyAssertion respect secure context and navigator.credentials', async () => {
  const prevWindowDesc = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const prevNavDesc = Object.getOwnPropertyDescriptor(globalThis, 'navigator')
  const setGlobal = (name, val) => {
    Object.defineProperty(globalThis, name, { value: val, configurable: true, writable: true })
  }
  try {
    // Non-browser environment -> unsupported
    delete globalThis.window
    assert.equal(isWebAuthnSupported(), false)
    await assert.rejects(() => createPasskeyCredential({}), /WEBAUTHN_UNSUPPORTED/)

    // Insecure context -> unsupported
    setGlobal('window', { isSecureContext: false, PublicKeyCredential: function () {} })
    setGlobal('navigator', { credentials: { create: async () => null, get: async () => null } })
    assert.equal(isWebAuthnSupported(), false)

    // Secure context with mocked credentials API -> succeeds
    const rawId = new Uint8Array([7, 8, 9]).buffer
    const authData = new Uint8Array([1, 2]).buffer
    const clientData = new Uint8Array([3, 4]).buffer
    const signature = new Uint8Array([5, 6]).buffer

    setGlobal('window', { isSecureContext: true, PublicKeyCredential: function () {} })
    setGlobal('navigator', {
      credentials: {
        create: async () => ({
          id: uint8ArrayToBase64Url(rawId),
          rawId,
          type: 'public-key',
          response: {
            attestationObject: authData,
            clientDataJSON: clientData,
            getTransports: () => ['internal'],
          },
        }),
        get: async () => ({
          id: uint8ArrayToBase64Url(rawId),
          rawId,
          type: 'public-key',
          response: {
            authenticatorData: authData,
            clientDataJSON: clientData,
            signature,
            userHandle: new Uint8Array([1]).buffer,
          },
        }),
      },
    })
    assert.equal(isWebAuthnSupported(), true)
    const created = await createPasskeyCredential({
      publicKey: { challenge: 'AQID', user: { id: 'AQ', name: 'u', displayName: 'U' } },
    })
    assert.equal(created.id, uint8ArrayToBase64Url(rawId))

    const asserted = await getPasskeyAssertion({
      publicKey: { challenge: 'AQID' },
    })
    assert.equal(asserted.response.signature, uint8ArrayToBase64Url(signature))
  } finally {
    if (prevWindowDesc) Object.defineProperty(globalThis, 'window', prevWindowDesc)
    else delete globalThis.window
    if (prevNavDesc) Object.defineProperty(globalThis, 'navigator', prevNavDesc)
    else delete globalThis.navigator
  }
})
