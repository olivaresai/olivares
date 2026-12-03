// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The certificate page names a chosen key by its algorithm and size, read from its structure,
// so the person can tell it is the right file without the key being shown.
import { describe, expect, it } from 'vitest'
import { privateKeyKind } from './private-key-kind'
import { pemBlock, der, ecKey, rsaKey } from './private-key-fixtures'

describe('privateKeyKind', () => {
  it('reads an RSA key as PKCS #1 and as PKCS #8', () => {
    expect(privateKeyKind(rsaKey(2048, 'pkcs1'))).toEqual({
      kind: 'rsa',
      bits: 2048,
    })
    expect(privateKeyKind(rsaKey(3072, 'pkcs8'))).toEqual({
      kind: 'rsa',
      bits: 3072,
    })
    expect(privateKeyKind(rsaKey(1024, 'pkcs8'))).toEqual({
      kind: 'rsa',
      bits: 1024,
    })
  })

  it('reads an ECDSA key as SEC 1 and as PKCS #8, with its curve', () => {
    expect(privateKeyKind(ecKey('P-256', 'sec1'))).toEqual({
      kind: 'ec',
      curve: 'P-256',
    })
    expect(privateKeyKind(ecKey('P-384', 'pkcs8'))).toEqual({
      kind: 'ec',
      curve: 'P-384',
    })
  })

  it('reads an Ed25519 key and a key behind a passphrase', () => {
    const ed = der(0x30, [
      der(0x02, [0]),
      der(0x30, [der(0x06, [0x2b, 0x65, 0x70])]),
      der(0x04, der(0x04, new Array(32).fill(7))),
    ])
    expect(privateKeyKind(pemBlock('PRIVATE KEY', ed))).toEqual({
      kind: 'ed25519',
    })
    expect(
      privateKeyKind(pemBlock('ENCRYPTED PRIVATE KEY', der(0x30, [0x05, 0]))),
    ).toEqual({ kind: 'encrypted' })
    expect(
      privateKeyKind(
        '-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,00\n\nAAAA\n-----END RSA PRIVATE KEY-----\n',
      ),
    ).toEqual({ kind: 'encrypted' })
  })

  it('says nothing about a file that is not a readable private key', () => {
    expect(privateKeyKind('')).toBeNull()
    expect(
      privateKeyKind(
        '-----BEGIN CERTIFICATE-----\nMAA=\n-----END CERTIFICATE-----\n',
      ),
    ).toBeNull()
    expect(
      privateKeyKind(
        '-----BEGIN PRIVATE KEY-----\n!!!\n-----END PRIVATE KEY-----',
      ),
    ).toBeNull()
    expect(privateKeyKind(pemBlock('PRIVATE KEY', [0x30, 0x7f, 1]))).toBeNull()
  })
})
