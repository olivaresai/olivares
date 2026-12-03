// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Business hosts custom policies; lower editions retain their built-in rule editor.
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { PolicyDTO } from './types'

const authState = vi.hoisted(() => ({
  activeTenant: 't1' as string | null,
  can: (p: string): boolean => p !== 'governance:rbac:read',
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
const api = vi.hoisted(() => ({ listPolicies: vi.fn() }))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, governanceApi: { ...actual.governanceApi, ...api } }
})
// The build decides the slot: a Community build has no policy-as-code fill.
const slot = vi.hoisted(() => ({ value: undefined as unknown }))
vi.mock('@/features/edition-slots', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/edition-slots')>()
  return {
    ...actual,
    EDITION_SLOTS: new Proxy(actual.EDITION_SLOTS, {
      get: (target, key) =>
        key === 'PermissionsCustomPolicies'
          ? slot.value
          : Reflect.get(target, key),
    }),
  }
})
const info = vi.hoisted(() => ({
  isSuccess: true,
  data: { edition: 'business', licensed_edition: 'business' },
}))
vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => info,
}))
vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

const { PoliciesView } = await import('./policies-view')
await import('./i18n')

// A store written through the Community editor: one rule of each built-in kind.
const stored: PolicyDTO[] = [
  {
    id: 'p-deny',
    name: 'no-admin-below-aal3',
    kind: 'abac',
    enabled: true,
    spec: { rules: [{ deny: true, min_aal: 3, verb: 'admin' }] },
  },
  {
    id: 'p-approve',
    name: 'two-approvers-for-deploy',
    kind: 'approval',
    enabled: true,
    spec: { required_approvals: 2, match_action: 'deploy' },
  } as PolicyDTO,
  {
    id: 'p-expiry',
    name: 'grants-expire',
    kind: 'grant_expiry',
    enabled: false,
    spec: {},
  } as PolicyDTO,
]

function show(ui: ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(ui, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  })
}

beforeEach(() => {
  info.isSuccess = true
  info.data.licensed_edition = 'business'
  slot.value = undefined
  api.listPolicies.mockReset().mockResolvedValue({ items: stored })
})

describe('Community build: Permissions › Policies keeps its editor', () => {
  it('«New rule» opens the Policies editor, which writes deny rules and approval thresholds', async () => {
    const user = userEvent.setup()
    show(<PoliciesView />)
    await screen.findByText('no-admin-below-aal3')
    expect(
      screen.queryByRole('heading', { name: 'Custom policies' }),
    ).toBeNull()
    await user.click(screen.getByRole('button', { name: 'New rule' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('combobox', { name: /kind/i }))
    const options = screen.getAllByRole('option').map((o) => o.textContent)
    expect(options).toEqual(['ABAC', 'Approval'])
  })

  it('writes an approval threshold in the shared rule form', async () => {
    const user = userEvent.setup()
    show(<PoliciesView />)
    await user.click(await screen.findByText('two-approvers-for-deploy'))
    const dialog = await screen.findByRole('dialog')
    const form = dialog.querySelector('[data-slot="rule-form"]') as HTMLElement
    expect(form).not.toBeNull()
    expect(
      Array.from(form.querySelectorAll(':scope > [role="group"]')).map((g) =>
        g.getAttribute('aria-label'),
      ),
    ).toEqual(['Applies to', 'When', 'Then'])
  })
})

describe('Business licence: deny rules are written in the Cedar editor', () => {
  beforeEach(() => {
    slot.value = () => <p>Cedar policy-as-code editor</p>
  })

  it.each(['business', 'engineer', 'community'])(
    'waits for server-info before deciding whether to fold for %s',
    (edition) => {
      info.isSuccess = false
      const view = show(<PoliciesView />)
      const section = () =>
        screen.queryByRole('heading', { name: 'Custom policies' })
      const threshold = () =>
        screen.queryByRole('button', { name: 'New approval threshold' })
      expect(section()).toBeNull()
      expect(threshold()).toBeNull()
      expect(screen.queryByText('Cedar policy-as-code editor')).toBeNull()

      info.isSuccess = true
      info.data.licensed_edition = edition
      view.rerender(<PoliciesView />)
      if (edition === 'business') {
        expect(section()).toBeInTheDocument()
        expect(threshold()).toBeInTheDocument()
      } else {
        expect(section()).toBeNull()
        expect(threshold()).toBeNull()
      }
    },
  )

  it('offers the Cedar editor and no second place to write a deny rule', async () => {
    const user = userEvent.setup()
    show(<PoliciesView />)
    expect(
      await screen.findByRole('heading', { name: 'Custom policies' }),
    ).toBeInTheDocument()
    expect(
      await screen.findByText('Cedar policy-as-code editor'),
    ).toBeInTheDocument()
    // «New rule» goes to the custom policies section; it opens no other editor.
    await user.click(screen.getByRole('button', { name: 'New rule' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(
      screen.getByRole('heading', { name: 'Custom policies' }),
    ).toHaveFocus()
    // A new approval threshold is the only rule the Policies dialog still writes.
    await user.click(
      screen.getByRole('button', { name: 'New approval threshold' }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('combobox', { name: /kind/i }))
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual([
      'Approval',
    ])
  })

  it('shows every rule the Community editor wrote, and opens each as what it is', async () => {
    const user = userEvent.setup()
    show(<PoliciesView />)
    for (const p of stored)
      expect(await screen.findByText(p.name)).toBeInTheDocument()
    // The stored deny rule has no Cedar form here: it opens as the deny rule it is,
    // editable, and keeps applying (enforcement: modules/governance test).
    await user.click(screen.getByText('no-admin-below-aal3'))
    const dialog = await screen.findByRole('dialog')
    expect(within(dialog).getByText('Deny rules')).toBeInTheDocument()
    expect(
      within(dialog).getByDisplayValue('no-admin-below-aal3'),
    ).toBeInTheDocument()
  })
})

describe('a build with policy-as-code whose licence does not hold it', () => {
  it("keeps the page's own editor, so a deny rule can still be written", async () => {
    slot.value = () => <p>Cedar policy-as-code editor</p>
    info.data.licensed_edition = 'community'
    const user = userEvent.setup()
    show(<PoliciesView />)
    await screen.findByText('no-admin-below-aal3')
    expect(
      screen.queryByRole('heading', { name: 'Custom policies' }),
    ).toBeNull()
    await user.click(screen.getByRole('button', { name: 'New rule' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('combobox', { name: /kind/i }))
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual([
      'ABAC',
      'Approval',
    ])
  })
})
