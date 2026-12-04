// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders } from '@/test/intel'
import GovernanceView from './governance-view'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

afterEach(() => vi.unstubAllGlobals())

describe('emergency access on the Community rules page', () => {
  it.each(['absent', 'pending'])(
    'names Business and sends no emergency request with a %s licence',
    async (state) => {
      const requests: string[] = []
      vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
        const url = input instanceof Request ? input.url : String(input)
        const path = new URL(url, 'http://localhost').pathname
        requests.push(path)
        if (path.endsWith('/server-info')) {
          if (state === 'pending') return new Promise<Response>(() => {})
          return Response.json({
            edition: 'community',
            licensed_edition: 'community',
          })
        }
        if (path.endsWith('/governance/policies'))
          return Response.json({ items: [], has_more: false })
        throw new Error('Unexpected request ' + path)
      })
      renderWithProviders(<GovernanceView />, {
        auth: {
          activeTenant: 'tenant-one',
          isSuperadmin: false,
          can: (permission) => permission === 'governance:breakglass:read',
        },
      })
      await waitFor(() =>
        expect(requests.some((path) => path.endsWith('/server-info'))).toBe(
          true,
        ),
      )
      expect(
        await screen.findByText(
          /Emergency access is part of Olivares AI Business/,
        ),
      ).toBeVisible()
      expect(
        screen.queryByRole('tab', { name: /emergency access/i }),
      ).toBeNull()
      expect(screen.queryByRole('button', { name: /activate/i })).toBeNull()
      expect(
        requests.filter((path) =>
          path.startsWith('/v1/m/governance/breakglass'),
        ),
      ).toEqual([])
    },
  )
})
