// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// (B5 step 8): a server whose licence lapsed or is lower deletes nothing, and the
// Edition page says once what runs above its edition, by the edition each needs.
import { screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import './i18n'

const api = vi.hoisted(() => ({ getEditionSummary: vi.fn() }))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: { ...actual.consoleApi, ...api } }
})

import { EditionSummary } from './edition-summary'

describe('the edition summary', () => {
  beforeEach(() => api.getEditionSummary.mockReset())

  it('names what runs above a lapsed licence, by the edition each needs, and that nothing is deleted', async () => {
    api.getEditionSummary.mockResolvedValue({
      edition: 'community',
      needs: [
        {
          edition: 'engineer',
          capabilities: [{ capability: 'evals', title: 'Evals' }],
        },
        {
          edition: 'business',
          capabilities: [
            { capability: 'finops', title: 'FinOps' },
            { capability: 'orchestration', title: 'Orchestration' },
          ],
        },
      ],
    })
    renderIntel(<EditionSummary />)
    const section = await screen.findByRole('region', {
      name: 'Running above this edition',
    })
    expect(section).toHaveTextContent(
      'These run on this server and need more than Olivares AI Community. Nothing is deleted: what they store stays readable and exportable; only adding to them stops.',
    )
    const rows = within(section).getAllByRole('listitem')
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('Needs Olivares AI Engineer')
    expect(rows[0]).toHaveTextContent('Evals')
    expect(rows[1]).toHaveTextContent('Needs Olivares AI Business')
    // In the console's own words for each module (finops is «Cost» here), the engine's title
    // only where the console has none.
    expect(rows[1]).toHaveTextContent('Cost, Orchestration')
    expect(api.getEditionSummary).toHaveBeenCalledTimes(1)
  })

  it('draws nothing while every running module is covered', async () => {
    api.getEditionSummary.mockResolvedValue({ edition: 'business', needs: [] })
    const { container } = renderIntel(<EditionSummary />)
    await waitFor(() => expect(api.getEditionSummary).toHaveBeenCalled())
    expect(container.querySelector('[data-slot="edition-summary"]')).toBeNull()
  })
})
