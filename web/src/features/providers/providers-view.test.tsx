// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Providers screen acceptance. Three properties, each of them a measured complaint:
//  1. the empty state names the next action, because on a clean install it is the
//     first thing this screen ever says;
//  2. a registered provider is never shown as working — only a connection test is
//     evidence, and an untested one says so;
//  3. a provider that the PROVIDER refused is reported as a refusal, not as a failed
//     request, because the two send an operator to different places.
import { withTestLicense } from '@/test/intel'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { EDITION_SLOTS } from '@/features/edition-slots'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import { http, type RequestOptions } from '@/lib/api/client'
import type { RunUsageDTO } from '@/lib/api/sessions/types'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import { ApiError } from '@/lib/api/errors'
import { useStepUpStore } from '@/stores/step-up'
import './i18n'

const { providersApi, authState, toast, navigate, preparation } = vi.hoisted(
  () => ({
    preparation: { status: vi.fn(), install: vi.fn(), resolve: vi.fn() },
    toast: {
      success: vi.fn(),
      error: vi.fn(),
      warning: vi.fn(),
      info: vi.fn(),
    },
    navigate: vi.fn(),
    providersApi: {
      list: vi.fn(),
      test: vi.fn(),
      create: vi.fn(),
      patch: vi.fn(),
      revoke: vi.fn(),
    },
    authState: {
      can: (_p: string): boolean => true,
      activeTenant: 't1' as string | null,
      principal: null as unknown,
      phone: false,
    },
  }),
)

import { fakeRouter } from '@/test/fake-router'

vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
const edition = vi.hoisted(() => ({
  sharesKeys: false,
  // The Engineer licence Usage needs: the spend read asks for it too.
  holdsEngineer: false,
  licenseStatus: undefined as string | undefined,
}))
vi.mock('@/features/console/commercial-edition', async (orig) => ({
  ...(await orig<typeof import('@/features/console/commercial-edition')>()),
  useLicensedCapability: () => ({
    readsStored: edition.licenseStatus !== undefined,
    canAuthor: edition.sharesKeys || edition.holdsEngineer,
    licenseStatus: edition.licenseStatus,
  }),
}))
// Where the Usage place opens for the person: the one place money is told.
const usagePath = vi.hoisted(() => ({ value: null as string | null }))
vi.mock('@/features/sessions/session-meter', async (orig) => ({
  ...((await orig()) as object),
  useUsagePath: () => usagePath.value,
}))
// AI access (`/group-access`) is a Business page: this tree has no such view, so a test
// that needs it places one, and says whether it opens for the caller.
const aiAccess = vi.hoisted(() => ({
  placed: false,
  opens: true,
  edition: undefined as 'business' | undefined,
}))
vi.mock('@/features/navigation/model', async (orig) => {
  const actual = await orig<typeof import('@/features/navigation/model')>()
  return {
    ...actual,
    viewById: (id: string) =>
      id === 'group-access' && aiAccess.placed
        ? {
            id,
            path: '/group-access',
            permission: 'sourcescope:binding:read',
            minEdition: aiAccess.edition,
          }
        : actual.viewById(id),
  }
})
vi.mock('@/features/navigation/authorization', async (orig) => ({
  ...(await orig<typeof import('@/features/navigation/authorization')>()),
  useViewAccess: () => ({
    navigable: () => aiAccess.placed && aiAccess.opens,
  }),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))
vi.mock('@/lib/hooks/use-is-phone', () => ({
  useIsPhone: () => authState.phone,
}))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('@tanstack/react-router', async () => ({
  ...(await import('@/test/fake-router')).fakeRouterModule(),
  useNavigate: () => navigate,
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, providersApi }
})

vi.mock('@/features/first-hour/api', async (orig) => ({
  ...(await orig<typeof import('@/features/first-hour/api')>()),
  signInApi: { status: preparation.status },
  installLatest: preparation.install,
}))
vi.mock('@/lib/api/sessions/api', async (orig) => {
  const actual = await orig<typeof import('@/lib/api/sessions/api')>()
  return {
    ...actual,
    agentOpsApi: { ...actual.agentOpsApi, resolveProfile: preparation.resolve },
  }
})

import { agentOpsApi } from '@/lib/api/sessions/api'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { firstHourKeys } from '@/features/first-hour/api'
import { OfflineActionsContext } from '@/components/ui/offline-actions'
import { useModulesStore } from '@/stores/modules'
import { ApiKeys } from './providers-view'

const KEY = 'sk-ant-api03-LEAKCANARY-0123456789-ABCD'

function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  withTestLicense(qc, 'engineer')
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const registered = {
  provider_ref: 'prv_1',
  kind: 'anthropic' as const,
  display_name: 'Anthropic (prod)',
  key_hint: '…ABCD',
  state: 'active' as const,
}

beforeEach(() => {
  vi.clearAllMocks()
  edition.sharesKeys = false
  edition.holdsEngineer = false
  edition.licenseStatus = undefined
  aiAccess.placed = false
  aiAccess.opens = true
  aiAccess.edition = undefined
  useModulesStore.getState().setOff([])
  useStepUpStore.setState({ request: null })
  authState.can = () => true
  authState.phone = false
  usagePath.value = null
  providersApi.list.mockResolvedValue({ items: [] })
  vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue({
    items: [],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'listProfiles').mockResolvedValue({
    items: [],
    has_more: false,
  })
  preparation.status.mockResolvedValue({ installed: true, signed_in: false })
  preparation.install.mockResolvedValue({ state: 'succeeded' })
  preparation.resolve.mockResolvedValue({
    profile: { profile_ref: 'ppf_ready' },
  })
})

describe('ApiKeys', () => {
  it('opens the list when the permissions arrive after the page', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    authState.can = () => false
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    withTestLicense(qc, 'engineer')
    const page = () => (
      <QueryClientProvider client={qc}>
        <ApiKeys />
      </QueryClientProvider>
    )
    const { rerender } = render(page())
    expect(
      screen.getByText('You cannot read the providers of this tenant'),
    ).toBeInTheDocument()

    authState.can = () => true
    rerender(page())
    expect(
      (await screen.findAllByText(registered.display_name)).length,
    ).toBeGreaterThan(0)
  })

  it('renders the truncated-list command as a copyable chip without backticks', async () => {
    providersApi.list.mockResolvedValue({ items: [registered], has_more: true })
    wrap(<ApiKeys />)
    const command = await screen.findByText('olivares provider ls')
    expect(command.tagName).toBe('CODE')
    const hint = command.closest<HTMLElement>('[data-slot="list-truncation"]')!
    expect(hint.textContent).not.toContain('`')
    expect(
      within(hint).getByRole('button', { name: 'Copy command' }),
    ).toBeInTheDocument()
  })

  // Offline, the page stays readable and what it can do is off, with the reason.
  it('turns «Add an API key» and the row actions off while the engine cannot be reached', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(
      <OfflineActionsContext.Provider
        value={{ reason: 'Off while offline', lineId: 'offline-line' }}
      >
        <ApiKeys />
      </OfflineActionsContext.Provider>,
    )
    expect(await screen.findByText('Anthropic (prod)')).toBeVisible()
    const add = screen.getByRole('button', { name: /Add an API key/ })
    expect(add).toHaveAttribute('aria-disabled', 'true')
    expect(add).toHaveAttribute('title', 'Off while offline')
    const test = screen.getByRole('button', { name: 'Test connection' })
    expect(test).toHaveAttribute('aria-disabled', 'true')
    expect(test.getAttribute('aria-describedby')).toContain('offline-line')
  })

  // V4: partial data is ONE muted line, and it counts in the right grammar.

  it('says «1 provider» in the singular, in the one muted line that carries its hint', async () => {
    providersApi.list.mockResolvedValue({ items: [registered], has_more: true })
    wrap(<ApiKeys />)
    const line = (await screen.findByText('olivares provider ls')).closest(
      '[data-slot="list-truncation"]',
    )!
    expect(
      document.querySelectorAll('[data-slot="list-truncation"]'),
    ).toHaveLength(1)
    expect(line.textContent).toMatch(/^Showing 1 provider; there are more/)
    expect(line.textContent).not.toContain('1 providers')
    expect(line).toHaveClass('text-text-3')
  })

  it('keeps the plural for two providers', async () => {
    providersApi.list.mockResolvedValue({
      items: [registered, { ...registered, provider_ref: 'prv_2' }],
      has_more: true,
    })
    wrap(<ApiKeys />)
    const line = (await screen.findByText('olivares provider ls')).closest(
      '[data-slot="list-truncation"]',
    )!
    expect(line.textContent).toMatch(/^Showing 2 providers; there are more/)
  })

  it("draws a key with its vendor's mark and color from the engine's tool table", async () => {
    const claude = engineTools.tools.find(
      (tool) => tool.vendor === 'anthropic',
    )!
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    const mark = screen.getByTestId('provider-mark')
    expect(mark).toHaveAttribute('data-vendor', 'claude')
    expect(mark).not.toHaveTextContent('AP')
    expect(mark.querySelector('svg')).toHaveAttribute('fill', claude.color)
  })

  // axe empty-table-header on AI tools: the actions column had an empty header.
  it('names every column of the key table, the actions one for a screen reader', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    for (const header of screen.getAllByRole('columnheader'))
      expect(header).toHaveAccessibleName()
    expect(
      screen.getByRole('columnheader', { name: 'Actions' }),
    ).toBeInTheDocument()
  })

  it("an empty list offers the verb in the empty state only, never as the list's Add an API key button", async () => {
    wrap(<ApiKeys />)
    expect(
      await screen.findByRole('button', { name: 'Add your first provider' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add an API key' })).toBeNull()
  })

  it("keeps the list's Add an API key while the list could not be read", async () => {
    providersApi.list.mockRejectedValue(new Error('down'))
    wrap(<ApiKeys />)
    // Wait for the failed answer: the verb is shown while pending too, so only
    // the error state proves it survives the failure rather than the wait.
    await screen.findByRole('alert')
    expect(
      await screen.findByRole('button', { name: 'Add an API key' }),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Add your first provider' }),
    ).toBeNull()
  })

  it('reads, changes and clears the saved default through the provider patch', async () => {
    const user = userEvent.setup()
    let record = {
      ...registered,
      models: ['coding-a', 'coding-b'],
      default_model: 'coding-a' as string | null,
    }
    providersApi.list.mockImplementation(async () => ({ items: [record] }))
    providersApi.patch.mockImplementation(
      async (_ref: string, body: { default_model: string }) => {
        record = { ...record, default_model: body.default_model || null }
        return record
      },
    )
    wrap(<ApiKeys />)
    await user.click(
      within(
        await screen.findByRole('row', { name: /Anthropic \(prod\)/ }),
      ).getByRole('button', { name: 'Row actions for Anthropic (prod)' }),
    )
    await user.click(
      await screen.findByRole('menuitem', { name: 'Default model' }),
    )
    const dialog = screen.getByRole('dialog', { name: 'Default model' })
    expect(within(dialog).getByRole('combobox', { name: 'Model' })).toHaveValue(
      'coding-a',
    )
    await user.selectOptions(
      within(dialog).getByRole('combobox', { name: 'Model' }),
      'coding-b',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
    expect(providersApi.patch).toHaveBeenLastCalledWith(
      registered.provider_ref,
      { default_model: 'coding-b' },
    )
    await user.click(
      within(screen.getByRole('row', { name: /Anthropic \(prod\)/ })).getByRole(
        'button',
        { name: 'Row actions for Anthropic (prod)' },
      ),
    )
    await user.click(
      await screen.findByRole('menuitem', { name: 'Default model' }),
    )
    const reopened = screen.getByRole('dialog')
    expect(
      within(reopened).getByRole('combobox', { name: 'Model' }),
    ).toHaveValue('coding-b')
    await user.selectOptions(
      within(reopened).getByRole('combobox', { name: 'Model' }),
      '',
    )
    await user.click(within(reopened).getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(providersApi.patch).toHaveBeenLastCalledWith(
        registered.provider_ref,
        { default_model: '' },
      ),
    )
    expect(providersApi.test).not.toHaveBeenCalled()
    expect(providersApi.create).not.toHaveBeenCalled()
  })

  // The toast is hidden from assistive technology while a dialog is open.
  it('announces a refused default model on its field', async () => {
    const user = userEvent.setup()
    providersApi.list.mockResolvedValue({
      items: [{ ...registered, models: ['coding-a'] }],
    })
    providersApi.patch.mockRejectedValue(new Error('the engine refused it'))
    wrap(<ApiKeys />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Row actions for Anthropic (prod)',
      }),
    )
    await user.click(
      await screen.findByRole('menuitem', { name: 'Default model' }),
    )
    const dialog = screen.getByRole('dialog', { name: 'Default model' })
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'the engine refused it',
    )
    expect(
      within(dialog).getByRole('combobox', { name: 'Model' }),
    ).toHaveAccessibleDescription(/the engine refused it/)
  })

  it('announces a refused revocation inside its dialog', async () => {
    const user = userEvent.setup()
    providersApi.list.mockResolvedValue({ items: [registered] })
    providersApi.revoke.mockRejectedValue(new Error('the engine refused it'))
    wrap(<ApiKeys />)
    await user.click(
      await screen.findByRole('button', {
        name: 'Row actions for Anthropic (prod)',
      }),
    )
    await user.click(await screen.findByRole('menuitem', { name: 'Revoke' }))
    const dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'the engine refused it',
    )
  })

  // Both dialogs share one refusal slot: a revoke refusal is not said again in the
  // default-model dialog opened after it.
  it('opens the default-model dialog without an earlier revoke refusal', async () => {
    const user = userEvent.setup()
    providersApi.list.mockResolvedValue({
      items: [{ ...registered, models: ['coding-a'] }],
    })
    providersApi.revoke.mockRejectedValue(new Error('the engine refused it'))
    wrap(<ApiKeys />)
    const actions = () =>
      screen.findByRole('button', { name: 'Row actions for Anthropic (prod)' })
    await user.click(await actions())
    await user.click(await screen.findByRole('menuitem', { name: 'Revoke' }))
    const revoking = screen.getByRole('dialog')
    await user.click(within(revoking).getByRole('button', { name: 'Revoke' }))
    expect(await within(revoking).findByRole('alert')).toBeInTheDocument()
    await user.click(within(revoking).getByRole('button', { name: 'Cancel' }))
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    )
    await user.click(await actions())
    await user.click(
      await screen.findByRole('menuitem', { name: 'Default model' }),
    )
    const editing = screen.getByRole('dialog', { name: 'Default model' })
    expect(within(editing).queryByRole('alert')).not.toBeInTheDocument()
  })

  it('shows when each key was last rotated, and a dash when that is not known', async () => {
    providersApi.list.mockResolvedValue({
      items: [
        { ...registered, rotated_at: '2026-11-02T09:30:00.000000000Z' },
        {
          ...registered,
          provider_ref: 'prv_2',
          display_name: 'OpenAI (old)',
          kind: 'openai' as const,
        },
      ],
    })
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    const header = screen.getByRole('columnheader', { name: 'Last rotated' })
    const col = [...header.parentElement!.children].indexOf(header)
    const cellOf = (name: string) =>
      screen.getByText(name).closest('tr')!.children[col]
    const when = cellOf('Anthropic (prod)').querySelector('time')!
    expect(when).toHaveAttribute('dateTime', '2026-11-02T09:30:00.000000000Z')
    expect(when.textContent).toMatch(/2026/)
    expect(cellOf('OpenAI (old)')).toHaveTextContent('—')
  })

  it('shows when the key was last rotated on a phone card', async () => {
    authState.phone = true
    providersApi.list.mockResolvedValue({
      items: [{ ...registered, rotated_at: '2026-11-02T09:30:00.000000000Z' }],
    })
    wrap(<ApiKeys />)
    const card = await screen.findByRole('article', {
      name: registered.display_name,
    })
    expect(within(card).getByText('Last rotated')).toBeInTheDocument()
    expect(card.querySelector('time')).toHaveAttribute(
      'dateTime',
      '2026-11-02T09:30:00.000000000Z',
    )
  })

  it('shows state, verdict, reference and every action together on phone', async () => {
    authState.phone = true
    // The reference tells apart two providers of one name; a name of its own shows none.
    providersApi.list.mockResolvedValue({
      items: [
        { ...registered, probe_state: 'refused' },
        { ...registered, provider_ref: 'prv_2' },
      ],
    })
    wrap(<ApiKeys />)
    const [card] = await screen.findAllByRole('article', {
      name: registered.display_name,
    })
    expect(
      within(card).getByText('Active', { exact: true }),
    ).toBeInTheDocument()
    expect(
      within(card).getByText('Refused', { exact: true }),
    ).toBeInTheDocument()
    expect(within(card).getByText(registered.provider_ref)).toBeInTheDocument()
    for (const name of [/test connection/i, /rotate key/i, /revoke/i]) {
      expect(within(card).getByRole('button', { name })).toBeEnabled()
    }
    expect(screen.queryByRole('grid')).not.toBeInTheDocument()
  })

  it('uses the same connection endpoint from a phone card', async () => {
    authState.phone = true
    providersApi.list.mockResolvedValue({ items: [registered] })
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    wrap(<ApiKeys />)
    const card = await screen.findByRole('article', {
      name: registered.display_name,
    })
    await userEvent
      .setup()
      .click(within(card).getByRole('button', { name: /test connection/i }))
    expect(providersApi.test).toHaveBeenCalledExactlyOnceWith(
      registered.provider_ref,
    )
  })

  it("offers a person's own key's writes without the admin right, and none on a key they only use", async () => {
    const user = userEvent.setup()
    authState.can = (p) => p !== 'sessions:provider:admin'
    providersApi.list.mockResolvedValue({
      items: [
        { ...registered, own: true },
        { ...registered, provider_ref: 'prv_2', display_name: 'Shared key' },
      ],
    })
    providersApi.revoke.mockResolvedValue({
      ...registered,
      own: true,
      state: 'revoked',
    })
    wrap(<ApiKeys />)
    await user.click(
      await screen.findByRole('button', { name: 'Row actions for Shared key' }),
    )
    expect(
      screen.queryByRole('menuitem', { name: 'Revoke' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Disable' }),
    ).not.toBeInTheDocument()
    // Using a shared key is not changing it: no rotation and no default model on it.
    expect(
      screen.queryByRole('menuitem', { name: 'Rotate key' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('menuitem', { name: 'Default model' }),
    ).not.toBeInTheDocument()
    await user.keyboard('{Escape}')
    await user.click(
      await screen.findByRole('button', {
        name: 'Row actions for Anthropic (prod)',
      }),
    )
    expect(
      await screen.findByRole('menuitem', { name: 'Disable' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('menuitem', { name: 'Rotate key' }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('menuitem', { name: 'Default model' }),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('menuitem', { name: 'Revoke' }))
    const dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Revoke' }))
    await waitFor(() => expect(providersApi.revoke).toHaveBeenCalled())
    expect(providersApi.revoke.mock.calls[0][0]).toBe('prv_1')
  })

  // Below Olivares AI Engineer a key with no owner is the administrators': a person who does
  // not administer keys is told why it is not offered, and to add their own provider.
  it('tells a member why a provider key with no owner is not offered, below Olivares AI Engineer', async () => {
    const note =
      /provider key with no owner is used by administrators only; each person adds their own provider here, and Olivares AI Engineer shares one key with everyone/
    authState.can = (p) => p !== 'sessions:provider:admin'
    providersApi.list.mockResolvedValue({ items: [] })
    const first = wrap(<ApiKeys />)
    expect(await screen.findByText(note)).toBeInTheDocument()
    first.unmount()
    authState.can = () => true
    providersApi.list.mockClear()
    const second = wrap(<ApiKeys />)
    await waitFor(() => expect(providersApi.list).toHaveBeenCalled())
    expect(screen.queryByText(note)).not.toBeInTheDocument()
    second.unmount()
    authState.can = (p) => p !== 'sessions:provider:admin'
    edition.sharesKeys = true
    providersApi.list.mockClear()
    wrap(<ApiKeys />)
    await waitFor(() => expect(providersApi.list).toHaveBeenCalled())
    expect(screen.queryByText(note)).not.toBeInTheDocument()
  })

  // A licensed build is not Community: the note says what is true of its license, from the
  // status the engine gives, and what brings Olivares AI Engineer's shared key. A build with no
  // license, or an invalid one, never hears that a license lapsed.
  it.each([
    ['expired', /license has lapsed/, /once the license is renewed/],
    ['revoked', /license has lapsed/, /once the license is renewed/],
    ['none', /No license is installed/, /A license for Olivares AI Engineer/],
    [
      'invalid',
      /license is not valid/,
      /A valid license for Olivares AI Engineer/,
    ],
  ])(
    'tells a member what is true of a license whose status is %s',
    async (status, said, remedy) => {
      authState.can = (p) => p !== 'sessions:provider:admin'
      edition.licenseStatus = status
      providersApi.list.mockResolvedValue({ items: [] })
      wrap(<ApiKeys />)
      const note = await screen.findByText(said)
      expect(note).toHaveTextContent(remedy)
      expect(note).toHaveTextContent(/Olivares AI Engineer/)
      expect(note).toHaveTextContent(/adds their own provider/)
      expect(
        screen.queryByText(/On Olivares AI Community/),
      ).not.toBeInTheDocument()
      if (status === 'none' || status === 'invalid')
        expect(note).not.toHaveTextContent(/lapsed/)
    },
  )

  // Each of the 11 locales says each case apart: Community, a lapsed license, none installed
  // and an invalid one are four sentences, each naming Olivares AI Engineer.
  const providerLocales = import.meta.glob<{
    ownerless: Record<string, string>
  }>('./i18n/*.json', { eager: true, import: 'default' })
  it.each(['de', 'en', 'es', 'fr', 'it', 'ja', 'ko', 'pt', 'ru', 'uk', 'zh'])(
    'says the ownerless-key note apart for each license in %s',
    (locale) => {
      const ownerless = providerLocales[`./i18n/${locale}.json`]?.ownerless
      const said = ['note', 'lapsed', 'unlicensed', 'invalid'].map(
        (key) => ownerless?.[key],
      )
      for (const line of said) expect(line).toMatch(/Olivares AI Engineer/)
      expect(new Set(said).size).toBe(4)
    },
  )

  it('withholds phone write actions from a read-only operator', async () => {
    authState.phone = true
    authState.can = (p) => p === 'sessions:provider:read'
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    const card = await screen.findByRole('article', {
      name: registered.display_name,
    })
    expect(
      within(card).getByText('Not tested', { exact: true }),
    ).toBeInTheDocument()
    expect(within(card).queryByRole('button')).not.toBeInTheDocument()
  })

  it('keeps the revoked verdict visible and removes all phone actions', async () => {
    authState.phone = true
    providersApi.list.mockResolvedValue({
      items: [{ ...registered, state: 'revoked', probe_state: 'refused' }],
    })
    wrap(<ApiKeys />)
    const card = await screen.findByRole('article', {
      name: registered.display_name,
    })
    expect(
      within(card).getByText('Revoked', { exact: true }),
    ).toBeInTheDocument()
    expect(
      within(card).getByText('Refused', { exact: true }),
    ).toBeInTheDocument()
    expect(within(card).queryByRole('button')).not.toBeInTheDocument()
  })

  it('names the next action when nothing is registered', async () => {
    wrap(<ApiKeys />)
    expect(
      await screen.findByText(/no provider registered yet/i),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /add your first provider/i }),
    ).toBeInTheDocument()
  })

  it('does NOT show a registered-but-untested provider as working', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    expect(await screen.findByText('Anthropic (prod)')).toBeInTheDocument()
    expect(screen.getByText(/^Not tested$/i)).toBeInTheDocument()
    expect(screen.queryByText(/^Accepted$/i)).not.toBeInTheDocument()
    // And the next-step panel is NOT offered: nothing here is known to work yet.
    expect(screen.queryByText(/next: deploy an agent/i)).not.toBeInTheDocument()
  })

  // acceptance: a session used a key with no binding, while this page said a provider
  // "launches nothing on its own" until it is bound to a provider profile.
  it('does not send a working key to provider profiles to be bound', async () => {
    providersApi.list.mockResolvedValue({
      items: [{ ...registered, probe_state: 'ok' }],
    })
    wrap(<ApiKeys />)
    expect(await screen.findByText('Anthropic (prod)')).toBeInTheDocument()
    expect(screen.queryByText(/next: deploy an agent/i)).not.toBeInTheDocument()
    expect(
      screen.queryByText(/launches nothing on its own/i),
    ).not.toBeInTheDocument()
  })

  it('reports a provider-side refusal as a refusal, not as a broken request', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    providersApi.test.mockResolvedValue({
      ...registered,
      probe_state: 'refused',
      probe_detail: 'the provider answered 401 for this credential',
    })
    const user = userEvent.setup()
    wrap(<ApiKeys />)
    await user.click(
      await screen.findByRole('button', { name: /test connection/i }),
    )
    expect(providersApi.test).toHaveBeenCalledWith('prv_1')
  })

  // Whether a tool can start on a key is the engine's readiness answer, which carries
  // the key's last verdict: a test makes the first-hour screens ask again at once.
  it('a connection test makes the first hour ask the readiness again', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    providersApi.test.mockResolvedValue({
      ...registered,
      probe_state: 'refused',
    })
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const readiness = firstHourKeys.readiness('t1')
    qc.setQueryData(readiness, { tools: [] })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={qc}>
        <ApiKeys />
      </QueryClientProvider>,
    )
    await user.click(
      await screen.findByRole('button', { name: /test connection/i }),
    )
    await waitFor(() =>
      expect(qc.getQueryState(readiness)?.isInvalidated).toBe(true),
    )
  })

  it('never renders a credential: only the four-character hint', async () => {
    providersApi.list.mockResolvedValue({
      items: [{ ...registered, probe_state: 'ok' }],
    })
    const { container } = wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    expect(container.textContent ?? '').not.toContain(KEY)
    expect(screen.getByText('…ABCD')).toBeInTheDocument()
  })

  it('registers an Ollama endpoint without a credential and offers connection testing', async () => {
    const user = userEvent.setup()
    providersApi.create.mockResolvedValue({
      provider_ref: 'prv_local',
      kind: 'ollama',
      display_name: 'Local',
      state: 'active',
    })
    wrap(<ApiKeys />)
    await user.click(
      await screen.findByRole('button', { name: /add your first provider/i }),
    )
    await user.click(screen.getByRole('combobox'))
    await user.click(await screen.findByRole('option', { name: 'Ollama' }))
    expect(
      screen.queryByPlaceholderText('Paste the key'),
    ).not.toBeInTheDocument()
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Local')
    expect(
      screen.getByDisplayValue('http://127.0.0.1:11434'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /^Add provider$/ }))
    expect(providersApi.create).toHaveBeenCalledWith({
      kind: 'ollama',
      display_name: 'Local',
      base_url: 'http://127.0.0.1:11434',
    })
    await waitFor(() =>
      expect(providersApi.test).toHaveBeenCalledWith('prv_local'),
    )
  })

  it('saves an explicit local model on create without a prior connection test', async () => {
    const user = userEvent.setup()
    providersApi.create.mockResolvedValue({
      provider_ref: 'prv_local',
      kind: 'ollama',
      display_name: 'Ollama',
      state: 'active',
      default_model: 'coding-local',
    })
    providersApi.test.mockResolvedValue({
      provider_ref: 'prv_local',
      kind: 'ollama',
      state: 'active',
    })
    wrap(<ApiKeys />)
    await user.click(
      await screen.findByRole('button', { name: /add your first provider/i }),
    )
    await user.click(screen.getByRole('combobox'))
    await user.click(await screen.findByRole('option', { name: 'Ollama' }))
    await user.type(
      screen.getByRole('textbox', { name: 'Default model' }),
      'coding-local',
    )
    expect(providersApi.test).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: /^Add provider$/ }))
    expect(providersApi.create).toHaveBeenCalledExactlyOnceWith({
      kind: 'ollama',
      display_name: 'Ollama',
      base_url: 'http://127.0.0.1:11434',
      default_model: 'coding-local',
    })
  })

  it('describes Ollama probe and revocation without inventing a credential', async () => {
    const user = userEvent.setup()
    providersApi.list.mockResolvedValue({
      items: [
        {
          provider_ref: 'prv_local',
          kind: 'ollama',
          display_name: 'Local',
          state: 'active',
          probe_state: 'ok',
          models: ['qwen3:8b'],
        },
      ],
    })
    wrap(<ApiKeys />)
    expect(
      await screen.findByTitle(
        'The local endpoint answered and listed its models.',
      ),
    ).toBeInTheDocument()
    await user.click(
      screen.getByRole('button', { name: 'Row actions for Local' }),
    )
    await user.click(await screen.findByRole('menuitem', { name: 'Revoke' }))
    expect(screen.getByRole('dialog')).toHaveTextContent(
      'This revokes the endpoint registration.',
    )
    expect(screen.getByRole('dialog')).not.toHaveTextContent(
      'sealed credential',
    )
  })

  it('offers no write control to a read-only principal', async () => {
    authState.can = (p: string) => p === 'sessions:provider:read'
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    expect(
      screen.queryByRole('button', { name: /add provider/i }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /test connection/i }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /revoke/i }),
    ).not.toBeInTheDocument()
  })

  it('renders the calm permission boundary when the read tier is absent', () => {
    authState.can = () => false
    wrap(<ApiKeys />)
    expect(
      screen.getByText(/you cannot read the providers of this tenant/i),
    ).toBeInTheDocument()
  })

  // Root 19:15Z / acceptance: the form opened with no provider chosen.
  it('opens the form with a provider chosen', async () => {
    const user = userEvent.setup()
    wrap(<ApiKeys />)
    await user.click(
      await screen.findByRole('button', { name: /add your first provider/i }),
    )
    expect(screen.getByRole('combobox')).toHaveTextContent('Anthropic')
  })

  it('prepares the missing tool and managed profile after adding a working key', async () => {
    const user = userEvent.setup()
    preparation.status.mockResolvedValue({ installed: false, signed_in: false })
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() => expect(preparation.install).toHaveBeenCalled())
    expect(preparation.install.mock.calls[0][0]).toBe('claude')
    await waitFor(() => expect(preparation.resolve).toHaveBeenCalled())
    expect(preparation.resolve.mock.calls[0][0]).toBe('claude')
    expect(
      await screen.findByRole('button', { name: 'New session' }),
    ).toBeVisible()
    expect(
      screen.queryByLabelText(/settings folder|user home|configuration home/i),
    ).not.toBeInTheDocument()
    fakeRouter.reset('/')
  })

  it.each([
    ['openai', 'codex'],
    // Google's tool is Antigravity, as the gemini kind's hint says, not Gemini CLI.
    ['gemini', 'antigravity'],
    ['ollama', 'opencode'],
  ] as const)('prepares the missing %s tool %s', async (kind, driver) => {
    const user = userEvent.setup()
    preparation.status.mockResolvedValue({ installed: false, signed_in: false })
    const record = { ...registered, kind }
    providersApi.create.mockResolvedValue(record)
    providersApi.test.mockResolvedValue({
      ...record,
      probe_state: 'ok',
      models: ['a-model'],
    })
    fakeRouter.reset(`/providers?add=${kind}`)
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    // The wizard's "Add a local model" lands here: its address is already filled in.
    if (kind === 'ollama')
      expect(
        within(dialog).getByRole('textbox', { name: 'Endpoint' }),
      ).toHaveValue('http://127.0.0.1:11434')
    else
      await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() => expect(preparation.resolve).toHaveBeenCalled())
    expect(preparation.resolve.mock.calls[0][0]).toBe(driver)
    expect(preparation.install.mock.calls[0][0]).toBe(driver)
    fakeRouter.reset('/')
  })

  it('says an Ollama with no model is not ready, and goes on once it has one', async () => {
    const user = userEvent.setup()
    preparation.status.mockResolvedValue({ installed: false, signed_in: false })
    const record = {
      ...registered,
      kind: 'ollama',
      display_name: 'Ollama',
      probe_state: 'ok',
    }
    // The page reads the list again after the create and after each test.
    let row: object | null = null
    providersApi.list.mockImplementation(async () => ({
      items: row ? [row] : [],
    }))
    providersApi.create.mockImplementation(async () => (row = record))
    providersApi.test.mockResolvedValue(record)
    fakeRouter.reset('/providers?add=ollama')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    expect(await screen.findByText('No model yet')).toBeVisible()
    expect(
      screen.getAllByText(/download one with “ollama pull”/).length,
    ).toBeGreaterThan(0)
    expect(screen.queryByText('Accepted')).not.toBeInTheDocument()
    expect(preparation.install).not.toHaveBeenCalled()
    expect(
      screen.queryByText('Ready to start a session.'),
    ).not.toBeInTheDocument()

    providersApi.test.mockImplementation(
      async () => (row = { ...record, models: ['a-model'] }),
    )
    await user.click(screen.getByRole('button', { name: /test connection/i }))
    expect(
      await screen.findByRole('button', { name: 'New session' }),
    ).toBeVisible()
    expect(preparation.resolve.mock.calls[0][0]).toBe('opencode')
    expect(screen.getByText('Accepted')).toBeVisible()
    fakeRouter.reset('/')
  })

  it('keeps the saved provider and retries setup after an installation fails', async () => {
    const user = userEvent.setup()
    preparation.status.mockResolvedValue({ installed: false, signed_in: false })
    preparation.install.mockResolvedValueOnce({
      state: 'failed',
      error: 'Download unavailable',
    })
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Provider saved. Session setup failed: Download unavailable',
    )
    expect(preparation.resolve).not.toHaveBeenCalled()
    expect(
      screen.queryByPlaceholderText('Paste the key'),
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Retry setup' }))
    expect(
      await screen.findByRole('button', { name: 'New session' }),
    ).toBeVisible()
    expect(providersApi.create).toHaveBeenCalledTimes(1)
    expect(providersApi.test).toHaveBeenCalledTimes(1)
    fakeRouter.reset('/')
  })

  it.each(['system:admin', 'sessions:profile:write'])(
    'never turns provider write into %s authority',
    async (permission) => {
      const user = userEvent.setup()
      authState.can = (p) => p !== permission
      providersApi.create.mockResolvedValue(registered)
      providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
      fakeRouter.reset('/providers?add=anthropic')
      wrap(<ApiKeys />)
      const dialog = await screen.findByRole('dialog')
      await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
      await user.click(
        within(dialog).getByRole('button', { name: /^Add provider$/ }),
      )
      await waitFor(() => expect(toast.success).toHaveBeenCalledTimes(2))
      expect(preparation.status).not.toHaveBeenCalled()
      expect(preparation.install).not.toHaveBeenCalled()
      expect(preparation.resolve).not.toHaveBeenCalled()
      fakeRouter.reset('/')
    },
  )

  it('waits for required install assurance before resolving the profile', async () => {
    const user = userEvent.setup()
    preparation.status.mockResolvedValue({ installed: false, signed_in: false })
    preparation.install.mockRejectedValueOnce(
      new ApiError(403, 'step_up_required', 'Step-up required'),
    )
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(preparation.resolve).not.toHaveBeenCalled()
    expect(
      screen.getByRole('button', { name: 'Add your first provider' }),
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Add your first provider' }),
    ).toHaveAccessibleDescription('This server asks for its extra check')
    expect(screen.getByRole('button', { name: 'Retry setup' })).toBeDisabled()
    await act(async () => {
      useStepUpStore.getState().request?.retry?.()
    })
    await waitFor(() => expect(preparation.resolve).toHaveBeenCalledOnce())
    expect(providersApi.create).toHaveBeenCalledOnce()
    fakeRouter.reset('/')
  })

  it('shows the download instead of a spinner while the preparation installs', async () => {
    const user = userEvent.setup()
    preparation.status.mockResolvedValue({ installed: false, signed_in: false })
    preparation.install.mockImplementation(
      (
        _driver: string,
        _authority: unknown,
        onProgress?: (job: unknown) => void,
      ) => {
        onProgress?.({
          id: 'j1',
          state: 'running',
          // The page shows how far the download is, never the job's URLs or paths.
          progress:
            '  downloading from https://example.invalid/tool.tar.gz\n  downloaded 1.0 MiB of 4.0 MiB (25%)\n  downloaded 4.0 MiB of 4.0 MiB (100%)\n  probing the staged executable: /var/lib/olivares/tools/claude/claude --version\n',
        })
        return new Promise(() => {})
      },
    )
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    const installing =
      'Installing Claude Code for your first session: downloaded 4.0 MiB of 4.0 MiB (100%)'
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Add your first provider' }),
      ).toHaveAccessibleDescription(installing),
    )
    const status = screen
      .getAllByRole('status')
      .find((node) => node.textContent === installing)
    expect(status).toBeDefined()
    expect(status!.querySelector('.animate-spin')).toBeNull()
    fakeRouter.reset('/')
  })

  it("forgets a failed preparation's download before Retry", async () => {
    const user = userEvent.setup()
    preparation.status.mockResolvedValue({ installed: false, signed_in: false })
    preparation.install
      .mockImplementationOnce(
        async (
          _driver: string,
          _authority: unknown,
          onProgress?: (job: unknown) => void,
        ) => {
          onProgress?.({
            id: 'j1',
            state: 'running',
            progress: '  downloaded 1.0 MiB of 4.0 MiB (25%)\n',
          })
          throw new Error('connection reset')
        },
      )
      .mockImplementationOnce(() => new Promise(() => {}))
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await user.click(await screen.findByRole('button', { name: 'Retry setup' }))
    expect(
      screen.getByRole('button', { name: 'Add your first provider' }),
    ).toHaveAccessibleDescription(
      'Preparing Claude Code for your first session…',
    )
    expect(screen.queryByText(/^Installing Claude Code/)).toBeNull()
    fakeRouter.reset('/')
  })

  it('does not install after the preparing page leaves during status', async () => {
    const user = userEvent.setup()
    let finishStatus!: (value: { installed: boolean }) => void
    preparation.status.mockReturnValue(
      new Promise((resolve) => {
        finishStatus = resolve
      }),
    )
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic')
    const view = wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() => expect(preparation.status).toHaveBeenCalled())
    expect(
      screen.getByRole('button', { name: 'Add your first provider' }),
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Add your first provider' }),
    ).toHaveAccessibleDescription(
      'Preparing Claude Code for your first session…',
    )
    view.unmount()
    const authority = preparation.status.mock.calls[0][4]
    expect(authority.signal.aborted).toBe(true)
    finishStatus({ installed: false })
    await Promise.resolve()
    expect(preparation.install).not.toHaveBeenCalled()
    expect(preparation.resolve).not.toHaveBeenCalled()
    fakeRouter.reset('/')
  })

  it('says the provider was added, and leaves the verdict to the test it runs (SC, binary 12)', async () => {
    const user = userEvent.setup()
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({
      ...registered,
      probe_state: 'refused',
    })
    fakeRouter.reset('/providers?add=anthropic')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() => expect(providersApi.test).toHaveBeenCalled())
    // A refused key is a warning with its remedy, never a green check.
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        'The provider answered and rejected this credential. Rotate it.',
        undefined,
      ),
    )
    expect(toast.success.mock.calls.map(([m]) => m)).toEqual([
      'Provider added.',
    ])
    expect(toast.warning).toHaveBeenCalledTimes(1)
    expect(preparation.install).not.toHaveBeenCalled()
    expect(preparation.resolve).not.toHaveBeenCalled()
    fakeRouter.reset('/')
  })

  it('goes back where the key was asked for once it passes its test', async () => {
    const user = userEvent.setup()
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic&returnTo=%2Fonboarding')
    wrap(<ApiKeys />)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        to: '/onboarding',
        href: '/onboarding',
      }),
    )
    expect(preparation.install).not.toHaveBeenCalled()
    fakeRouter.reset('/')
  })

  it('stays when the new key is refused, and never goes to another origin', async () => {
    const user = userEvent.setup()
    providersApi.create.mockResolvedValue(registered)
    providersApi.test.mockResolvedValue({
      ...registered,
      probe_state: 'refused',
    })
    fakeRouter.reset('/providers?add=anthropic&returnTo=%2Fonboarding')
    const first = wrap(<ApiKeys />)
    let dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() => expect(providersApi.test).toHaveBeenCalledTimes(1))
    first.unmount()
    providersApi.test.mockResolvedValue({ ...registered, probe_state: 'ok' })
    fakeRouter.reset('/providers?add=anthropic&returnTo=%2F%2Fevil.example')
    wrap(<ApiKeys />)
    dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByPlaceholderText('Paste the key'), KEY)
    await user.click(
      within(dialog).getByRole('button', { name: /^Add provider$/ }),
    )
    await waitFor(() => expect(providersApi.test).toHaveBeenCalledTimes(2))
    // Closing the form clears `?add=` in place (a search patch); nothing leaves the page.
    const leaves = navigate.mock.calls.filter(
      ([to]) =>
        (to as { to?: string; href?: string }).to !== undefined ||
        (to as { href?: string }).href !== undefined,
    )
    expect(leaves).toEqual([])
    fakeRouter.reset('/')
  })

  // Sharing an organization key (nobody's own) with everyone is Olivares AI Engineer's
  // (edition-organization-key.tsx, which the Community export withholds): a build without
  // its slot offers no such item, and every other item stays where it is.
  const share = EDITION_SLOTS.useProviderShareAction
    ? ['Share with everyone']
    : []

  it('keeps a table row to Test connection and its menu, where the other actions are', async () => {
    const user = userEvent.setup()
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    const row = await screen.findByRole('row', { name: /Anthropic \(prod\)/ })
    expect(
      within(row)
        .getAllByRole('button')
        .map((b) => b.getAttribute('aria-label') ?? b.textContent),
    ).toEqual(['Test connection', 'Row actions for Anthropic (prod)'])
    await user.click(
      within(row).getByRole('button', {
        name: 'Row actions for Anthropic (prod)',
      }),
    )
    expect(
      (await screen.findAllByRole('menuitem')).map((i) => i.textContent),
    ).toEqual([
      'Default model',
      'Use with an account',
      'Rotate key',
      ...share,
      'Disable',
      'Revoke',
    ])
  })

  // Where AI access opens (Business), a key's menu assigns the key itself and each tool that
  // runs on its kind: the page opens on the key or the tool, to tick the departments, groups
  // and people who may use it. In Business a key reaches nobody until it is assigned.
  it('assigns the tools a key runs from its row menu', async () => {
    aiAccess.placed = true
    const user = userEvent.setup()
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    const row = await screen.findByRole('row', { name: /Anthropic \(prod\)/ })
    await user.click(
      within(row).getByRole('button', {
        name: 'Row actions for Anthropic (prod)',
      }),
    )
    expect(
      (await screen.findAllByRole('menuitem')).map((i) => i.textContent),
    ).toEqual([
      'Default model',
      'Use with an account',
      'Who may use this provider',
      'Assign Claude Code',
      'Assign OpenCode',
      'Assign Kimi Code',
      'Assign GLM Agent',
      'Rotate key',
      ...share,
      'Disable',
      'Revoke',
    ])
    await user.click(
      screen.getByRole('menuitem', { name: 'Assign Claude Code' }),
    )
    expect(navigate).toHaveBeenCalledWith({
      to: '/group-access',
      search: { tool: 'claude' },
    })
  })

  // The command line takes the name too: the reference is only for telling two apart.
  it('shows the reference of a provider only where two share a name', async () => {
    providersApi.list.mockResolvedValue({
      items: [
        registered,
        { ...registered, provider_ref: 'prv_2' },
        { ...registered, provider_ref: 'prv_3', display_name: 'Only one' },
      ],
    })
    wrap(<ApiKeys />)
    expect(await screen.findByText('prv_1')).toBeInTheDocument()
    expect(screen.getByText('prv_2')).toBeInTheDocument()
    expect(screen.queryByText('prv_3')).toBeNull()
  })

  it('counts one model as one model', async () => {
    providersApi.list.mockResolvedValue({
      items: [{ ...registered, probe_state: 'ok', models: ['a-model'] }],
    })
    wrap(<ApiKeys />)
    expect(await screen.findByText('1 model')).toBeInTheDocument()
  })

  // Business with the source bindings off (an upgraded server): the administrator is told how
  // to assign a key, which otherwise reaches nobody but its administrators.
  it('says how to assign a key when AI access is in the build but off', async () => {
    aiAccess.placed = true
    aiAccess.opens = false
    useModulesStore.getState().setOff(['sourcescope'])
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    expect(
      await screen.findByText(
        'A provider here reaches only its administrators until it is assigned. To assign it, turn on Source binding in Settings › Modules.',
      ),
    ).toBeInTheDocument()
  })

  // Olivares AI Engineer: the build holds the page, the edition does not, and the module is on.
  it('names no switch to turn on where the edition does not hold AI access', async () => {
    aiAccess.placed = true
    aiAccess.opens = false
    aiAccess.edition = 'business'
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    expect(screen.queryByText(/turn on Source binding/)).toBeNull()
  })

  it('assigns the key itself from its row menu', async () => {
    aiAccess.placed = true
    const user = userEvent.setup()
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    const row = await screen.findByRole('row', { name: /Anthropic \(prod\)/ })
    await user.click(
      within(row).getByRole('button', {
        name: 'Row actions for Anthropic (prod)',
      }),
    )
    await user.click(
      await screen.findByRole('menuitem', {
        name: 'Who may use this provider',
      }),
    )
    expect(navigate).toHaveBeenCalledWith({
      to: '/group-access',
      search: { provider: registered.provider_ref },
    })
  })

  it.each([
    ['ok', 'success', 'The provider answered and accepted this credential.'],
    [
      'refused',
      'warning',
      'The provider answered and rejected this credential. Rotate it.',
    ],
    [
      'unreachable',
      'warning',
      'The endpoint did not answer. This says nothing about the credential.',
    ],
  ] as const)(
    'reports a %s connection test as a %s toast',
    async (probe_state, intent, message) => {
      const user = userEvent.setup()
      providersApi.list.mockResolvedValue({ items: [registered] })
      providersApi.test.mockResolvedValue({ ...registered, probe_state })
      wrap(<ApiKeys />)
      await user.click(
        await screen.findByRole('button', { name: 'Test connection' }),
      )
      await waitFor(() =>
        expect(toast[intent]).toHaveBeenCalledWith(message, undefined),
      )
      for (const other of ['success', 'warning', 'error', 'info'] as const)
        if (other !== intent) expect(toast[other]).not.toHaveBeenCalled()
    },
  )

  // An endpoint that did not answer says why, in the row and in the test's toast: the engine's
  // sentence about the last probe (a refused connection, a timeout, a host's policy), not a bare
  // «Unreachable» that leaves the administrator nothing to follow.
  it('names the cause of an unreachable endpoint in its row and in the test toast', async () => {
    const detail = 'dial tcp 10.88.70.20:18090: connect: connection refused'
    providersApi.list.mockResolvedValue({
      items: [
        { ...registered, probe_state: 'unreachable', probe_detail: detail },
      ],
    })
    providersApi.test.mockResolvedValue({
      ...registered,
      probe_state: 'unreachable',
      probe_detail: detail,
    })
    const user = userEvent.setup()
    wrap(<ApiKeys />)
    expect(await screen.findByText(`Why: ${detail}`)).toBeInTheDocument()
    await user.click(
      await screen.findByRole('button', { name: 'Test connection' }),
    )
    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        `The endpoint did not answer. This says nothing about the credential. Why: ${detail}`,
        undefined,
      ),
    )
  })

  // In a container 127.0.0.1 is the container itself: the row of an Ollama that did not answer
  // there says which address to give. At another address that sentence would be wrong.
  it.each([
    ['http://127.0.0.1:11434', true],
    ['http://localhost:11434', true],
    ['http://[::1]:11434', true],
    ['http://192.168.1.20:11434', false],
  ])(
    'says what to do about an Ollama that does not answer at %s',
    async (base_url, own) => {
      providersApi.list.mockResolvedValue({
        items: [
          {
            ...registered,
            kind: 'ollama',
            base_url,
            probe_state: 'unreachable',
          },
        ],
      })
      wrap(<ApiKeys />)
      expect(await screen.findByText('Unreachable')).toBeVisible()
      const hint = screen.queryByText(
        /that address is the container itself\. Add the provider again with the private network address/,
      )
      if (own) expect(hint).toBeVisible()
      else expect(hint).not.toBeInTheDocument()
    },
  )

  it("opens the form on the provider ?add= names, and on nothing it doesn't know", async () => {
    fakeRouter.reset('/providers?add=openai')
    const first = wrap(<ApiKeys />)
    expect(await screen.findByRole('combobox')).toHaveTextContent('OpenAI')
    first.unmount()
    fakeRouter.reset('/providers?add=nope')
    wrap(<ApiKeys />)
    await screen.findByRole('button', { name: /add your first provider/i })
    expect(screen.queryByRole('combobox')).toBeNull()
    fakeRouter.reset('/')
  })
})

