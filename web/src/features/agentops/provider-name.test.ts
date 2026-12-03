// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PROVIDER A SESSION RUNS ON, read from its account: what the engine says on the
// account's read, the registered provider's own name first, and never a guess from the tool.
import { describe, expect, it } from 'vitest'
import i18n from '@/lib/i18n'
import { providerKindOf, providerName, providerOf } from './provider-name'
import './i18n'

const t = i18n.getFixedT('en')

describe('providerOf — what the account says of its provider', () => {
  it('is the registered provider the account is bound to, by the name it was registered under', () => {
    const said = providerOf({
      provider_kind: 'anthropic',
      provider_name: 'Z.ai GLM coding plan',
    })
    expect(said).toEqual({ kind: 'anthropic', name: 'Z.ai GLM coding plan' })
    expect(providerName(t, said)).toBe('Z.ai GLM coding plan')
  })

  it('is the service an unbound account signs in at, by the engine, in words', () => {
    const said = providerOf({ provider_kind: 'anthropic' })
    expect(providerName(t, said)).toBe('Anthropic')
    expect(providerKindOf({ provider_kind: 'openai' })).toBe('openai')
  })

  it('says nothing the account does not say: no guess from the tool', () => {
    // An account read from an engine that names no provider, whatever its tool.
    const account = { driver: 'claude' } as unknown as Parameters<
      typeof providerOf
    >[0]
    expect(providerOf(account)).toBeNull()
    expect(providerKindOf(account)).toBeNull()
    expect(providerName(t, providerOf(account))).toBe('')
    expect(providerOf(undefined)).toBeNull()
  })
})

describe('providerName — the provider in words', () => {
  it('names the vendors that are providers', () => {
    expect(providerName(t, 'anthropic')).toBe('Anthropic')
    expect(providerName(t, 'openai')).toBe('OpenAI')
    expect(providerName(t, 'gemini')).toBe('Google')
  })

  it('names nothing for no kind, and for a vendor with no provider name', () => {
    expect(providerName(t, null)).toBe('')
    expect(providerName(t, 'opencode')).toBe('')
  })
})
