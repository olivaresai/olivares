// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, it, vi } from 'vitest'
import { renderIntel, screen } from '@/test/intel'
import { ConsoleExposure, exposureApi } from './console-exposure'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    principal: { actor: 'admin' },
    isSuperadmin: true,
    can: () => true,
  }),
}))

it('reports the server listeners and policy without claiming external reachability', async () => {
  vi.spyOn(exposureApi, 'get').mockResolvedValue({
    listen: '0.0.0.0:8443',
    grpc_listen: '127.0.0.1:9090',
    public_url: 'https://running.example.test',
    saved_public_url: 'https://console.example.test',
    tls: true,
    admin_step_up: 'none',
    external_reachability: 'not verified',
    addresses: ['https://100.64.0.2:8443'],
    managed_public: false,
  })
  renderIntel(<ConsoleExposure />)
  expect(await screen.findByText('0.0.0.0:8443')).toBeInTheDocument()
  expect(screen.getByText('https://running.example.test')).toBeInTheDocument()
  expect(screen.getByText('127.0.0.1:9090')).toBeInTheDocument()
  expect(screen.getByText('https://100.64.0.2:8443')).toBeInTheDocument()
  expect(
    screen.getByText('External reachability is not verified.'),
  ).toBeInTheDocument()
  // The form that guard warned about moved to Server address, which carries its own.
  expect(
    screen.queryByText(/Enable an authenticator code or passkey/),
  ).toBeNull()
})

it('sends the address change to Server address, where saving restarts the server', async () => {
  vi.spyOn(exposureApi, 'get').mockResolvedValue({
    listen: '0.0.0.0:8443',
    grpc_listen: '',
    public_url: '',
    saved_public_url: '',
    tls: true,
    admin_step_up: 'totp',
    external_reachability: 'not verified',
    addresses: [],
    managed_public: false,
  })
  renderIntel(<ConsoleExposure />)
  const link = await screen.findByRole('link', {
    name: 'Change the address in Server address',
  })
  expect(link).toHaveAttribute('href', '/settings?section=serverAddress')
  expect(screen.queryByRole('textbox')).toBeNull()
})

it('places console access as boxed rows', async () => {
  vi.spyOn(exposureApi, 'get').mockResolvedValue({
    listen: '0.0.0.0:8443',
    grpc_listen: '127.0.0.1:9090',
    public_url: 'https://running.example.test',
    saved_public_url: 'https://console.example.test',
    tls: true,
    admin_step_up: 'totp',
    external_reachability: 'not verified',
    addresses: ['https://100.64.0.2:8443'],
    managed_public: false,
  })
  renderIntel(<ConsoleExposure />)
  const row = (text: string) =>
    screen.getByText(text).closest('[data-slot="boxed-list-row"]')
  expect(await screen.findByText('0.0.0.0:8443')).toBeInTheDocument()
  expect(row('0.0.0.0:8443')).toHaveTextContent('HTTPS / HTTP listener')
  expect(row('127.0.0.1:9090')).toHaveTextContent('gRPC listener')
  expect(row('TLS enabled')).toHaveTextContent('Transport')
  expect(row('https://100.64.0.2:8443')).toHaveTextContent('Local addresses')
})
