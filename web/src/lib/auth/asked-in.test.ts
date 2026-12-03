// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A write asked in one tenant goes there, or is refused once the session has left it:
// never sent to the tenant switched to.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { http } from '@/lib/api/client'
import { useTenantStore } from '@/stores/tenant'
import { tenantSession } from '@/test/tenant-session'
import { askedIn, assertStillIn, TenantMovedError } from './asked-in'

const { sent } = tenantSession()

afterEach(() => useTenantStore.getState().clear())

describe('askedIn', () => {
  it('sends the write to the tenant it was asked in while the session is still there', async () => {
    useTenantStore.getState().setActiveTenant('tenant-A')
    await http.post('/v1/m/probe', {}, askedIn('tenant-A'))
    expect(sent.map((r) => [r.method, r.tenant])).toEqual([
      ['POST', 'tenant-A'],
    ])
  })

  it('refuses, and sends nothing, once the session has switched tenant', () => {
    useTenantStore.getState().setActiveTenant('tenant-B')
    expect(() => askedIn('tenant-A')).toThrow(TenantMovedError)
    expect(sent).toEqual([])
  })

  it('refuses at dispatch a switch that happened after the write was prepared', async () => {
    useTenantStore.getState().setActiveTenant('tenant-A')
    const request = askedIn('tenant-A')
    useTenantStore.getState().setActiveTenant('tenant-B')
    await expect(http.post('/v1/m/probe', {}, request)).rejects.toBeInstanceOf(
      TenantMovedError,
    )
    expect(sent).toEqual([])
  })

  it('keeps the authority it is given: its signal and its own guard, checked first', () => {
    useTenantStore.getState().setActiveTenant('tenant-A')
    const signal = new AbortController().signal
    const own = vi.fn()
    const request = askedIn('tenant-A', { signal, dispatchGuard: own })
    expect(request.signal).toBe(signal)
    expect(request.tenant).toBe('tenant-A')
    expect(own).toHaveBeenCalledTimes(1)
    own.mockImplementation(() => {
      throw new DOMException('retired', 'AbortError')
    })
    expect(() => request.dispatchGuard()).toThrow('retired')
  })

  it('is an abort, so the console treats it as a request that never left', () => {
    useTenantStore.getState().setActiveTenant('tenant-B')
    let caught: unknown
    try {
      assertStillIn('tenant-A')
    } catch (err) {
      caught = err
    }
    expect(caught).toBeInstanceOf(DOMException)
    expect((caught as DOMException).name).toBe('AbortError')
  })
})
