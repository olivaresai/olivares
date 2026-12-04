// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The models an administrator withholds from everyone of the organization: a model-access
// forbid whose subject is everyone. Which grants count, and how a model id is matched to one.
import { describe, expect, it } from 'vitest'
import { isWithheld, withheldFrom } from './model-withheld'
import type { ModelAccessGrantDTO } from '@/lib/api/sessions/types'

const grant = (over: Partial<ModelAccessGrantDTO>): ModelAccessGrantDTO => ({
  id: 'g1',
  subject_kind: 'everyone',
  subject_ref: '*',
  target_kind: 'model',
  target_ref: 'claude-opus-4-1',
  effect: 'forbid',
  ...over,
})

describe('withheldFrom', () => {
  it('lists the models a forbid for everyone names, with the grant that withholds each', () => {
    const w = withheldFrom([
      grant({}),
      grant({ id: 'g2', target_ref: 'GPT-5' }),
    ])
    expect([...w.refs].sort()).toEqual(['claude-opus-4-1', 'gpt-5'])
    expect(w.grantOf('claude-opus-4-1')).toBe('g1')
    expect(w.grantOf('gpt-5')).toBe('g2')
    expect(w.grantOf('other')).toBeUndefined()
  })

  it('counts only a forbid for everyone on a model: nothing else withholds it from all', () => {
    const w = withheldFrom([
      grant({ id: 'a', effect: 'allow' }),
      grant({ id: 'b', subject_kind: 'role', subject_ref: 'viewer' }),
      grant({ id: 'c', target_kind: 'model_group', target_ref: 'frontier' }),
    ])
    expect(w.refs.size).toBe(0)
  })
})

describe('isWithheld', () => {
  const refs = new Set(['claude-sonnet-5-5'])

  it('matches a model id as the engine does: any case, and its [1m] variant is the same model', () => {
    expect(isWithheld(refs, 'claude-sonnet-5-5')).toBe(true)
    expect(isWithheld(refs, 'Claude-Sonnet-5-5')).toBe(true)
    expect(isWithheld(refs, 'claude-sonnet-5-5[1m]')).toBe(true)
    expect(isWithheld(refs, 'claude-sonnet-5-5-20260101')).toBe(false)
    expect(isWithheld(refs, 'claude-opus-5-5')).toBe(false)
    expect(isWithheld(refs, '')).toBe(false)
  })
})