it('explains Add an API key while another provider connection is being tested', async () => {
  fakeRouter.reset('/providers')
  providersApi.list.mockResolvedValue({ items: [registered] })
  providersApi.test.mockImplementationOnce(() => new Promise(() => {}))
  wrap(<ApiKeys />)
  await userEvent.click(
    await screen.findByRole('button', { name: 'Test connection' }),
  )
  const add = screen.getByRole('button', { name: 'Add an API key' })
  await waitFor(() => expect(add).toBeDisabled())
  expect(add).toHaveAccessibleDescription('Testing…')
})

describe('which profiles run on each key', () => {
  const claudeC: ProviderAccountDTO = {
    account_ref: 'ppf_c',
    name: 'claude-c',
    driver: 'claude',
    environment_ref: 'xenv_1',
    state: 'active',
    home_mode: 'managed',
    home_generation: 1,
    home_relative: '',
    isolation_level: 'shared',
    auth_source: 'managed_injection',
    provider_record_ref: 'prv_1',
    identity: '',
    identity_source: 'none',
    created_at: '2026-10-01T10:00:00Z',
    updated_at: '2026-10-01T10:00:00Z',
  }

  it('names them on the key, for a reader of the accounts', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [claudeC],
      has_more: false,
    })
    wrap(<ApiKeys />)
    expect(
      await screen.findByRole('columnheader', { name: 'Accounts' }),
    ).toBeInTheDocument()
    // The header stands while the table loads: wait for the row, then for its users.
    const row = (await screen.findByText('Anthropic (prod)')).closest('tr')!
    expect(await within(row).findByText('claude-c')).toBeInTheDocument()
  })

  it('says that no account is set to a key, and not a dash', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [],
      has_more: false,
    })
    wrap(<ApiKeys />)
    const row = (await screen.findByText('Anthropic (prod)')).closest('tr')!
    expect(await within(row).findByText('None')).toBeInTheDocument()
  })

  it('keeps the column while the read is out, and says under the table when it failed', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    vi.mocked(agentOpsApi.listAccounts).mockRejectedValue(new Error('down'))
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    expect(
      screen.getByRole('columnheader', { name: 'Accounts' }),
    ).toBeInTheDocument()
    expect(
      await screen.findByText('Which accounts use each key could not be read.'),
    ).toBeInTheDocument()
  })

  it('says under the table when the profiles were cut, rather than a key nobody uses', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    vi.mocked(agentOpsApi.listAccounts).mockResolvedValue({
      items: [],
      has_more: true,
      cursor: 'next',
    })
    wrap(<ApiKeys />)
    expect(
      await screen.findByText(
        'Some accounts were not read: a key may be used by more than shown.',
      ),
    ).toBeInTheDocument()
    const row = screen.getByText('Anthropic (prod)').closest('tr')!
    const header = screen.getByRole('columnheader', { name: 'Accounts' })
    const at = screen.getAllByRole('columnheader').indexOf(header)
    const usedBy = within(row).getAllByRole('gridcell')[at]!
    expect(usedBy).toBeEmptyDOMElement()
  })

  it('leaves the column out, and reads no account, for a reader who cannot read them', async () => {
    authState.can = (p: string) => p !== 'sessions:account:read'
    providersApi.list.mockResolvedValue({ items: [registered] })
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    expect(screen.queryByRole('columnheader', { name: 'Accounts' })).toBeNull()
    expect(agentOpsApi.listAccounts).not.toHaveBeenCalled()
  })
})

