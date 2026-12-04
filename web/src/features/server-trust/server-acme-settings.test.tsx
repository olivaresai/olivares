// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings › Server address › A certificate the server renews by itself (ACME DNS-01): IT saves
// the contact, the DNS provider and its token, which is never shown again; is told why Save is
// unavailable; sees how the last attempt went; and stops renewing with one confirmed action.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent, waitFor } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import {
  ServerAcmeSettings,
  serverAcmeApi,
  type ServerACME,
} from './server-acme-settings'

const toasts = vi.hoisted(() => ({
  success: vi.fn(),
  warning: vi.fn(),
  error: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast: toasts }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    principal: { actor: 'admin' },
    isSuperadmin: true,
    can: () => true,
  }),
}))

const off: ServerACME = {
  enabled: false,
  directory: 'https://acme-v02.api.letsencrypt.org/directory',
  token_stored: false,
  providers: ['cloudflare'],
  provider_fields: [],
  unavailable_providers: [],
  address: 'ai.corp.example',
  admin_step_up: 'totp',
}
const on: ServerACME = {
  ...off,
  enabled: true,
  email: 'it@corp.example',
  provider: 'cloudflare',
  token_stored: true,
  last_attempt_at: '2026-11-17T03:00:00Z',
  last_issued_at: '2026-11-17T03:00:00Z',
}
const TOKEN = 'dns-provider-token-0123456789'

beforeEach(() => {
  toasts.success.mockClear()
  vi.spyOn(serverAcmeApi, 'get').mockResolvedValue(off)
})
afterEach(() => vi.restoreAllMocks())

