// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders } from '@/test/intel'
import { PoliciesView } from './policies-view'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

afterEach(() => vi.unstubAllGlobals())

describe('policy export on the Community rules page', () => {
  it.each(['absent', 'pending'])(
    'names Business and sends no export request with a %s licence',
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
      renderWithProviders(<PoliciesView />, {
        auth: {
          activeTenant: 'tenant-one',
          isSuperadmin: false,
          can: (permission) =>
            [
              'governance:policy:read',
              'governance:agentcore-export:admin',
            ].includes(permission),
        },
      })
      await waitFor(() =>
        expect(requests.some((path) => path.endsWith('/server-info'))).toBe(
          true,
        ),
      )
      expect(
        await screen.findByText(
          /AgentCore export is part of Olivares AI Business/,
        ),
      ).toBeVisible()
      expect(
        screen.queryByRole('button', { name: /compute.*plan|apply.*plan/i }),
      ).toBeNull()
      expect(
        requests.filter((path) =>
          path.startsWith('/v1/m/governance/agentcore-export/'),
        ),
      ).toEqual([])
    },
  )
})
