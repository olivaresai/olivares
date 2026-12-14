// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Design first-hour check: New session > More options lets a tenant administrator give the
// session secrets that agents use (env/…) as environment variables, by name. Nobody else
// sees the choice, and no value is ever read back.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { SecretEnvChoice } from './api'

const auth = vi.hoisted(() => ({ admin: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (p: string) => p === 'tenant:admin' && auth.admin,
    activeTenant: 'tnt-a',
    principal: { user_id: 'user-a' },
    isSuperadmin: false,
  }),
}))
const consoleApi = vi.hoisted(() => ({ listSecrets: vi.fn() }))
vi.mock('@/features/console/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/console/api')>()),
  consoleApi,
}))

import { SessionSecrets, envNameFor } from './session-secrets'
import './i18n'

// Every value the picker hands back, in order; the last one is what a launch would send.
const changes: SecretEnvChoice[][] = []
const chosen = () => changes[changes.length - 1] ?? []
function Harness({ initial = [] }: { initial?: SecretEnvChoice[] }) {
  const [value, setValue] = useState<SecretEnvChoice[]>(initial)
  return (
    <SessionSecrets
      value={value}
      onChange={(next) => {
        changes.push(next)
        setValue(next)
      }}
    />
  )
}
function wrap(initial?: SecretEnvChoice[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <Harness initial={initial} />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  auth.admin = true
  changes.length = 0
  consoleApi.listSecrets.mockReset()
  consoleApi.listSecrets.mockResolvedValue({
    sealer_available: true,
    secrets: [
      { name: 'env/github', hint: 'ab12' },
      { name: 'mcp/jira', hint: 'cd34' },
    ],
  })
})

describe('New session: secrets that agents use as environment variables', () => {
  it('offers the session secrets only, and gives one by name with a variable', async () => {
    wrap()
    const use = await screen.findByRole('checkbox', { name: /env\/github/ })
    expect(screen.queryByText('mcp/jira')).toBeNull()
    await userEvent.click(use)
    expect(chosen()).toEqual([{ env: 'GITHUB', secret: 'env/github' }])
    const variable = screen.getByRole('textbox', { name: /env\/github/ })
    await userEvent.clear(variable)
    await userEvent.type(variable, 'GITHUB_TOKEN')
    expect(chosen()).toEqual([{ env: 'GITHUB_TOKEN', secret: 'env/github' }])
    await userEvent.click(use)
    expect(chosen()).toEqual([])
  })

  // A session is given the kind of secret agents use, never a vault's: the field says so in
  // the person's words and does not call them vault secrets. It says plainly that the agent
  // holds the value, where the product withholds it, and which handing keeps it out of the
  // session altogether.
  it('says the kind of secret a session is given: agents use it; nobody reads it', async () => {
    wrap()
    await screen.findByRole('checkbox', { name: /env\/github/ })
    expect(
      screen.getByText(
        "Agents use it; nobody reads it. The session receives each chosen secret in the variable you name, so its agent holds the value: it can print it, and what it writes into the folder stays there. Olivares AI withholds the value from the session's transcript, its tool's files once it ends, the log, the record and backups. To keep a value out of a session altogether, grant the secret with the HTTPS address where it is used: the session then holds a stand-in, and the server adds the value to its requests to that address.",
      ),
    ).toBeInTheDocument()
    expect(document.body).not.toHaveTextContent(/vault/i)
  })

  it('says the list failed instead of showing an empty choice', async () => {
    consoleApi.listSecrets.mockRejectedValue(new Error('refused'))
    wrap()
    expect(
      await screen.findByText(/did not answer the secrets list/i),
    ).toBeInTheDocument()
    expect(screen.queryByText(/No session secrets yet/i)).toBeNull()
    expect(screen.queryByRole('checkbox')).toBeNull()
  })

  it('keeps a chosen secret the list no longer shows, visible and removable', async () => {
    // A secret chosen from an earlier list (deleted since, or another tenant's):
    // it stays chosen and shown, never silently dropped from the launch.
    wrap([
      { env: 'GITHUB', secret: 'env/github' },
      { env: 'OLD', secret: 'env/retired' },
    ])
    const gone = await screen.findByRole('checkbox', { name: /env\/retired/ })
    expect(gone).toBeChecked()
    await userEvent.click(gone)
    expect(chosen()).toEqual([{ env: 'GITHUB', secret: 'env/github' }])
  })

  it('is not offered to someone who may not manage the tenant secrets', () => {
    auth.admin = false
    wrap()
    expect(screen.queryByRole('checkbox')).toBeNull()
    expect(consoleApi.listSecrets).not.toHaveBeenCalled()
  })

  it('derives a variable name a shell accepts from the secret name', () => {
    expect(envNameFor('env/github-token')).toBe('GITHUB_TOKEN')
    expect(envNameFor('env/aws/secret.key')).toBe('AWS_SECRET_KEY')
    expect(envNameFor('env/1password')).toBe('_1PASSWORD')
  })
})
