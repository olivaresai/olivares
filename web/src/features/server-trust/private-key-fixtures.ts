// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Test keys for the certificate page: DER structures of the right shape built at run time, with
// filler where the key's numbers go. They are not keys anyone can use, and no PEM key text sits
// in the repository for a secrets scan to find.

/** One DER element: tag, length, contents. */
export function der(tag: number, content: number[] | number[][]): number[] {
  const body = (content as unknown[]).every((x) => typeof x === 'number')
    ? (content as number[])
    : (content as number[][]).flat()
  const n = body.length
  const length =
    n < 0x80
      ? [n]
      : n < 0x100
        ? [0x81, n]
        : n < 0x10000
          ? [0x82, n >> 8, n & 0xff]
          : [0x83, n >> 16, (n >> 8) & 0xff, n & 0xff]
  return [tag, ...length, ...body]
}

/** A PEM block of bytes, 64 base64 characters per line. */
export function pemBlock(label: string, bytes: number[]): string {
  const base64 = btoa(String.fromCharCode(...bytes))
  const lines = base64.match(/.{1,64}/g) ?? []
  return `-----BEGIN ${label}-----\n${lines.join('\n')}\n-----END ${label}-----\n`
}

const OIDS = {
  rsa: [0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x01, 0x01],
  ec: [0x2a, 0x86, 0x48, 0xce, 0x3d, 0x02, 0x01],
  'P-256': [0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07],
  'P-384': [0x2b, 0x81, 0x04, 0x00, 0x22],
}

// A filler of n bytes, varied so every base64 line of a test key is distinct.
const filler = (n: number, seed: number) =>
  Array.from({ length: n }, (_, i) => (i * 31 + seed) & 0xff)

/** An RSA key of bits bits (filler numbers), as PKCS #1 or PKCS #8 PEM. */
export function rsaKey(bits: number, form: 'pkcs1' | 'pkcs8'): string {
  const modulus = [0x00, 0x80 | 0x5a, ...filler(bits / 8 - 1, 3)]
  const pkcs1 = der(0x30, [
    der(0x02, [0]),
    der(0x02, modulus),
    der(0x02, [1, 0, 1]),
    der(0x02, filler(bits / 8, 11)),
  ])
  if (form === 'pkcs1') return pemBlock('RSA PRIVATE KEY', pkcs1)
  return pemBlock(
    'PRIVATE KEY',
    der(0x30, [
      der(0x02, [0]),
      der(0x30, [der(0x06, OIDS.rsa), [0x05, 0x00]]),
      der(0x04, pkcs1),
    ]),
  )
}

/** An ECDSA key on curve (filler private value), as SEC 1 or PKCS #8 PEM. */
export function ecKey(
  curve: 'P-256' | 'P-384',
  form: 'sec1' | 'pkcs8',
): string {
  const size = curve === 'P-256' ? 32 : 48
  const named = der(0xa0, der(0x06, OIDS[curve]))
  const sec1 = (withCurve: boolean) =>
    der(0x30, [
      der(0x02, [1]),
      der(0x04, filler(size, 5)),
      ...(withCurve ? [named] : []),
      der(0xa1, der(0x03, [0, 4, ...filler(size * 2, 9)])),
    ])
  if (form === 'sec1') return pemBlock('EC PRIVATE KEY', sec1(true))
  return pemBlock(
    'PRIVATE KEY',
    der(0x30, [
      der(0x02, [0]),
      der(0x30, [der(0x06, OIDS.ec), der(0x06, OIDS[curve])]),
      der(0x04, sec1(false)),
    ]),
  )
}
