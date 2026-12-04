// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { addressStepApplies, isLoopbackHost } from './setup-address'

describe('addressStepApplies', () => {
  it.each(['localhost', '127.0.0.1', '127.1.2.3', '[::1]'])(
    'sends a browser on %s without a local authority straight to the product',
    (host) => {
      expect(isLoopbackHost(host)).toBe(true)
      expect(addressStepApplies(host, false)).toBe(false)
    },
  )
  it.each(['192.168.1.20', '[fd00::5]', 'olivares', '10.0.0.7'])(
    'offers a name to a browser that reaches the server as %s',
    (host) => {
      expect(isLoopbackHost(host)).toBe(false)
      expect(addressStepApplies(host, false)).toBe(true)
    },
  )
  it.each(['olivares.example.com', 'ai.example.lan'])(
    'has nothing to offer a browser on the named address %s without a local authority',
    (host) => {
      expect(addressStepApplies(host, false)).toBe(false)
    },
  )
  it('offers the local authority wherever the server serves one', () => {
    for (const host of ['localhost', '192.168.1.20', 'ai.example.lan'])
      expect(addressStepApplies(host, true)).toBe(true)
  })
})
