// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// dev row 3, as the release owner decided it: sessions never inherit the engine's own
// environment, so at first run a key found there is offered as «Use this key for my
// sessions». One click asks the engine to copy it into the person's own account; the key
// never travels through the browser. On a server several people use, each person signs in
// with their own account, and the first screen says so.
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient } from '@/test/intel'

const auth = vi.hoisted(() => ({
  tenant: 'tnt-a' as string | null,
  holds: (_permission: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (permission: string) => auth.holds(permission),
    isSuperadmin: true,
    activeTenant: auth.tenant,
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: () => '',
  useRouter: () => undefined,
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}))

import { http } from '@/lib/api'
import { EngineKeyStep } from './engine-key'

const ENGINE_KEYS = '/v1/m/sessions/engine-keys'

function stubList(answer: unknown) {
  return vi
    .spyOn(http, 'get')
    .mockImplementation((path: string) =>
      path === ENGINE_KEYS
        ? Promise.resolve(answer as never)
        : Promise.reject(new Error(`unexpected read ${path}`)),
    )
}

function tree(qc: QueryClient) {
  return (
    <QueryClientProvider client={qc}>
      <EngineKeyStep />
    </QueryClientProvider>
  )
}

function client() {
  return createTestQueryClient()
}

beforeEach(() => {
  vi.restoreAllMocks()
  auth.tenant = 'tnt-a'
  auth.holds = () => true
  onlineManager.setOnline(true)
})

describe('the key in the engine environment', () => {
  it('is never asked of a member, who may not take a key for an account of their own', async () => {
    // A member's New session dialog asked and drew the 403 «You do not have access».
    auth.holds = (permission) => permission !== 'sessions:own-account:write'
    const get = stubList({
      items: [{ driver: 'claude', variable: 'ANTHROPIC_API_KEY' }],
      per_person: false,
    })
    const { container } = render(tree(client()))
    await act(async () => {})
    expect(get).not.toHaveBeenCalled()
    expect(container).toBeEmptyDOMElement()
  })

  it('is offered by its variable, and one click asks the engine to take it', async () => {
    const get = stubList({
      items: [{ driver: 'claude', variable: 'ANTHROPIC_API_KEY' }],
      per_person: false,
    })
    const post = vi.spyOn(http, 'post').mockResolvedValue({
      account_ref: 'ppf_1',
      driver: 'claude',
    } as never)
    render(tree(client()))
    expect(
      await screen.findByText(
        'This server has a key for Claude Code in ANTHROPIC_API_KEY.',
      ),
    ).toBeVisible()
    expect(get).toHaveBeenCalledWith(
      ENGINE_KEYS,
      expect.objectContaining({ tenant: 'tnt-a' }),
    )
    await userEvent
      .setup()
      .click(
        screen.getByRole('button', { name: 'Use this key for my sessions' }),
      )
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    const [path, body, opts] = post.mock.calls[0]!
    expect(path).toBe(`${ENGINE_KEYS}/claude/adopt`)
    // The browser never carries the key: the engine copies it.
    expect(body).toBeUndefined()
    expect(opts).toEqual(expect.objectContaining({ tenant: 'tnt-a' }))
  })

  it('goes out with the organization it was asked in, across a tenant switch', async () => {
    stubList({
      items: [{ driver: 'claude', variable: 'ANTHROPIC_API_KEY' }],
      per_person: false,
    })
    const post = vi
      .spyOn(http, 'post')
      .mockResolvedValue({ account_ref: 'ppf_1' } as never)
    const qc = client()
    const view = render(tree(qc))
    const user = userEvent.setup()
    const take = await screen.findByRole('button', {
      name: 'Use this key for my sessions',
    })
    onlineManager.setOnline(false)
    await user.click(take)
    expect(post).not.toHaveBeenCalled()
    auth.tenant = 'tnt-b'
    view.rerender(tree(qc))
    act(() => onlineManager.setOnline(true))
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post.mock.calls[0]![2]).toEqual(
      expect.objectContaining({ tenant: 'tnt-a' }),
    )
  })

  it('says nothing when the engine offers no key', async () => {
    const get = stubList({ items: [], per_person: false })
    render(tree(client()))
    await waitFor(() => expect(get).toHaveBeenCalled())
    expect(
      screen.queryByRole('button', { name: 'Use this key for my sessions' }),
    ).toBeNull()
    expect(screen.queryByText(/each person signs in/)).toBeNull()
  })
})

describe('a server several people use', () => {
  it('says each person signs in with their own account, with the way there', async () => {
    stubList({ items: [], per_person: true })
    render(tree(client()))
    expect(
      await screen.findByText(
        'On this server, each person signs in with their own account.',
      ),
    ).toBeVisible()
    expect(screen.getByRole('link', { name: 'Your accounts' })).toHaveAttribute(
      'href',
      '/',
    )
  })
})
