// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What a choice in the model's panel asks the engine to change: only what differs from the
// session, and nothing the engine cannot be told.
import { describe, expect, it } from 'vitest'
import type { ProfileModelDTO, RunDTO } from '@/lib/api/sessions/types'
import { switchChoice } from './live-switch-api'

const run = (over: Partial<RunDTO> = {}) =>
  ({
    run_ref: 'run_1',
    state: 'idle',
    provider_driver: 'claude',
    provider_profile_ref: 'ppf_a',
    model_ref: 'opus-5-5',
    effort: 'medium',
    ...over,
  }) as RunDTO
const listed = (over: Partial<ProfileModelDTO>) => over as ProfileModelDTO
const known = (over: Partial<Parameters<typeof switchChoice>[2]> = {}) => ({
  model: 'opus-5-5',
  start: listed({ id: 'opus-5-5' }),
  defaultEffort: 'high',
  ...over,
})

describe('switchChoice', () => {
  it('carries only what changes', () => {
    expect(
      switchChoice(run(), { model: 'haiku-5-5', effort: 'medium' }, known()),
    ).toEqual({ model: 'haiku-5-5' })
    expect(
      switchChoice(run(), { model: 'opus-5-5', effort: 'high' }, known()),
    ).toEqual({ effort: 'high' })
    expect(
      switchChoice(run(), { model: 'haiku-5-5', effort: 'low' }, known()),
    ).toEqual({ model: 'haiku-5-5', effort: 'low' })
  })

  it('asks nothing when nothing changes', () => {
    expect(
      switchChoice(run(), { model: 'opus-5-5', effort: 'medium' }, known()),
    ).toBeNull()
  })

  it('takes the listed name of the model the session recorded for the same model', () => {
    expect(
      switchChoice(
        run({ model_ref: 'claude-opus-5-5' }),
        { model: 'opus', effort: 'medium' },
        known({
          model: 'claude-opus-5-5',
          start: listed({ id: 'opus', launch_model: 'claude-opus-5-5' }),
        }),
      ),
    ).toBeNull()
  })

  it("names the tool's default by the model and effort its list starts on", () => {
    expect(
      switchChoice(
        run({ model_ref: 'haiku-5-5' }),
        { model: '', effort: '' },
        known({ model: 'haiku-5-5' }),
      ),
    ).toEqual({ model: 'opus-5-5', effort: 'high' })
  })

  it('cannot ask for a default no list names', () => {
    expect(
      switchChoice(
        run(),
        { model: '', effort: 'medium' },
        known({ start: undefined }),
      ),
    ).toBeNull()
  })

  it('names another account, with the model and effort chosen for it', () => {
    expect(
      switchChoice(
        run(),
        { profile: 'ppf_b', model: 'opus-5-5', effort: '' },
        known(),
      ),
    ).toEqual({ provider_profile_ref: 'ppf_b', model: 'opus-5-5' })
    expect(
      switchChoice(
        run(),
        { profile: 'ppf_a', model: 'opus-5-5', effort: 'medium' },
        known(),
      ),
    ).toBeNull()
  })

  it('asks nothing of a session that is starting, gone or on no account', () => {
    const choice = { model: 'haiku-5-5', effort: 'medium' }
    for (const over of [
      { state: 'pending' },
      { state: 'cleaned' },
      { provider_profile_ref: undefined },
    ] as Partial<RunDTO>[])
      expect(switchChoice(run(over), choice, known())).toBeNull()
    // At rest it can still be changed: the tool starts on the new choice.
    expect(switchChoice(run({ state: 'stopped' }), choice, known())).toEqual({
      model: 'haiku-5-5',
    })
  })
})
