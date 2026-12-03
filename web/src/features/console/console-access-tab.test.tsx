// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, expect, it, vi } from 'vitest'
import { renderIntel, screen, within } from '@/test/intel'
import { exposureApi } from '@/features/settings/console-exposure'
import { invitationPolicyApi } from '@/features/settings/invitation-policy'
import { ConsoleAccessTab } from './console-access-tab'

let systemAdmin = true
// The signed-in person, through the real auth context: a system administrator unless a case
// says otherwise.
const auth = () => ({
  activeTenant: 't1',
  principal: { actor: 'user:admin' } as never,
  isSuperadmin: systemAdmin,
  can: (permission: string) => permission !== 'system:admin' || systemAdmin,
})
afterEach(() => {
  vi.restoreAllMocks()
  systemAdmin = true
})

function stubBoth() {
  vi.spyOn(exposureApi, 'get').mockResolvedValue({
    listen: '0.0.0.0:8443',
    grpc_listen: '127.0.0.1:9090',
    public_url: 'https://console.example.test',
    saved_public_url: 'https://console.example.test',
    tls: true,
    admin_step_up: 'none',
    external_reachability: 'not verified',
    addresses: [],
    managed_public: false,
  })
  vi.spyOn(invitationPolicyApi, 'get').mockResolvedValue({ ttl_days: 7 })
}

// The console access groups (CONCEPT.md §4.15, Administration `/console`: «Who reaches the console and from
// where», boxed groups console access, exposure, invitations policy): the page's first view
// holds the console's address and exposure, then the invitations policy, each a titled boxed
// group, in that order.
it('draws console access, then the invitations policy, as two titled boxed groups', async () => {
  stubBoth()
  renderIntel(<ConsoleAccessTab />, { auth: auth() })
  const access = await screen.findByRole('region', { name: 'Console access' })
  const invitations = await screen.findByRole('region', { name: 'Invitations' })
  expect(
    within(access).getByText('https://console.example.test'),
  ).toBeInTheDocument()
  expect(
    within(invitations).getByLabelText('Days an invitation stays valid'),
  ).toHaveValue(7)
  expect(
    access.compareDocumentPosition(invitations) &
      Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy()
})

it('draws nothing, and reads nothing, for anyone but a system administrator', () => {
  systemAdmin = false
  stubBoth()
  const { container } = renderIntel(<ConsoleAccessTab />, { auth: auth() })
  expect(container).toBeEmptyDOMElement()
  expect(exposureApi.get).not.toHaveBeenCalled()
  expect(invitationPolicyApi.get).not.toHaveBeenCalled()
})
