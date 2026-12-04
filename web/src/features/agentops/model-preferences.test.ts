// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person's model list for one profile: which of the tool's models the pickers offer, in
// what order, and the models they added that the tool does not list.
import { describe, expect, it } from 'vitest'
import {
  applyPreferences,
  decodePreferences,
  encodePreferences,
  isOffered,
  moveModel,
  NO_PREFERENCES,
  setOffered,
} from './model-preferences'
import type { ProfileModelDTO } from '@/lib/api/sessions/types'

const m = (id: string): ProfileModelDTO => ({ id })
const models = [m('opus'), m('sonnet'), m('haiku')]
const ids = (list: readonly ProfileModelDTO[]) => list.map((x) => x.id)

describe('model preferences', () => {
  it("offers the tool's models in the tool's order when nothing is set", () => {
    expect(ids(applyPreferences(models, NO_PREFERENCES))).toEqual([
      'opus',
      'sonnet',
      'haiku',
    ])
  })

  it('drops hidden models, puts ordered ones first and adds custom models last', () => {
    const prefs = {
      hidden: ['sonnet'],
      order: ['haiku', 'opus'],
      custom: ['my-model', 'opus'],
    }
    expect(ids(applyPreferences(models, prefs))).toEqual([
      'haiku',
      'opus',
      'my-model',
    ])
    // The management list keeps the hidden ones, so they can be switched back on.
    expect(ids(applyPreferences(models, prefs, true))).toEqual([
      'haiku',
      'opus',
      'sonnet',
      'my-model',
    ])
  })

  it('moves a model one place and leaves the first one where it is', () => {
    const shown = ['opus', 'sonnet', 'haiku']
    expect(moveModel(shown, 'haiku', -1)).toEqual(['opus', 'haiku', 'sonnet'])
    expect(moveModel(shown, 'opus', -1)).toEqual(shown)
  })

  it('reads a stored value of this profile only, and nothing from a malformed one', () => {
    const raw = JSON.stringify({
      version: 1,
      profiles: { ppf_b: { hidden: ['sonnet'], order: [], custom: ['x'] } },
    })
    expect(decodePreferences(raw, 'ppf_b').hidden).toEqual(['sonnet'])
    expect(decodePreferences(raw, 'ppf_c')).toEqual(NO_PREFERENCES)
    expect(decodePreferences('{not json', 'ppf_b')).toEqual(NO_PREFERENCES)
  })
})

// The Models table has one switch per model, over every profile whose list holds it:
// off hides the model in each of them, on shows it again in each.
describe('one switch over several profiles', () => {
  const raw = (hiddenBy: Record<string, string[]>) =>
    Object.entries(hiddenBy).reduce<string | null>(
      (value, [ref, hidden]) =>
        encodePreferences(value, ref, { ...NO_PREFERENCES, hidden }),
      null,
    )

  it('is on while any of its profiles offers the model, off when all hide it', () => {
    expect(isOffered(null, ['a', 'b'], 'opus')).toBe(true)
    expect(isOffered(raw({ a: ['opus'] }), ['a', 'b'], 'opus')).toBe(true)
    expect(
      isOffered(raw({ a: ['opus'], b: ['opus'] }), ['a', 'b'], 'opus'),
    ).toBe(false)
    // Another model hidden says nothing of this one.
    expect(
      isOffered(raw({ a: ['sonnet'], b: ['sonnet'] }), ['a', 'b'], 'opus'),
    ).toBe(true)
  })

  it('hides the model in every profile, and shows it again in every profile', () => {
    const off = setOffered(null, ['a', 'b'], 'opus', false)
    expect(decodePreferences(off, 'a').hidden).toEqual(['opus'])
    expect(decodePreferences(off, 'b').hidden).toEqual(['opus'])
    expect(isOffered(off, ['a', 'b'], 'opus')).toBe(false)
    const on = setOffered(off, ['a', 'b'], 'opus', true)
    expect(decodePreferences(on, 'a')).toEqual(NO_PREFERENCES)
    expect(isOffered(on, ['a', 'b'], 'opus')).toBe(true)
  })

  it('changes only the hidden list of the profiles it is given', () => {
    const start = encodePreferences(
      encodePreferences(null, 'a', {
        hidden: ['haiku'],
        order: ['sonnet', 'opus'],
        custom: ['mine'],
      }),
      'other',
      { ...NO_PREFERENCES, hidden: ['opus'] },
    )
    const next = setOffered(start, ['a'], 'opus', false)
    expect(decodePreferences(next, 'a')).toEqual({
      hidden: ['haiku', 'opus'],
      order: ['sonnet', 'opus'],
      custom: ['mine'],
    })
    expect(decodePreferences(next, 'other').hidden).toEqual(['opus'])
    // Off twice is off once.
    expect(
      decodePreferences(setOffered(next, ['a'], 'opus', false), 'a').hidden,
    ).toEqual(['haiku', 'opus'])
  })

  it('has nothing to switch without a profile', () => {
    expect(setOffered(null, [], 'opus', false)).toBeNull()
  })
})

// A model withheld for everyone by an administrator is not offered by a picker, whatever the
// person's own list says; the management list keeps it, so it can be shown as locked.
describe('applyPreferences with models withheld for everyone', () => {
  const withheld = new Set(['sonnet'])

  it('leaves a withheld model out of the pickers, and in the management list', () => {
    expect(
      ids(applyPreferences(models, NO_PREFERENCES, false, withheld)),
    ).toEqual(['opus', 'haiku'])
    expect(
      ids(applyPreferences(models, NO_PREFERENCES, true, withheld)),
    ).toEqual(['opus', 'sonnet', 'haiku'])
  })

  it('keeps a withheld model out even when the person put it first or added it', () => {
    const prefs = { hidden: [], order: ['sonnet'], custom: ['sonnet'] }
    expect(ids(applyPreferences(models, prefs, false, withheld))).toEqual([
      'opus',
      'haiku',
    ])
  })
})

// A member reads no model-access grants, so the engine marks in the member's own
// catalog the models the member may not run; a picker leaves them out all the same.
describe('applyPreferences with models the engine marks withheld for the reader', () => {
  const marked: ProfileModelDTO[] = [
    { id: 'opus' },
    { id: 'sonnet', withheld: true },
    { id: 'haiku' },
  ]

  it('leaves a marked model out of the pickers with no grants read, and in the management list', () => {
    expect(ids(applyPreferences(marked, NO_PREFERENCES))).toEqual([
      'opus',
      'haiku',
    ])
    expect(ids(applyPreferences(marked, NO_PREFERENCES, true))).toEqual([
      'opus',
      'sonnet',
      'haiku',
    ])
  })

  it('keeps a marked model out even when the person put it first', () => {
    const prefs = { hidden: [], order: ['sonnet'], custom: [] }
    expect(ids(applyPreferences(marked, prefs))).toEqual(['opus', 'haiku'])
  })
})
