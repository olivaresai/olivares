// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders } from '@/test/intel'
import { SecretGrants } from './secret-grants'

afterEach(() => vi.unstubAllGlobals())

describe('the grant section in a Community build', () => {
  it.each(['absent', 'pending'])(
    'explains Engineer without reading stored grants when the licence is %s',
    async (state) => {
      const requests: string[] = []
      vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
        const path = new URL(
          input instanceof Request ? input.url : String(input),
          'http://localhost',
        ).pathname
        requests.push(path)
        if (path.endsWith('/server-info')) {
          if (state === 'pending') return new Promise<Response>(() => {})
          return Response.json({
            edition: 'community',
            licensed_edition: 'community',
          })
        }
        throw new Error('Unexpected request ' + path)
      })
      renderWithProviders(<SecretGrants />, {
        auth: {
          activeTenant: 't-a',
          can: (permission) =>
            [
              'tenant:admin',
              'membership:read',
              'governance:session-secret:read',
              'governance:session-secret:admin',
            ].includes(permission),
        },
      })
      expect(
        await screen.findByText(
          /Granting a secret that agents use is part of Olivares AI Engineer/,
        ),
      ).toBeVisible()
      await waitFor(() =>
        expect(requests.some((path) => path.endsWith('/server-info'))).toBe(
          true,
        ),
      )
      expect(
        requests.filter((path) =>
          path.startsWith('/v1/m/governance/session-secrets'),
        ),
      ).toEqual([])
      expect(requests).not.toContain('/v1/groups')
      expect(requests).not.toContain('/v1/agent-groups')
      expect(
        screen.queryByRole('button', {
          name: /remove the grant|let it be granted/i,
        }),
      ).toBeNull()
    },
  )
})
