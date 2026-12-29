// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person's own vendor keys: who sees them, the vendors and their pages, the one request
// that carries a key, what stays when the organization forbids personal keys (turning off
// and removing), and an endpoint of the person's own only where the engine allows one.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { waitFor } from '@testing-library/react'
import { renderIntel, screen, userEvent, within } from '@/test/intel'
import { useTenantStore } from '@/stores/tenant'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
const http = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  patch: vi.fn(),
  delete: vi.fn(),
}))
vi.mock('@/lib/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/client')>()
  return { ...actual, http: { ...actual.http, ...http } }
})

import { MyVendorKeys } from './my-vendor-keys'
import type { ProviderRecordDTO } from './types'
import './i18n'

const MINE = '/v1/m/sessions/providers/mine'
const OWN = 'sessions:own-vendor-key:write'
const KEY = 'test-key-that-is-not-real'

const anthropic = {
  ref: 'anthropic',
  title: 'Anthropic',
  kind: 'anthropic',
  monogram: 'A',
  color: '#D97757',
  docs_url: 'https://docs.anthropic.com/',
  key_url: 'https://console.anthropic.com/settings/keys',
  first_party: true,
}
const openrouter = {
  ref: 'openrouter',
  title: 'OpenRouter',
  kind: 'openai_compatible',
  preset: 'openrouter',
  monogram: 'OR',
  color: '#768BA3',
  docs_url: 'https://openrouter.ai/docs',
  key_url: 'https://openrouter.ai/settings/keys',
}
const record = (over: Partial<ProviderRecordDTO> = {}): ProviderRecordDTO =>
  ({
    provider_ref: 'prv_mine',
    kind: 'anthropic',
    display_name: 'Anthropic',
    key_hint: '…ABCD',
    state: 'active',
    probe_state: 'ok',
    own: true,
    ...over,
  }) as ProviderRecordDTO

let catalog: object
let keys: ProviderRecordDTO[]

const open = (
  can: (permission: string) => boolean = (permission) => permission === OWN,
) => renderIntel(<MyVendorKeys />, { auth: { activeTenant: 't1', can } })
const item = (name: string) => screen.findByRole('listitem', { name })
const inTenant = expect.objectContaining({ tenant: 't1' })

beforeEach(() => {
  vi.clearAllMocks()
  useTenantStore.setState({ activeTenant: 't1' })
  catalog = {
    items: [anthropic, openrouter],
    custom_endpoints_allowed: false,
    policy: { allowed: true },
  }
  keys = []
  http.get.mockImplementation(async (path: string) =>
    path === `${MINE}/vendors` ? catalog : { items: keys, has_more: false },
  )
  http.post.mockImplementation(async (path: string) =>
    record({
      provider_ref: 'prv_new',
      probe_state: path.endsWith('/test') ? 'ok' : '',
    }),
  )
  http.patch.mockImplementation(async (_path: string, body: object) =>
    record({ probe_state: '', ...body }),
  )
  http.delete.mockResolvedValue(record({ state: 'revoked' }))
})

