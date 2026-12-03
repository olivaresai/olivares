// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What the certificate page may say about a chosen private key without showing it: its algorithm
// and size, read from the PEM's DER structure. Nothing here returns, keeps or logs key material;
// the engine still checks the key (and that it belongs to the certificate) at the upload.

export type PrivateKeyKind =
  | { kind: 'rsa'; bits: number }
  | { kind: 'ec'; curve: string }
  | { kind: 'ed25519' }
  | { kind: 'encrypted' }

interface Tlv {
  tag: number
  start: number
  end: number
}

// One DER element at offset, or null when the bytes are not DER.
function tlv(der: Uint8Array, offset: number): Tlv | null {
  if (offset + 2 > der.length) return null
  const tag = der[offset]
  let length = der[offset + 1]
  let start = offset + 2
  if (length & 0x80) {
    const count = length & 0x7f
    if (count === 0 || count > 3 || start + count > der.length) return null
    length = 0
    for (let i = 0; i < count; i++) length = (length << 8) | der[start + i]
    start += count
  }
  const end = start + length
  return end <= der.length ? { tag, start, end } : null
}

// The elements inside a constructed element.
function children(der: Uint8Array, parent: Tlv): Tlv[] {
  const out: Tlv[] = []
  for (let at = parent.start; at < parent.end;) {
    const child = tlv(der, at)
    if (child === null || child.end > parent.end) return []
    out.push(child)
    at = child.end
  }
  return out
}

const SEQUENCE = 0x30
const INTEGER = 0x02
const OCTET_STRING = 0x04
const OID = 0x06

const hex = (der: Uint8Array, el: Tlv) =>
  Array.from(der.subarray(el.start, el.end), (b) =>
    b.toString(16).padStart(2, '0'),
  ).join('')

const RSA_ENCRYPTION = '2a864886f70d010101'
const RSASSA_PSS = '2a864886f70d01010a'
const EC_PUBLIC_KEY = '2a8648ce3d0201'
const ED25519 = '2b6570'
const CURVES: Record<string, string> = {
  '2a8648ce3d030107': 'P-256',
  '2b81040022': 'P-384',
  '2b81040023': 'P-521',
  '2b8104000a': 'secp256k1',
}

// RSAPrivateKey (PKCS #1): version, then the modulus, whose length is the key's size.
function rsaBits(der: Uint8Array, at: Tlv): PrivateKeyKind | null {
  const [version, modulus] = at.tag === SEQUENCE ? children(der, at) : []
  if (version?.tag !== INTEGER || modulus?.tag !== INTEGER) return null
  let first = modulus.start
  while (first < modulus.end && der[first] === 0) first++
  if (first === modulus.end) return null
  const bits = (modulus.end - first) * 8 - Math.clz32(der[first]) + 24
  return { kind: 'rsa', bits }
}

const curveOf = (der: Uint8Array, el: Tlv | undefined) =>
  el?.tag === OID ? (CURVES[hex(der, el)] ?? hex(der, el)) : null

// ECPrivateKey (SEC 1): version, the private value, then the curve in [0] when it is named.
function ecCurve(
  der: Uint8Array,
  at: Tlv,
  outer: string | null,
): PrivateKeyKind | null {
  const parts = at.tag === SEQUENCE ? children(der, at) : []
  const named = parts.find((p) => p.tag === 0xa0)
  const curve = named ? curveOf(der, tlv(der, named.start) ?? undefined) : outer
  return curve ? { kind: 'ec', curve } : null
}

// PrivateKeyInfo (PKCS #8): version, the algorithm and its parameters, then the key itself.
function pkcs8(der: Uint8Array, at: Tlv): PrivateKeyKind | null {
  const [version, algorithm, key] = at.tag === SEQUENCE ? children(der, at) : []
  if (
    version?.tag !== INTEGER ||
    algorithm?.tag !== SEQUENCE ||
    key?.tag !== OCTET_STRING
  )
    return null
  const [oid, params] = children(der, algorithm)
  if (oid?.tag !== OID) return null
  const inner = tlv(der, key.start)
  switch (hex(der, oid)) {
    case RSA_ENCRYPTION:
    case RSASSA_PSS:
      return inner ? rsaBits(der, inner) : null
    case EC_PUBLIC_KEY:
      return inner ? ecCurve(der, inner, curveOf(der, params)) : null
    case ED25519:
      return { kind: 'ed25519' }
    default:
      return null
  }
}

/** The kind and size of the first private key in a PEM text, or null when none is readable. */
export function privateKeyKind(pem: string): PrivateKeyKind | null {
  const block =
    /-----BEGIN ((?:RSA |EC |ENCRYPTED )?PRIVATE KEY)-----([\s\S]*?)-----END \1-----/.exec(
      pem,
    )
  if (block === null) return null
  const [, label, body] = block
  if (
    label === 'ENCRYPTED PRIVATE KEY' ||
    /Proc-Type:[^\n]*ENCRYPTED/.test(body)
  )
    return { kind: 'encrypted' }
  let der: Uint8Array
  try {
    const base64 = body
      .split('\n')
      .filter((line) => !line.includes(':'))
      .join('')
      .replace(/\s/g, '')
    der = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))
  } catch {
    return null
  }
  const top = tlv(der, 0)
  if (top === null) return null
  switch (label) {
    case 'RSA PRIVATE KEY':
      return rsaBits(der, top)
    case 'EC PRIVATE KEY':
      return ecCurve(der, top, null)
    default:
      return pkcs8(der, top)
  }
}