describe('ServerAcmeSettings', () => {
  it('says why Save is unavailable until the contact and the token are there', async () => {
    renderIntel(<ServerAcmeSettings />)
    const save = await screen.findByRole('button', {
      name: /save and obtain a certificate/i,
    })
    expect(save).toHaveAttribute('aria-disabled', 'true')
    expect(save).toHaveAccessibleDescription(
      /contact address and the DNS provider token first/i,
    )
  })

  it('says the step-up and the server address come first', async () => {
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue({
      ...off,
      admin_step_up: 'none',
    })
    const { unmount } = renderIntel(<ServerAcmeSettings />)
    expect(
      await screen.findByRole('button', { name: /save and obtain/i }),
    ).toHaveAccessibleDescription(/extra check/i)
    unmount()
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue({ ...off, address: '' })
    renderIntel(<ServerAcmeSettings />)
    expect(
      await screen.findByRole('button', { name: /save and obtain/i }),
    ).toHaveAccessibleDescription(/save the server address above first/i)
  })

  it('saves the contact, the provider and the token, then empties the token field', async () => {
    const put = vi.spyOn(serverAcmeApi, 'save').mockResolvedValue(on)
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    await user.type(
      await screen.findByLabelText('Contact address'),
      'it@corp.example',
    )
    await user.type(screen.getByLabelText('DNS provider token'), TOKEN)
    await user.click(screen.getByRole('button', { name: /save and obtain/i }))
    await waitFor(() =>
      expect(put.mock.calls[0][0]).toEqual({
        email: 'it@corp.example',
        provider: 'cloudflare',
        directory: undefined,
        token: TOKEN,
      }),
    )
    await waitFor(() =>
      expect(toasts.success.mock.calls[0][0]).toMatch(/asking the authority/i),
    )
    expect(
      await screen.findByText(/On, for ai\.corp\.example/),
    ).toBeInTheDocument()
    expect(screen.getByLabelText('DNS provider token')).toHaveValue('')
    expect(document.body.textContent).not.toContain(TOKEN)
  })

  it('uses the selected provider’s fields and discards credentials when the selection changes', async () => {
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue({
      ...on,
      providers: ['cloudflare', 'godaddy'],
      provider_fields: [
        {
          name: 'cloudflare',
          fields: [{ name: 'CF_DNS_API_TOKEN', secret: true }],
        },
        {
          name: 'godaddy',
          fields: [
            { name: 'GODADDY_API_KEY', secret: true },
            { name: 'GODADDY_API_SECRET', secret: true },
          ],
        },
      ],
    })
    const put = vi.spyOn(serverAcmeApi, 'save').mockResolvedValue(on)
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    await user.type(
      await screen.findByLabelText('CF_DNS_API_TOKEN'),
      'old-provider-value',
    )
    await user.click(screen.getByRole('combobox', { name: 'DNS provider' }))
    await user.click(await screen.findByRole('option', { name: 'godaddy' }))
    expect(screen.queryByLabelText('CF_DNS_API_TOKEN')).toBeNull()
    const save = () =>
      screen.getByRole('button', { name: /save and obtain again/i })
    await user.type(screen.getByLabelText('GODADDY_API_KEY'), 'sample-key')
    expect(save()).toHaveAttribute('aria-disabled', 'true')
    const secret = screen.getByLabelText('GODADDY_API_SECRET')
    expect(secret).toHaveAttribute('type', 'password')
    await user.type(secret, 'sample-secret')
    expect(save()).not.toHaveAttribute('aria-disabled', 'true')
    await user.click(save())
    await waitFor(() =>
      expect(put.mock.calls[0][0]).toEqual({
        email: on.email,
        directory: on.directory,
        provider: 'godaddy',
        fields: {
          GODADDY_API_KEY: 'sample-key',
          GODADDY_API_SECRET: 'sample-secret',
        },
      }),
    )
  })

  it('blocks saving an empty replacement for a stored credential file', async () => {
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue({
      ...on,
      provider: 'gcloud',
      providers: ['gcloud'],
      provider_fields: [
        {
          name: 'gcloud',
          fields: [
            { name: 'GCE_SERVICE_ACCOUNT_FILE', secret: true, file: true },
          ],
        },
      ],
    })
    const put = vi.spyOn(serverAcmeApi, 'save')
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    const file = await screen.findByLabelText('GCE_SERVICE_ACCOUNT_FILE')
    const save = () =>
      screen.getByRole('button', { name: /save and obtain again/i })
    await user.upload(file, new File([], 'account.json'))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /readable credential file/i,
    )
    expect(save()).toHaveAttribute('aria-disabled', 'true')
    await user.click(save())
    expect(put).not.toHaveBeenCalled()
  })

  it('keeps the stored token when the field is left empty', async () => {
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue(on)
    const put = vi.spyOn(serverAcmeApi, 'save').mockResolvedValue(on)
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    expect(await screen.findByText(/a token is stored/i)).toBeInTheDocument()
    await user.click(
      screen.getByRole('button', { name: /save and obtain again/i }),
    )
    await waitFor(() => expect(put.mock.calls[0][0].token).toBeUndefined())
  })

  it('shows why the last attempt did not issue', async () => {
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue({
      ...on,
      last_error: 'the DNS provider refused the token',
    })
    renderIntel(<ServerAcmeSettings />)
    expect(
      await screen.findByText(
        /did not issue a certificate: the DNS provider refused the token/i,
      ),
    ).toBeInTheDocument()
  })

  it('answers a refused setting with the engine sentence', async () => {
    vi.spyOn(serverAcmeApi, 'save').mockRejectedValue(
      new ApiError(
        400,
        'bad_request',
        "email must be one address, the ACME account's contact",
      ),
    )
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    await user.type(
      await screen.findByLabelText('Contact address'),
      'it@corp.example',
    )
    await user.type(screen.getByLabelText('DNS provider token'), TOKEN)
    await user.click(screen.getByRole('button', { name: /save and obtain/i }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/one address/)
  })

  it('stops renewing after a confirmation', async () => {
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue(on)
    const del = vi.spyOn(serverAcmeApi, 'remove').mockResolvedValue(off)
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    await user.click(
      await screen.findByRole('button', { name: /stop renewing/i }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent(/certificate in use stays/i)
    await user.click(
      screen.getAllByRole('button', { name: /stop renewing/i }).at(-1)!,
    )
    await waitFor(() => expect(del).toHaveBeenCalled())
    await waitFor(() =>
      expect(toasts.success.mock.calls[0][0]).toMatch(/no longer renews/i),
    )
  })

  it('says after removal that the deployment-wide token remains and how to retire it', async () => {
    const legacy = {
      name: 'server/acme-dns-token',
      stored_at: '2026-11-01T00:00:00Z',
      nodes: [
        {
          directory: 'node-b',
          address: 'b.corp.example',
          since: '2026-11-02T00:00:00Z',
        },
      ],
      retire_command: 'olivares certificate acme retire-legacy-token',
    }
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue(on)
    vi.spyOn(serverAcmeApi, 'remove').mockResolvedValue({
      ...off,
      legacy_token: legacy,
    })
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    expect(screen.queryByText(/deployment-wide DNS token/i)).toBeNull()
    await user.click(
      await screen.findByRole('button', { name: /stop renewing/i }),
    )
    await user.click(
      screen.getAllByRole('button', { name: /stop renewing/i }).at(-1)!,
    )
    const notice = await screen.findByText(/deployment-wide DNS token/i)
    expect(notice).toHaveTextContent('server/acme-dns-token')
    expect(notice).toHaveTextContent(
      'olivares certificate acme retire-legacy-token',
    )
  })

  it('lists the providers the server does not offer, each with its reason and lego source', async () => {
    const lego = 'github.com/go-acme/lego/v4@v4.35.2'
    vi.spyOn(serverAcmeApi, 'get').mockResolvedValue({
      ...off,
      unavailable_providers: [
        {
          name: 'acme-dns',
          reason: 'keeps_registrations_outside',
          detail: 'x',
          sources: [
            `${lego}/providers/dns/acmedns/acmedns.go:250`,
            `${lego}/providers/dns/acmedns/acmedns.go:253`,
          ],
        },
        {
          name: 'azure',
          reason: 'replaced_upstream',
          detail: 'x',
          sources: [`${lego}/providers/dns/azure/azure.go:143`],
        },
        {
          name: 'cloudxns',
          reason: 'shut_down_upstream',
          detail: 'x',
          sources: [`${lego}/providers/dns/cloudxns/cloudxns.go:50`],
        },
        {
          name: 'exec',
          reason: 'runs_external_program',
          detail: 'x',
          sources: [`${lego}/providers/dns/exec/exec.go:122`],
        },
        {
          name: 'googledomains',
          reason: 'shut_down_upstream',
          detail: 'x',
          sources: [`${lego}/providers/dns/googledomains/googledomains.go:47`],
        },
        {
          name: 'manual',
          reason: 'waits_on_standard_input',
          detail: 'x',
          sources: [`${lego}/challenge/dns01/dns_challenge_manual.go:40`],
        },
      ],
    })
    const user = userEvent.setup()
    renderIntel(<ServerAcmeSettings />)
    await user.click(
      await screen.findByText(/DNS providers the server does not offer/i),
    )
    const rows = screen.getAllByRole('listitem')
    expect(rows).toHaveLength(6)
    const text = (name: string) =>
      rows.find((row) => row.textContent?.startsWith(name + ':'))
        ?.textContent ?? ''
    expect(text('cloudxns')).toMatch(/shut down/i)
    expect(text('cloudxns')).toContain(
      `${lego}/providers/dns/cloudxns/cloudxns.go:50`,
    )
    expect(text('googledomains')).toContain('googledomains.go:47')
    expect(text('azure')).toMatch(/azuredns/)
    expect(text('azure')).toContain('azure.go:143')
    expect(text('exec')).toMatch(/external program/i)
    expect(text('exec')).toContain('exec.go:122')
    expect(text('manual')).toMatch(/standard input/i)
    expect(text('manual')).toContain('dns_challenge_manual.go:40')
    expect(text('acme-dns')).toMatch(/external service/i)
    expect(text('acme-dns')).toContain('acmedns.go:250, ')
    expect(text('acme-dns')).toContain('acmedns.go:253')
    // The engine's English detail is the fallback only: every reason has its own words.
    for (const row of rows) expect(row.textContent).not.toContain(': x ')
  })
})
