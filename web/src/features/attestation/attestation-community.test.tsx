// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Security area, row 3: supply chain (/attestation) opens on Community. This renders the real
// route: the registry's attestation view, its gate and its own lazy page, which reads through
// the real api module and the real http client. Only fetch is stubbed, and it answers as the
// Community engine answers: server-info names the build "community" and lists the modules that
// are off, and GET /v1/m/observability/attestation returns the measured body of the running
// binary. That the exported Community build serves that read, from code the export carries, is
// cmd/olivares TestCommunityServesTheProofOfOriginWithoutTheObservabilityModule, run on the
// exported tree. The last case is the control: with the namespace off, the page is not drawn.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  cleanup,
  DEFAULT_AUTH,
  renderIntel,
  screen,
  waitFor,
} from '@/test/intel'
import { fakeRouter } from '@/test/fake-router'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    ...DEFAULT_AUTH,
    principal: { kind: 'user', user_id: 'u-1', superadmin: true, grants: [] },
    isSuperadmin: true,
    confinedWorkspace: null,
  }),
}))
vi.mock('@/lib/auth/capabilities', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/auth/capabilities')>()),
  useCapability: () => ({ access: 'unknown', permit: null, question: null }),
}))
vi.mock('@/features/navigation/authorization', async (importOriginal) => ({
  ...(await importOriginal<
    typeof import('@/features/navigation/authorization')
  >()),
  useRouteAccess: () => ({ kind: 'permitted', observed: null }),
}))
vi.mock('@/features/navigation/permitted-visit', () => ({
  PermittedVisit: () => null,
}))

import { RequirePermission } from '@/components/layout/require-permission'
import { FEATURE_VIEWS } from '@/features/registry'
import { useModulesStore, useSyncModulesNotEnabled } from '@/stores/modules'
import { binaryAttestationFixture, componentEvidenceFixture } from './fixtures'

const READ = '/v1/m/observability/attestation'
const COMPONENTS = '/v1/attestation/components'
const attestation = FEATURE_VIEWS.find((v) => v.id === 'attestation')!

// What the Community engine answers. `off` is server-info's modules_not_enabled.
const engine = { off: [] as string[], requests: [] as string[] }

function answer(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

// The route as the console mounts it, with the app's own server-info to modules sync.
function Route() {
  useSyncModulesNotEnabled()
  return (
    <RequirePermission view={attestation}>
      {attestation.element()}
    </RequirePermission>
  )
}

beforeEach(() => {
  engine.off = []
  engine.requests = []
  fakeRouter.reset()
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), 'http://engine.test').pathname
      engine.requests.push(path)
      if (path === '/v1/server-info')
        return answer({
          version: 'v-test',
          edition: 'community',
          setup_required: false,
          communication_ready: true,
          modules_not_enabled: engine.off,
        })
      if (path === READ) return answer(binaryAttestationFixture)
      if (path === COMPONENTS) return answer(componentEvidenceFixture)
      return answer({ error: { code: 'not_found', message: path } }, 404)
    }),
  )
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useModulesStore.getState().setOff([])
})

describe('supply chain opens on Community', () => {
  it('is the route /attestation, an open read of every edition', () => {
    expect(attestation.path).toBe('/attestation')
    expect(attestation.readsBelow).toBe(true)
    expect(attestation.listedBelow).toBe(true)
  })

  it('draws the page with the measured facts the engine sent, no Turn on and no edition line', async () => {
    renderIntel(<Route />)
    expect(
      (await screen.findAllByText(binaryAttestationFixture.binary.go_version))
        .length,
    ).toBeGreaterThan(0)
    expect(
      screen.getByText(binaryAttestationFixture.binary.vcs_stamp.reason),
    ).toBeVisible()
    expect(engine.requests).toContain('/v1/server-info')
    expect(engine.requests).toContain(READ)
    // Every component's evidence is read in every edition too, and nothing unverified is
    // counted.
    const table = await screen.findByRole('table', {
      name: 'Components of this installation',
    })
    expect(engine.requests).toContain(COMPONENTS)
    expect(table).toHaveTextContent('Claude Code')
    expect(table).toHaveTextContent('Not verifiable')
    expect(screen.queryByText(/Turn on/)).toBeNull()
    expect(screen.queryByText(/is part of Olivares AI/)).toBeNull()
  })

  // The control: the same route with the namespace off in server-info. The page and its
  // measured facts are not drawn, and the gate offers to turn the namespace on rather than
  // naming an edition (the proof of origin is in every edition).
  it('does not draw the page while server-info lists its namespace as off (the control)', async () => {
    engine.off = ['observability']
    const { container } = renderIntel(<Route />)
    await waitFor(() =>
      expect(
        container.querySelector('[data-slot="module-not-enabled"]'),
      ).not.toBeNull(),
    )
    expect(
      screen.queryByText(binaryAttestationFixture.binary.go_version),
    ).toBeNull()
    expect(screen.queryByText(/is part of Olivares AI/)).toBeNull()
  })
})
