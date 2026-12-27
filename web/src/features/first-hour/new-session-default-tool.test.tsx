// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// With no default to keep and no tool ready, New session opens on a tool installed here and
// says what it still needs, never on a tool this server does not have (on 1.0.0 the form
// opened on Claude Code, not installed, while OpenCode was).
import { screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders } from '@/test/intel'

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '',
  useRouter: () => undefined,
}))
vi.mock('./api', async (orig) => ({
  ...((await orig()) as Record<string, unknown>),
  signInApi: {
    status: (driver: string) =>
      Promise.resolve({ driver, installed: false, signed_in: false }),
  },
}))

import { agentOpsApi } from '@/lib/api/sessions/api'
import { useTenantStore } from '@/stores/tenant'
import { StartSessionForm } from './first-hour'
import { readinessOf } from './readiness.fixture'
import { sessionTools, toolName } from './api'

const AUTH = { activeTenant: 'tnt-a', can: () => true, isSuperadmin: false }

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ activeTenant: 'tnt-a' })
})

describe('the tool New session opens on', () => {
  it('is the tool installed here when none is ready, with what it still needs', async () => {
    const notInstalled = Object.fromEntries(
      sessionTools()
        .filter((d) => d !== 'opencode')
        .map((d) => [
          d,
          {
            code: 'tool_not_installed',
            message: `Install ${toolName(d)} first, under AI tools.`,
          },
        ]),
    )
    vi.spyOn(agentOpsApi, 'toolsReadiness').mockResolvedValue(
      readinessOf({
        ...notInstalled,
        opencode: {
          code: 'nothing_to_run_on',
          message: 'OpenCode has nothing to run on yet: add an API key.',
        },
      }),
    )
    renderWithProviders(<StartSessionForm />, { auth: AUTH })
    expect(
      await screen.findByText(/OpenCode has nothing to run on yet/),
    ).toBeInTheDocument()
    expect(
      screen.queryByText('Install Claude Code first, under AI tools.'),
    ).toBeNull()
  })
})
