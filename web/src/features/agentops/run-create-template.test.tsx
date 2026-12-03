// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// the launch dialog is where a workspace template becomes a restriction. What
// matters here is what leaves the browser: a template ID and nothing else. The terms
// themselves (the tool allowlist, the duration ceiling, the DLP floor) are read from
// the stored template by the ENGINE, because a client that could post its own
// allowlist could post an empty one.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1', can: () => true }),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    agentOpsApi: {
      createRun: vi.fn(),
      listWorkspaces: vi.fn(),
      listProfiles: vi.fn(),
      profileLaunchReadiness: vi.fn(),
    },
  }
})
vi.mock('@tanstack/react-router', async (orig) => ({
  ...(await orig<typeof import('@tanstack/react-router')>()),
  useNavigate: () => vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { fixtureReadiness } from './launch-readiness.fixture'
import { RunCreateDialog } from './run-create-dialog'

function wrap(initialTemplateId?: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <RunCreateDialog
        open
        onOpenChange={vi.fn()}
        initialTemplateId={initialTemplateId}
      />
    </QueryClientProvider>,
  )
}

/** The template choice and the profile's requirements in full are
 * under Advanced options; a template opened from the catalog opens them. */
async function openAdvanced() {
  const toggle = await screen.findByRole('button', { name: 'Advanced options' })
  if (toggle.getAttribute('aria-expanded') !== 'true')
    await userEvent.click(toggle)
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(agentOpsApi.listWorkspaces).mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.mocked(agentOpsApi.listProfiles).mockResolvedValue({
    items: [
      {
        profile_ref: 'ppf_a',
        driver: 'claude',
        environment_ref: 'xenv_1',
        display_name: 'Home A',
        state: 'active',
        local_environment: true,
        operable: true,
      },
    ],
    has_more: false,
  })
  vi.mocked(agentOpsApi.createRun).mockResolvedValue({} as never)
  vi.mocked(agentOpsApi.profileLaunchReadiness).mockResolvedValue(
    fixtureReadiness(),
  )
})

afterEach(() => vi.unstubAllGlobals())

describe('templates in the Community session launch', () => {
  it.each(['absent', 'pending'])(
    'names Engineer without sending catalogue requests while the licence is %s',
    async (state) => {
      const paths: string[] = []
      vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
        const path = new URL(
          input instanceof Request ? input.url : String(input),
          'http://localhost',
        ).pathname
        paths.push(path)
        if (path.endsWith('/server-info') && state === 'pending')
          return new Promise<Response>(() => {})
        if (path.endsWith('/server-info'))
          return Response.json({
            edition: 'community',
            licensed_edition: 'community',
          })
        return Response.json({ items: [], has_more: false })
      })
      wrap('persisted-template')
      await openAdvanced()
      expect(
        await screen.findByText(
          /Session template management is part of Olivares AI Engineer/,
        ),
      ).toBeVisible()
      expect(screen.queryByRole('combobox', { name: 'Template' })).toBeNull()
      expect(screen.getByRole('button', { name: /^start$/i })).toBeDisabled()
      await waitFor(() => expect(agentOpsApi.listProfiles).toHaveBeenCalled())
      expect(
        paths.filter((path) => path.startsWith('/v1/m/sessions/templates')),
      ).toEqual([])
    },
  )
})
