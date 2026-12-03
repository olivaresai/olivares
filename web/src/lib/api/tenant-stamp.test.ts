// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The client stamps every tenant-scoped write with the tenant it was asked in and refuses it once
// the session has left that tenant, whatever the code that asked for it. The
// mutations here name no tenant, as the ~170 the census still records do.
import { MutationObserver, onlineManager } from '@tanstack/react-query'
import { afterEach, describe, expect, it } from 'vitest'
import { configureApiClient, http } from '@/lib/api/client'
import { useTenantStore } from '@/stores/tenant'
import { jsonResponse, tenantSession } from '@/test/tenant-session'
import { createQueryClient } from './query'
import { TenantMovedError } from '@/lib/auth/asked-in'

const session = tenantSession()
const switchTo = (tenant: string) =>
  useTenantStore.getState().setActiveTenant(tenant)

const clients: ReturnType<typeof createQueryClient>[] = []

/** A mutation as a console view declares one: its write names no tenant. The client is mounted,
 * as QueryClientProvider mounts it, so a mutation paused offline resumes when back online. */
function observe(mutationFn: (body: string) => Promise<unknown>) {
  const client = createQueryClient()
  client.mount()
  clients.push(client)
  return new MutationObserver(client, { mutationFn })
}

afterEach(() => {
  onlineManager.setOnline(true)
  for (const client of clients.splice(0)) client.unmount()
})

describe('a write asked in one tenant', () => {
  it('goes to that tenant while the session is there', async () => {
    const save = observe((body) => http.post('/v1/m/probe', { body }))
    await save.mutate('x')
    expect(session.writes()).toEqual([
      { method: 'POST', url: '/v1/m/probe', tenant: 'tenant-A' },
    ])
  })

  it('is refused, never sent, when it was waiting offline and the person switched tenant', async () => {
    const save = observe((body) => http.post('/v1/m/probe', { body }))
    onlineManager.setOnline(false)
    const done = save.mutate('x').catch((err: unknown) => err)
    await Promise.resolve()
    expect(session.writes()).toEqual([])
    switchTo('tenant-B')
    onlineManager.setOnline(true)
    expect(await done).toBeInstanceOf(TenantMovedError)
    expect(session.writes()).toEqual([])
  })

  it('is refused when the person switched tenant while the mutation waited inside', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    const save = observe(async (body) => {
      await gate
      return http.post('/v1/m/probe', { body })
    })
    const done = save.mutate('x').catch((err: unknown) => err)
    await Promise.resolve()
    switchTo('tenant-B')
    release()
    expect(await done).toBeInstanceOf(TenantMovedError)
    expect(session.writes()).toEqual([])
  })

  it('is refused when the person switched tenant while its credential was renewed', async () => {
    let first = true
    session.answer((req) => {
      if (req.url !== '/v1/m/probe' || !first) return undefined
      first = false
      return jsonResponse({ error: { code: 'unauthenticated' } }, 401)
    })
    configureApiClient({
      refreshSession: async () => {
        switchTo('tenant-B')
        return true
      },
    })
    const save = observe((body) => http.post('/v1/m/probe', { body }))
    expect(await save.mutate('x').catch((err: unknown) => err)).toBeInstanceOf(
      TenantMovedError,
    )
    // The first send went to A and was answered 401; the replay is not sent to B.
    expect(session.writes()).toEqual([
      { method: 'POST', url: '/v1/m/probe', tenant: 'tenant-A' },
    ])
  })

  it('leaves reads, and the session’s own routes, to go on after the switch', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    const stale = observe(async () => {
      await gate
    })
    void stale.mutate('x')
    await Promise.resolve()
    switchTo('tenant-B')
    await http.get('/v1/m/probe')
    await http.post('/v1/auth/logout')
    expect(session.sent).toEqual([
      { method: 'GET', url: '/v1/m/probe', tenant: 'tenant-B' },
      { method: 'POST', url: '/v1/auth/logout', tenant: 'tenant-B' },
    ])
    release()
  })
})

// The client sends the tenant a write names. A write that names tenant-A and enters
// the client after the session moved to tenant-B is refused, not sent to A behind the person's
// back: the header, the stamp and the session must be the same tenant.
describe('a write that names its tenant', () => {
  it('is refused once the session has moved to another tenant, never sent to the one it names', async () => {
    switchTo('tenant-B')
    await expect(
      http.post('/v1/m/probe', {}, { tenant: 'tenant-A' }),
    ).rejects.toBeInstanceOf(TenantMovedError)
    expect(session.writes()).toEqual([])
  })

  it('is refused the same way when it is an isolated write (no session effects)', async () => {
    switchTo('tenant-B')
    await expect(
      http.post(
        '/v1/m/probe',
        {},
        { tenant: 'tenant-A', sessionEffects: 'none' },
      ),
    ).rejects.toBeInstanceOf(TenantMovedError)
    expect(session.writes()).toEqual([])
  })

  it('goes out when it names the session’s own tenant', async () => {
    await http.post('/v1/m/probe', {}, { tenant: 'tenant-A' })
    expect(session.writes()).toEqual([
      { method: 'POST', url: '/v1/m/probe', tenant: 'tenant-A' },
    ])
  })

  it('goes to another tenant only when it says so, and only while the session stays put', async () => {
    // Declared and recorded (census): the person's saved choice of organization lives in one
    // fixed row of theirs, whichever organization the session is in.
    await http.post(
      '/v1/m/probe',
      {},
      { tenant: 'tenant-H', crossTenant: true },
    )
    session.switchDuringRenewal('tenant-B')
    await expect(
      http.post('/v1/m/probe', {}, { tenant: 'tenant-H', crossTenant: true }),
    ).rejects.toBeInstanceOf(TenantMovedError)
    expect(session.writes().map((r) => r.tenant)).toEqual([
      'tenant-H',
      'tenant-H',
    ])
  })
})

describe('after a switch of tenant', () => {
  it('a write asked in the new tenant goes there, once nothing of the old one is running', async () => {
    switchTo('tenant-B')
    const save = observe((body) => http.post('/v1/m/probe', { body }))
    await save.mutate('x')
    await http.post('/v1/m/other', {})
    expect(session.writes()).toEqual([
      { method: 'POST', url: '/v1/m/probe', tenant: 'tenant-B' },
      { method: 'POST', url: '/v1/m/other', tenant: 'tenant-B' },
    ])
  })

  it('a write that names the tenant it was asked in is told apart from the old one still running', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    void observe(async () => {
      await gate
    }).mutate('x')
    await Promise.resolve()
    switchTo('tenant-B')
    // Ambiguous: it names nothing, and a mutation asked in A is still running.
    await expect(http.post('/v1/m/unnamed', {})).rejects.toBeInstanceOf(
      TenantMovedError,
    )
    // Named: asked in B, sent to B.
    await http.post('/v1/m/named', {}, { askedIn: 'tenant-B' })
    // Started in B: its synchronous write carries B's stamp.
    await observe((body) => http.post('/v1/m/fresh', { body })).mutate('y')
    expect(session.writes()).toEqual([
      { method: 'POST', url: '/v1/m/named', tenant: 'tenant-B' },
      { method: 'POST', url: '/v1/m/fresh', tenant: 'tenant-B' },
    ])
    release()
  })
})