describe('what each key spent in 30 days', () => {
  // Money is read under the Engineer licence that Usage holds.
  beforeEach(() => {
    edition.holdsEngineer = true
  })

  const second = {
    provider_ref: 'prv_2',
    kind: 'openai' as const,
    display_name: 'OpenAI (team)',
    key_hint: '…WXYZ',
    state: 'active' as const,
  }
  const total = (over: Record<string, unknown>) => ({
    runs: 1,
    input_tokens: null,
    output_tokens: null,
    runs_without_tokens: 1,
    runs_without_cost: 0,
    ...over,
  })
  const cellOf = async (name: string) => {
    const header = await screen.findByRole('columnheader', {
      name: /spend, 30 days$/i,
    })
    const at = screen.getAllByRole('columnheader').indexOf(header)
    const row = screen.getByText(name).closest('tr')!
    return within(row).getAllByRole('gridcell')[at]!
  }

  it('adds a Spend column from one read by key, for a person Usage opens for', async () => {
    usagePath.value = '/usage'
    providersApi.list.mockResolvedValue({ items: [registered, second] })
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'key',
      scope: 'all',
      items: [total({ key: 'prv_1', runs: 3, cost_micro_usd: 12_340_000 })],
    })
    wrap(<ApiKeys />)
    if (!HOLDS_EDITION_FOLDERS) {
      expect(await screen.findByText('Anthropic (prod)')).toBeInTheDocument()
      expect(
        screen.queryByRole('columnheader', { name: /spend, 30 days$/i }),
      ).toBeNull()
      expect(read).not.toHaveBeenCalled()
      return
    }
    await screen.findByText('Anthropic (prod)')
    await waitFor(async () =>
      expect(await cellOf('Anthropic (prod)')).toHaveTextContent('$12.34'),
    )
    expect(
      screen.getByRole('columnheader', { name: 'Spend, 30 days' }),
    ).toBeInTheDocument()
    // A key no session used in the window: said, not $0.00.
    expect(await cellOf('OpenAI (team)')).toHaveTextContent('No sessions')
    expect(read).toHaveBeenCalledTimes(1)
    expect(read).toHaveBeenCalledWith(
      {
        group_by: 'key',
        since: expect.stringMatching(/^\d{4}-\d\d-\d\dT00:00:00Z$/),
      },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('says it is the person’s own spend when the engine totaled only their runs, below Business', async () => {
    usagePath.value = '/usage'
    providersApi.list.mockResolvedValue({ items: [registered, second] })
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'key',
      scope: 'own',
      items: [total({ key: 'prv_1', runs: 3, cost_micro_usd: 12_340_000 })],
    })
    wrap(<ApiKeys />)
    if (!HOLDS_EDITION_FOLDERS) {
      expect(await screen.findByText('Anthropic (prod)')).toBeInTheDocument()
      expect(
        screen.queryByRole('columnheader', { name: /spend, 30 days$/i }),
      ).toBeNull()
      expect(read).not.toHaveBeenCalled()
      return
    }
    await screen.findByText('Anthropic (prod)')
    await waitFor(async () =>
      expect(await cellOf('Anthropic (prod)')).toHaveTextContent('$12.34'),
    )
    expect(
      screen.getByRole('columnheader', { name: 'Your spend, 30 days' }),
    ).toBeInTheDocument()
    // A key the team used but this person did not is not «unused».
    expect(await cellOf('OpenAI (team)')).toHaveTextContent('You ran none')
    expect(document.body).not.toHaveTextContent('No sessions')
  })

  it('takes a read that names no scope as the person’s own, never as everyone’s', async () => {
    usagePath.value = '/usage'
    providersApi.list.mockResolvedValue({ items: [registered] })
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'key',
      items: [],
    })
    wrap(<ApiKeys />)
    if (!HOLDS_EDITION_FOLDERS) {
      expect(await screen.findByText('Anthropic (prod)')).toBeInTheDocument()
      expect(
        screen.queryByRole('columnheader', { name: /spend, 30 days$/i }),
      ).toBeNull()
      expect(read).not.toHaveBeenCalled()
      return
    }
    await screen.findByText('Anthropic (prod)')
    expect(await cellOf('Anthropic (prod)')).toHaveTextContent('You ran none')
    expect(
      screen.getByRole('columnheader', { name: 'Your spend, 30 days' }),
    ).toBeInTheDocument()
  })

  it('says a cost no run reported is not reported, never $0.00', async () => {
    usagePath.value = '/usage'
    providersApi.list.mockResolvedValue({ items: [registered] })
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'key',
      items: [total({ key: 'prv_1', runs: 2, cost_micro_usd: null })],
    })
    wrap(<ApiKeys />)
    if (!HOLDS_EDITION_FOLDERS) {
      expect(await screen.findByText('Anthropic (prod)')).toBeInTheDocument()
      expect(
        screen.queryByRole('columnheader', { name: /spend, 30 days$/i }),
      ).toBeNull()
      expect(read).not.toHaveBeenCalled()
      return
    }
    await screen.findByText('Anthropic (prod)')
    await waitFor(async () =>
      expect(await cellOf('Anthropic (prod)')).toHaveTextContent(
        'Cost not reported',
      ),
    )
    expect(document.body).not.toHaveTextContent('$0')
  })

  it('has no Spend column, and reads no usage, where Usage does not open', async () => {
    providersApi.list.mockResolvedValue({ items: [registered] })
    const read = observeUsageRequest().mockResolvedValue({
      group_by: 'key',
      items: [],
    })
    wrap(<ApiKeys />)
    await screen.findByText('Anthropic (prod)')
    expect(
      screen.queryByRole('columnheader', { name: /spend, 30 days$/i }),
    ).toBeNull()
    expect(read).not.toHaveBeenCalled()
  })

  it('says under the table when the spend could not be read, and shows no amount', async () => {
    usagePath.value = '/usage'
    providersApi.list.mockResolvedValue({ items: [registered] })
    const read = observeUsageRequest().mockRejectedValue(new Error('down'))
    wrap(<ApiKeys />)
    if (!HOLDS_EDITION_FOLDERS) {
      expect(await screen.findByText('Anthropic (prod)')).toBeInTheDocument()
      expect(
        screen.queryByRole('columnheader', { name: /spend, 30 days$/i }),
      ).toBeNull()
      expect(read).not.toHaveBeenCalled()
      return
    }
    expect(
      await screen.findByText('What each key spent could not be read.'),
    ).toBeInTheDocument()
    expect(document.body).not.toHaveTextContent('$')
    expect(await cellOf('Anthropic (prod)')).not.toHaveTextContent(
      'No sessions',
    )
  })
})

/** Observe the usage read at the HTTP boundary in either build, including its absence. */
function observeUsageRequest() {
  const usage =
    vi.fn<
      (
        query: RequestOptions['query'],
        options: RequestOptions,
      ) => Promise<RunUsageDTO>
    >()
  const get = http.get
  const transport = vi
    .spyOn(http, 'get')
    .mockImplementation(
      <T,>(path: string, options?: Omit<RequestOptions, 'method' | 'body'>) => {
        if (path !== '/v1/m/sessions/usage') return get<T>(path, options)
        const { query, ...request } = options ?? {}
        return usage(query, request) as Promise<T>
      },
    )
  onTestFinished(() => {
    transport.mockRestore()
  })
  return usage
}
