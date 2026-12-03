// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// V8: in Settings > Modules a module's state is a word with its dot (StatusChip), never
// a boxed badge and never dimming alone.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { queryKeys } from '@/lib/api'
import { createTestQueryClient, renderIntel, screen } from '@/test/intel'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => true }),
}))

import { ModulesSettings, modulesApi } from './modules-settings'

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(modulesApi, 'get').mockResolvedValue({
    modules: [
      {
        name: 'sessions',
        selected: true,
        running: true,
        always_on: true,
        applies_live: true,
      },
      { name: 'finops', selected: true, running: true, applies_live: true },
      {
        name: 'inventory',
        selected: false,
        running: false,
        applies_live: true,
      },
    ],
    running_sessions: 0,
  })
})

describe('a module that is off, in Settings > Modules', () => {
  // The word is the concept's (CONCEPT.md, «Module off»: listed «Desactivado», en «Disabled»).
  it('reads «Disabled» as a dot and a word; one that runs reads «On»', async () => {
    const queryClient = createTestQueryClient()
    queryClient.setQueryData(queryKeys.serverInfo, {
      edition: 'enterprise',
      licensed_edition: 'business',
      license: { status: 'valid' },
    })
    renderIntel(<ModulesSettings />, { queryClient })
    await screen.findByRole('switch', { name: 'Sessions' })
    const list = screen.getByRole('region', { name: 'Modules' })
    const row = (name: string) =>
      list.querySelector<HTMLElement>(`[data-module="${name}"]`)!
    const off = row('inventory').querySelector('[data-slot="status-chip"]')
    expect(off).toHaveTextContent('Disabled')
    expect(off!.querySelector('[data-slot="status-dot"]')).not.toBeNull()
    // Nothing about the row is dimmed, the switch's own disabled style apart.
    const dimmed = [...row('inventory').querySelectorAll('*')].filter(
      (el) =>
        !el.closest('[role="switch"]') &&
        /opacity-/.test(el.className.toString()),
    )
    expect(dimmed).toHaveLength(0)
    expect(
      row('finops').querySelector('[data-slot="status-chip"]'),
    ).toHaveTextContent('On')
  })
})
