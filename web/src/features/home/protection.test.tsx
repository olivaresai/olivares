// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What protects this server, on Overview, in the words of the posture page: each part has its
// name and its state, and never the key of a word the page no longer has.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import { postureApi, type SecurityPosture } from '@/features/posture/api'
import { renderWithProviders } from '@/test/intel'
import { Protection } from './protection'

type Confinement = NonNullable<SecurityPosture['confinement']>

const given = { state: 'given' as const, reason: '', remedy: '' }

/** The rows of the card, each as its name and its state, for a host that confines as `found`. */
async function rows(found: Partial<Confinement>) {
  vi.spyOn(postureApi, 'get').mockResolvedValue({
    confinement: {
      default: 'native',
      available: ['native'],
      folder: { mode: 'landlock', abi: 7, reason: '' },
      launches_refused: false,
      ceilings: { state: 'applied', reason: '' },
      mounts: given,
      process_view: given,
      ...found,
    },
    sign_in: { admin_step_up_asks: 'none' },
    audit: { ok: true },
    enforcement: { points: [{}, {}, {}], points_on: 2 },
  } as unknown as SecurityPosture)
  renderWithProviders(<Protection />, {
    auth: {
      activeTenant: 't1',
      can: (permission) => permission === 'audit:read',
    },
  })
  const list = within(await screen.findByRole('list'))
  return list
    .getAllByRole('listitem')
    .map((row) => [...row.children].map((part) => part.textContent))
}

afterEach(() => vi.restoreAllMocks())

describe('what protects this server', () => {
  it.each<[string, Partial<Confinement>]>([
    ['Containers', { available: ['native', 'container'] }],
    ['Folder', {}],
    ['Host only', { folder: { mode: 'none', abi: 0, reason: 'no Landlock' } }],
    ['Sessions blocked', { launches_refused: true }],
  ])('names the confinement and says %s', async (state, found) => {
    expect(await rows(found)).toEqual([
      ['Confinement', state],
      ['Sign-in', 'Password'],
      ['Signed record', 'Intact'],
      ['Enforcement points on', '2 of 3'],
    ])
  })
})
