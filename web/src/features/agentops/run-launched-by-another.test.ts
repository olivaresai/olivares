// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A session another person launched keeps its ledger, transcript and catalog theirs: the engine
// answers 404 to anyone else, so Overview asks none of them (the pre-RC4 gallery logged one 404
// per such session on a Business administrator's Overview).
import { expect, it } from 'vitest'
import { launchedByAnother } from './run-state-word'

it('is another person only for a run a different person launched', () => {
  const by = (kind: string, user_id?: string) => ({
    acts_for: { kind, user_id } as never,
  })
  expect(launchedByAnother(by('user', 'u-ana'), 'u-admin')).toBe(true)
  expect(launchedByAnother(by('user', 'u-ana'), undefined)).toBe(true)
  expect(launchedByAnother(by('user', 'u-admin'), 'u-admin')).toBe(false)
  // Nobody launched it, or it predates the launcher record: not another person's.
  expect(launchedByAnother(by('automation'), 'u-admin')).toBe(false)
  expect(launchedByAnother(by('unknown'), 'u-admin')).toBe(false)
  expect(launchedByAnother({}, 'u-admin')).toBe(false)
  expect(launchedByAnother(undefined, 'u-admin')).toBe(false)
})