describe('your own vendor keys', () => {
  it('asks only the permission of one’s own keys, and draws nothing without it', async () => {
    const { container, unmount } = open(
      (permission) => permission !== 'sessions:own-vendor-key:write',
    )
    expect(container).toBeEmptyDOMElement()
    expect(http.get).not.toHaveBeenCalled()
    unmount()

    open()
    expect(
      await screen.findByRole('heading', { name: 'Your own keys' }),
    ).toBeInTheDocument()
    expect(
      await screen.findByText(/you have no key of your own yet/i),
    ).toBeInTheDocument()
  })

  it('lists the vendors with their pages, the rest behind their count', async () => {
    open()
    const row = await item('Anthropic')
    expect(
      within(row).getByRole('link', { name: 'Get an API key from Anthropic' }),
    ).toHaveAttribute('href', 'https://console.anthropic.com/settings/keys')
    expect(
      within(row).getByRole('link', { name: 'Anthropic setup guide' }),
    ).toHaveAttribute('href', 'https://docs.anthropic.com/')
    expect(screen.queryByRole('listitem', { name: 'OpenRouter' })).toBeNull()

    await userEvent.click(
      screen.getByRole('button', { name: 'Show 1 more vendor' }),
    )
    expect(within(await item('OpenRouter')).getByText('OR')).toBeInTheDocument()
    // Only whoever may name an endpoint is offered one.
    expect(
      screen.queryByRole('listitem', { name: 'An endpoint of your own' }),
    ).toBeNull()
  })

  it('sends a key once, then asks the vendor whether it works', async () => {
    open()
    await userEvent.click(
      await screen.findByRole('button', { name: 'Show 1 more vendor' }),
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Add a key for OpenRouter' }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Add a key for OpenRouter',
    })
    const send = within(dialog).getByRole('button', { name: 'Add a key' })
    expect(send).toBeDisabled()
    // No endpoint field: this person may not name one.
    expect(within(dialog).queryByText(/custom endpoint/i)).toBeNull()
    await userEvent.type(
      within(dialog).getByPlaceholderText('Paste the key'),
      KEY,
    )
    await userEvent.click(send)
    await waitFor(() =>
      expect(http.post).toHaveBeenCalledWith(
        MINE,
        { preset: 'openrouter', api_key: KEY },
        inTenant,
      ),
    )
    await waitFor(() =>
      expect(http.post).toHaveBeenCalledWith(
        `${MINE}/prv_new/test`,
        undefined,
        inTenant,
      ),
    )
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('says a refusal in the dialog and keeps it open', async () => {
    http.post.mockRejectedValueOnce(new Error('the key is too short'))
    open()
    await userEvent.click(
      await screen.findByRole('button', { name: 'Add a key for Anthropic' }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.type(
      within(dialog).getByPlaceholderText('Paste the key'),
      KEY,
    )
    await userEvent.click(
      within(dialog).getByRole('button', { name: 'Add a key' }),
    )
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'the key is too short',
    )
  })

  it('turns a key off and on, replaces it and removes it', async () => {
    keys = [record()]
    open()
    await userEvent.click(
      await screen.findByRole('switch', { name: 'Use Anthropic' }),
    )
    await waitFor(() =>
      expect(http.patch).toHaveBeenCalledWith(
        `${MINE}/prv_mine`,
        { state: 'disabled' },
        inTenant,
      ),
    )

    const menu = () =>
      screen.getByRole('button', { name: 'Row actions for Anthropic' })
    await userEvent.click(menu())
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Replace the key' }),
    )
    const replace = await screen.findByRole('dialog', {
      name: 'Replace the key of Anthropic',
    })
    await userEvent.type(
      within(replace).getByPlaceholderText('Paste the key'),
      KEY,
    )
    await userEvent.click(
      within(replace).getByRole('button', { name: 'Replace the key' }),
    )
    await waitFor(() =>
      expect(http.patch).toHaveBeenLastCalledWith(
        `${MINE}/prv_mine`,
        { api_key: KEY },
        inTenant,
      ),
    )
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    await userEvent.click(menu())
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Remove' }),
    )
    const remove = await screen.findByRole('dialog', {
      name: 'Remove Anthropic',
    })
    // The vendor still honors the key: the person is told where to revoke it.
    expect(remove).toHaveTextContent(/still works at Anthropic/)
    await userEvent.click(
      within(remove).getByRole('button', { name: 'Remove' }),
    )
    await waitFor(() =>
      expect(http.delete).toHaveBeenCalledWith(
        `${MINE}/prv_mine`,
        undefined,
        inTenant,
      ),
    )
  })

  it('keeps a revoked key behind its count, with nothing to do on it', async () => {
    keys = [record({ state: 'revoked', display_name: 'Old key' })]
    open()
    await userEvent.click(
      await screen.findByRole('button', { name: 'Show 1 revoked key' }),
    )
    const row = await item('Old key')
    expect(within(row).getByText('Revoked')).toBeInTheDocument()
    expect(within(row).queryByRole('button')).toBeNull()
    expect(within(row).queryByRole('switch')).toBeNull()
  })

  it('names the rule that forbids personal keys and leaves only turning off and removing', async () => {
    catalog = {
      ...catalog,
      policy: {
        allowed: false,
        rule: 'organization.allow_personal_vendor_keys',
      },
    }
    keys = [
      record(),
      record({
        provider_ref: 'prv_off',
        display_name: 'Spare',
        state: 'disabled',
      }),
    ]
    open()
    expect(
      await screen.findByText(/organization\.allow_personal_vendor_keys/),
    ).toBeInTheDocument()
    expect(screen.queryByText('Vendors you can add a key for')).toBeNull()
    expect(
      screen.queryByRole('button', { name: /test connection/i }),
    ).toBeNull()
    expect(screen.getByRole('switch', { name: 'Use Anthropic' })).toBeEnabled()
    expect(screen.getByRole('switch', { name: 'Use Spare' })).toBeDisabled()
    await userEvent.click(
      screen.getByRole('button', { name: 'Row actions for Anthropic' }),
    )
    expect(
      await screen.findByRole('menuitem', { name: 'Remove' }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Replace the key' }),
    ).toBeNull()
  })

  it('lets whoever may name an endpoint add one, without a key on their own network', async () => {
    catalog = { ...catalog, custom_endpoints_allowed: true }
    open()
    await userEvent.click(
      within(await item('An endpoint of your own')).getByRole('button', {
        name: 'Add an endpoint',
      }),
    )
    const dialog = await screen.findByRole('dialog', {
      name: 'Add an endpoint',
    })
    const send = within(dialog).getByRole('button', { name: 'Add an endpoint' })
    const address = within(dialog).getByRole('textbox', { name: /endpoint/i })
    await userEvent.type(address, 'https://llm.example.com/v1')
    expect(send).toBeDisabled()
    await userEvent.clear(address)
    await userEvent.type(address, 'http://127.0.0.1:8000/v1')
    await userEvent.click(send)
    await waitFor(() =>
      expect(http.post).toHaveBeenCalledWith(
        MINE,
        {
          kind: 'openai_compatible',
          display_name: 'OpenAI-compatible',
          base_url: 'http://127.0.0.1:8000/v1',
        },
        inTenant,
      ),
    )
  })

  it('says a list it could not read and offers to read it again', async () => {
    http.get.mockImplementation(async (path: string) => {
      if (path === MINE) throw new Error('down')
      return catalog
    })
    open()
    expect(
      await screen.findByRole('button', { name: /try again|retry/i }),
    ).toBeInTheDocument()
    expect(screen.queryByText(/you have no key of your own/i)).toBeNull()
  })
})
