// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings > Server address renames the server. Saving restarts it, so it asks first,
// says what the restart does, and answers a refusal in the field with the fix.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent, waitFor, within } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import {
  ServerAddressSettings,
  serverAddressApi,
  type ServerAddress,
} from './server-address-settings'

const info = vi.hoisted(() => ({
  ownCa: true,
  limitedTo: undefined as string[] | undefined,
}))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    data: info.ownCa
      ? { ca_fingerprint_sha256: 'AA:BB', ca_limited_to: info.limitedTo }
      : {},
  }),
}))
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

const base: ServerAddress = {
  public_url: 'https://10.0.0.5:8443',
  saved_public_url: 'https://10.0.0.5:8443',
  set_by_deployment: false,
  admin_step_up: 'totp',
  restarting: false,
  ca_replaceable: false,
  port: 8443,
  saved_port: 0,
  default_port: 8443,
  port_set_by_deployment: false,
}

beforeEach(() => {
  toasts.success.mockClear()
  info.ownCa = true
  info.limitedTo = undefined
  vi.spyOn(serverAddressApi, 'get').mockResolvedValue(base)
})
afterEach(() => vi.restoreAllMocks())

async function typeAddress(
  user: ReturnType<typeof userEvent.setup>,
  url: string,
) {
  const field = await screen.findByLabelText('Server address')
  await user.clear(field)
  await user.type(field, url)
}

