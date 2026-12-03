// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { http } from '@/lib/api/client'
import { renderWithProviders } from '@/test/intel'
import { MCPGatewayTab } from './mcp-gateway-tab'
import './i18n'

const server = vi.hoisted(() => ({
  isSuccess: false,
  data: undefined as unknown,
}))
vi.mock('@/lib/hooks/use-server-info', () => ({ useServerInfo: () => server }))

it.each(['absent', 'pending'])(
  'shows the edition without a gateway request with licence %s',
  async (state) => {
    server.isSuccess = state === 'absent'
    server.data = server.isSuccess
      ? { edition: 'community', licensed_edition: 'community' }
      : undefined
    const get = vi.spyOn(http, 'get')
    const remove = vi.spyOn(http, 'delete')
    try {
      // A tenant administrator, through the real auth context.
      renderWithProviders(<MCPGatewayTab />, {
        auth: {
          activeTenant: 'tenant-one',
          can: (p: string) => p === 'tenant:admin',
        },
      })
      expect(await screen.findByText(/Olivares AI Engineer/)).toBeVisible()
      expect(screen.queryByRole('article')).toBeNull()
      expect(
        screen.queryByRole('button', { name: /remove|add MCP server/i }),
      ).toBeNull()
      for (const spy of [get, remove]) {
        expect(
          spy.mock.calls.filter(([path]) =>
            String(path).startsWith('/v1/console/mcp-gateway'),
          ),
        ).toHaveLength(0)
      }
    } finally {
      get.mockRestore()
      remove.mockRestore()
    }
  },
)
