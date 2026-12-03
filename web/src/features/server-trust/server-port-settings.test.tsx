// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Settings > Server address > Port: the administrator types a port, the console asks first,
// says why a refused port was refused (the server keeps its port), and after a save takes the
// browser to the new address.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent, waitFor, within } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import { serverAddressApi, type ServerAddress } from './server-address-settings'
import {
  ServerPortSettings,
  addressOnPort,
  followTo,
  serverPortApi,
} from './server-port-settings'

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
  public_url: '',
  saved_public_url: '',
  set_by_deployment: false,
  admin_step_up: 'none',
  restarting: false,
  ca_replaceable: false,
  port: 8443,
  saved_port: 0,
  default_port: 8443,
  port_set_by_deployment: false,
}

beforeEach(() => {
  toasts.success.mockClear()
  vi.spyOn(serverAddressApi, 'get').mockResolvedValue(base)
})
afterEach(() => vi.restoreAllMocks())

async function typePort(
  user: ReturnType<typeof userEvent.setup>,
  port: string,
) {
  const field = await screen.findByRole('textbox', { name: 'Port' })
  await user.clear(field)
  await user.type(field, port)
}

describe('ServerPortSettings', () => {
  it('shows the port served now and the default in the hint', async () => {
    renderIntel(<ServerPortSettings />)
    expect(await screen.findByText('8443')).toBeInTheDocument()
    expect(
      screen.getByText(/with no saved port the server listens on 8443/i),
    ).toBeInTheDocument()
  })

  it('refuses a number that is not a port before asking the server', async () => {
    const save = vi.spyOn(serverPortApi, 'save')
    const user = userEvent.setup()
    renderIntel(<ServerPortSettings />)
    await typePort(user, '70000')
    expect(await screen.findByText(/70000 is not a port/i)).toBeInTheDocument()
    const button = screen.getByRole('button', { name: /save and restart/i })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    await user.click(button)
    expect(save).not.toHaveBeenCalled()
  })

  it('asks first, then says why the server refused a port in use', async () => {
    vi.spyOn(serverPortApi, 'save').mockRejectedValue(
      new ApiError(409, 'port_in_use', 'Port 9000 is in use'),
    )
    const user = userEvent.setup()
    renderIntel(<ServerPortSettings />)
    await typePort(user, '9000')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByText(/the certificate stays as it is/i),
    ).toBeInTheDocument()
    expect(
      within(dialog).getByText(/olivares admin address --port 0/),
    ).toBeInTheDocument()
    await user.click(
      within(dialog).getByRole('button', { name: /save and restart/i }),
    )
    expect(
      await screen.findByText(/port 9000 is in use by another program/i),
    ).toBeInTheDocument()
    expect(screen.getByText(/the server keeps its port/i)).toBeInTheDocument()
  })

  it('says the deployment sets the port and offers no field', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      port: 9443,
      default_port: 9443,
      port_set_by_deployment: true,
    })
    renderIntel(<ServerPortSettings />)
    expect(await screen.findByText(/--listen/)).toBeInTheDocument()
    expect(
      screen.queryByRole('textbox', { name: 'Port' }),
    ).not.toBeInTheDocument()
  })

  it('says why a start serves the default port instead of the saved one', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      saved_port: 443,
      port_error: 'The requested port is reserved for the HTTPS redirect.',
    })
    renderIntel(<ServerPortSettings />)
    expect(await screen.findByRole('alert')).toHaveTextContent(
      /port 443 could not be used at this start, so the server listens on 8443/i,
    )
    expect(screen.getByRole('alert')).toHaveTextContent(
      'The requested port is reserved for the HTTPS redirect.',
    )
  })

  it('keeps the active address visible while the replacement is pending', async () => {
    vi.spyOn(serverAddressApi, 'get').mockResolvedValue({
      ...base,
      port: 9443,
      saved_port: 9556,
      port_apply_on_restart: true,
      port_pending: true,
    })
    renderIntel(<ServerPortSettings />)
    await waitFor(() =>
      expect(screen.getByRole('status')).toHaveTextContent(
        'Requested 9556, in force 9443 until restart.',
      ),
    )
    expect(
      screen.getByRole('button', { name: 'Request port' }),
    ).toBeInTheDocument()
  })

  it('after a save, says the new address and takes the browser there', async () => {
    vi.spyOn(serverPortApi, 'save').mockResolvedValue({
      ...base,
      saved_port: 9000,
      restarting: true,
    })
    // The server stops answering here: the restart began.
    const fetchMock = vi
      .fn()
      .mockRejectedValue(new TypeError('Failed to fetch'))
    vi.stubGlobal('fetch', fetchMock)
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const assign = vi.fn()
    vi.spyOn(window, 'location', 'get').mockReturnValue({
      ...window.location,
      origin: 'https://10.0.0.5:8443',
      pathname: '/settings/server-address',
      search: '',
      assign,
    })
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
    renderIntel(<ServerPortSettings />)
    await typePort(user, '9000')
    await user.click(screen.getByRole('button', { name: /save and restart/i }))
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: /save and restart/i }),
    )
    expect(await screen.findByRole('status')).toHaveTextContent(
      'https://10.0.0.5:9000',
    )
    await vi.advanceTimersByTimeAsync(5000)
    await waitFor(() =>
      expect(assign).toHaveBeenCalledWith(
        'https://10.0.0.5:9000/settings/server-address',
      ),
    )
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })
})

describe('addressOnPort', () => {
  const here = { origin: 'https://ai.example.lan:8443' } as Location
  it('is the saved address when there is one, which moved with the port', () => {
    expect(
      addressOnPort(
        {
          ...base,
          saved_public_url: 'https://ai.example.lan',
          saved_port: 443,
        },
        here,
      ),
    ).toBe('https://ai.example.lan')
  })
  it('is this address on the saved port, or on the default when none is saved', () => {
    expect(addressOnPort({ ...base, saved_port: 443 }, here)).toBe(
      'https://ai.example.lan',
    )
    expect(
      addressOnPort({ ...base, saved_port: 0, default_port: 8443 }, here),
    ).toBe('https://ai.example.lan:8443')
  })
})

describe('followTo', () => {
  it('waits while this address still answers, then opens the page at the new one', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response(null, { status: 200 }))
      .mockRejectedValue(new TypeError('Failed to fetch'))
    vi.stubGlobal('fetch', fetchMock)
    const go = vi.fn()
    const waits: number[] = []
    await followTo('https://h:9000', '/x', go, 5, (ms) => {
      waits.push(ms)
      return Promise.resolve()
    })
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(fetchMock).toHaveBeenCalledWith(
      '/healthz',
      expect.objectContaining({ cache: 'no-store' }),
    )
    expect(waits).toEqual([1000, 4000])
    expect(go).toHaveBeenCalledWith('https://h:9000/x')
    vi.unstubAllGlobals()
  })
})