describe('ServerAddressSettings', () => {
  it('gives an example that is not a product name', async () => {
    renderIntel(<ServerAddressSettings />)
    expect(
      await screen.findByText(/https:\/\/ai\.example\.lan:8443/),
    ).toBeInTheDocument()
  })

  it('says why Save is unavailable until the address changes', async () => {
    renderIntel(<ServerAddressSettings />)
    const save = await screen.findByRole('button', {
      name: /save and restart/i,
    })
    expect(save).toHaveAttribute('aria-disabled', 'true')
    expect(save).toHaveAccessibleDescription(/change the address first/i)
  })

  it('asks before restarting and says what the restart does', async () => {
    const save = vi.spyOn(serverAddressApi, 'save').mockResolvedValue({
      ...base,
      saved_public_url: 'https://ai.example.lan:8443',
      restarting: true,
    })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await typeAddress(user, 'https://ai.example.lan:8443')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    expect(save).not.toHaveBeenCalled()
    expect(dialog).toHaveTextContent(/open sessions drop/i)
    expect(dialog).toHaveTextContent(/certificate is reissued/i)
    expect(dialog).toHaveTextContent(/name must resolve/i)
    expect(dialog).toHaveTextContent(/links already sent keep the old address/i)
    expect(dialog).toHaveTextContent(
      /passkeys made for the old address stop working/i,
    )
    await user.click(
      within(dialog).getByRole('button', { name: /save and restart/i }),
    )
    await waitFor(() => expect(save).toHaveBeenCalled())
  })

  it('says a name the authority does not cover gets a new authority, trusted once on each device', async () => {
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await typeAddress(user, 'https://ai.example.lan:8443')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent(/a new authority is made for it/i)
    expect(dialog).toHaveTextContent(
      /every device then trusts the server once again from the trust page/i,
    )
  })

  it('tells the administrator to install the new authority on each device when the save made one', async () => {
    vi.spyOn(serverAddressApi, 'save').mockResolvedValue({
      ...base,
      saved_public_url: 'https://ai.example.lan:8443',
      restarting: true,
      ca_replaced: true,
    })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await typeAddress(user, 'https://ai.example.lan:8443')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /save and restart/i }),
    )
    await waitFor(() => expect(toasts.success).toHaveBeenCalled())
    const said = String(toasts.success.mock.calls[0][0])
    expect(said).toMatch(/new address and a new authority/i)
    expect(said).toMatch(/once on each device from the trust page/i)
    expect(said).toContain('https://ai.example.lan:8443')
  })

  it('says nothing of a new authority when the save kept the one the server has', async () => {
    vi.spyOn(serverAddressApi, 'save').mockResolvedValue({
      ...base,
      saved_public_url: 'https://ai.example.lan:8443',
      restarting: true,
    })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await typeAddress(user, 'https://ai.example.lan:8443')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /save and restart/i }),
    )
    await waitFor(() => expect(toasts.success).toHaveBeenCalled())
    expect(String(toasts.success.mock.calls[0][0])).not.toMatch(
      /new authority/i,
    )
  })

  it('offers no replacement when the authority already carries the limit', async () => {
    renderIntel(<ServerAddressSettings />)
    await screen.findByLabelText('Server address')
    expect(
      screen.queryByRole('button', { name: /replace the authority/i }),
    ).not.toBeInTheDocument()
  })

  it('labels an older authority and replaces it only after the administrator confirms', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      ca_replaceable: true,
    })
    const replace = vi
      .spyOn(serverAddressApi, 'replaceAuthority')
      .mockResolvedValue({ restarting: true })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    expect(
      await screen.findByText(/issued before this version and is not limited/i),
    ).toBeInTheDocument()
    await user.click(
      screen.getByRole('button', { name: /replace the authority/i }),
    )
    const dialog = await screen.findByRole('dialog')
    expect(replace).not.toHaveBeenCalled()
    expect(dialog).toHaveTextContent(
      /every device must trust the server again/i,
    )
    await user.click(
      within(dialog).getByRole('button', { name: /replace the authority/i }),
    )
    await waitFor(() => expect(replace).toHaveBeenCalled())
  })

  it('says a limited authority does not cover the declared name, and renews it only when asked', async () => {
    // The authority is never replaced on its own: an install declared at olivares.local whose
    // authority was made for {localhost, olivares} serves its other names until this.
    info.limitedTo = ['olivares', '192.168.77.80']
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      public_url: 'https://olivares.local:8443',
      saved_public_url: '',
      set_by_deployment: true,
      ca_replaceable: true,
    })
    const replace = vi
      .spyOn(serverAddressApi, 'replaceAuthority')
      .mockResolvedValue({ restarting: true })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    expect(
      await screen.findByText(
        /made before olivares\.local was its address and does not cover it/i,
      ),
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/issued before this version and is not limited/i),
    ).not.toBeInTheDocument()
    expect(replace).not.toHaveBeenCalled()
    await user.click(
      screen.getByRole('button', { name: /replace the authority/i }),
    )
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', {
        name: /replace the authority/i,
      }),
    )
    await waitFor(() => expect(replace).toHaveBeenCalled())
  })

  it('says a new LAN address the authority does not permit, where the server is still reachable, and offers the renewal', async () => {
    // DHCP gave the server 192.168.77.81; its kept authority permits olivares, olivares.local and
    // the old address. Nothing replaces it on its own: the administrator is told, and asked.
    info.limitedTo = ['olivares', 'olivares.local', '192.168.77.80']
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      public_url: '',
      saved_public_url: '',
      ca_replaceable: true,
      ca_uncovered: ['192.168.77.81'],
      port: 8443,
    })
    renderIntel(<ServerAddressSettings />)
    expect(
      await screen.findByText(
        "This server's address changed to 192.168.77.81. It is still reachable at https://olivares.local:8443. To reach it by its new address, renew this server's authority and install it again on each device.",
      ),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /replace the authority/i }),
    ).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /trust/i })).toHaveAttribute(
      'href',
      '/trust',
    )
  })

  it('says the server did not restart when the engine could not ask for it', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      ca_replaceable: true,
    })
    vi.spyOn(serverAddressApi, 'replaceAuthority').mockResolvedValue({
      restarting: false,
    })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await user.click(
      await screen.findByRole('button', { name: /replace the authority/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /replace the authority/i }),
    )
    await waitFor(() => expect(toasts.success).toHaveBeenCalled())
    const said = toasts.success.mock.calls.map((call) => String(call[0]))
    expect(said.join(' ')).toMatch(
      /restart the server to start it with a new one/i,
    )
    expect(said.join(' ')).not.toMatch(/is restarting with a new authority/i)
  })

  it('says the server is restarting when the engine asked for the restart', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      ca_replaceable: true,
    })
    vi.spyOn(serverAddressApi, 'replaceAuthority').mockResolvedValue({
      restarting: true,
    })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await user.click(
      await screen.findByRole('button', { name: /replace the authority/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /replace the authority/i }),
    )
    await waitFor(() => expect(toasts.success).toHaveBeenCalled())
    expect(
      toasts.success.mock.calls.map((call) => String(call[0])).join(' '),
    ).toMatch(/is restarting with a new authority/i)
  })

  it('asks for the irreversible replacement with the danger tone', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      ca_replaceable: true,
    })
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await user.click(
      await screen.findByRole('button', { name: /replace the authority/i }),
    )
    const dialog = await screen.findByRole('dialog')
    const confirm = within(dialog).getByRole('button', {
      name: /replace the authority/i,
    })
    // The danger tone is the destructive button; the default one is the primary button.
    expect(confirm.className).toMatch(/bg-danger-solid/)
  })

  it('does not offer the replacement while the administrator step-up is off', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      admin_step_up: 'none',
      ca_replaceable: true,
    })
    const replace = vi.spyOn(serverAddressApi, 'replaceAuthority')
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    const button = await screen.findByRole('button', {
      name: /replace the authority/i,
    })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    expect(button).toHaveAccessibleDescription(
      /second factor for administrators/i,
    )
    await user.click(button)
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(replace).not.toHaveBeenCalled()
  })

  it('tells the administrator that the server replaced its own authority after an address change', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      ca_rotated_at: '2026-11-10T08:00:00Z',
    })
    renderIntel(<ServerAddressSettings />)
    const notice = await screen.findByText(
      /replaced its certificate authority on/i,
    )
    expect(notice).toHaveAttribute('role', 'status')
    expect(notice).toHaveTextContent(/because its address changed/i)
  })

  it('says nothing about a replaced authority when the engine has not replaced one', async () => {
    renderIntel(<ServerAddressSettings />)
    await screen.findByLabelText('Server address')
    expect(screen.queryByText(/replaced its certificate authority/i)).toBeNull()
  })

  it('does not say the certificate is reissued when the company certificate is served', async () => {
    info.ownCa = false
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await typeAddress(user, 'https://ai.example.lan:8443')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog).not.toHaveTextContent(/certificate is reissued/i)
    expect(dialog).toHaveTextContent(/passkeys made for the old address/i)
  })

  it.each([
    [400, 'bad_request', /https:\/\/ai\.example\.lan:8443/],
    [409, 'address_set_by_deployment', /--public-url/],
    [409, 'exposure_requires_step_up', /extra check/i],
    [409, 'address_strands_passkeys', /authenticator code/i],
  ])(
    'answers %s %s in the field, in a sentence that names the fix',
    async (status, code, fix) => {
      vi.spyOn(serverAddressApi, 'save').mockRejectedValue(
        new ApiError(status, code, 'raw engine text'),
      )
      const user = userEvent.setup()
      renderIntel(<ServerAddressSettings />)
      await typeAddress(user, 'ai.example.lan')
      await user.click(
        screen.getByRole('button', { name: /save and restart/i }),
      )
      const confirm = await screen.findByRole('dialog')
      await user.click(
        within(confirm).getByRole('button', { name: /save and restart/i }),
      )
      const alert = await screen.findByRole('alert')
      expect(alert).toHaveTextContent(fix)
      expect(alert).not.toHaveTextContent('raw engine text')
    },
  )

  it('does not tell the person to restart when the saved address is the running one', async () => {
    vi.spyOn(serverAddressApi, 'save').mockResolvedValue(base)
    const user = userEvent.setup()
    renderIntel(<ServerAddressSettings />)
    await typeAddress(user, 'https://10.0.0.5:8443/')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /save and restart/i }),
    )
    await waitFor(() => expect(toasts.success).toHaveBeenCalled())
    expect(toasts.success.mock.calls[0][0]).toBe('Saved.')
    expect(screen.queryByText(/restart the server to use it/i)).toBeNull()
  })
})
