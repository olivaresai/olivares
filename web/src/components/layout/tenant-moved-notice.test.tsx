// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A write the client refuses because the person switched tenant is never silent: a notice says
// which organization the action was for, which one the person is in now, and that nothing was
// sent, in the person's language.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Toaster } from '@/components/ui/toaster'
import { http } from '@/lib/api/client'
import { TenantMovedError } from '@/lib/auth/asked-in'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { useTenantStore } from '@/stores/tenant'
import { createTestQueryClient } from '@/test/intel'
import { withEveryLanguage } from '@/test/languages'
import { tenantSession } from '@/test/tenant-session'

const auth = vi.hoisted(() => ({
  grants: [
    { tenant: 'tenant-A', tenant_name: 'Acme Legal' },
    { tenant: 'tenant-B', tenant_name: 'Acme Finance' },
  ],
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

import { TenantMovedNotice } from './tenant-moved-notice'

withEveryLanguage()
const session = tenantSession()

function mount() {
  render(
    <QueryClientProvider client={createTestQueryClient()}>
      <TenantMovedNotice />
      <Toaster />
    </QueryClientProvider>,
  )
}

/** A write asked in tenant-A, sent after the person switched to tenant-B: refused. */
async function refusedWrite() {
  act(() => useTenantStore.getState().setActiveTenant('tenant-B'))
  await act(async () => {
    await expect(
      http.post('/v1/m/probe', {}, { askedIn: 'tenant-A' }),
    ).rejects.toBeInstanceOf(TenantMovedError)
  })
}

const GRANTS = auth.grants

afterEach(async () => {
  auth.grants = GRANTS
  await i18n.changeLanguage('en')
})

describe('a write refused after a switch of tenant', () => {
  it('says which organization it was for, which one the person is in, and that nothing was sent', async () => {
    mount()
    await refusedWrite()
    expect(
      await screen.findByText(
        'This action was for Acme Legal; you switched to Acme Finance; nothing was sent.',
      ),
    ).toBeVisible()
    expect(session.writes()).toEqual([])
  })

  it('says it in the person’s language', async () => {
    await i18n.changeLanguage('es')
    mount()
    await refusedWrite()
    expect(
      await screen.findByText(
        'Esta acci\u00f3n era para Acme Legal; has cambiado a Acme Finance; no se ha enviado nada.',
      ),
    ).toBeVisible()
  })

  it('names an organization by its short id when the person cannot read its name, and the absence of one', async () => {
    auth.grants = []
    mount()
    act(() => useTenantStore.getState().setActiveTenant(null))
    await act(async () => {
      await expect(
        http.post(
          '/v1/m/probe',
          {},
          { askedIn: '01a0b374-0d00-73a7-87e9-5641fc6c855b' },
        ),
      ).rejects.toBeInstanceOf(TenantMovedError)
    })
    expect(
      await screen.findByText(
        'This action was for 01a0b374…; you switched to no organization; nothing was sent.',
      ),
    ).toBeVisible()
  })

  it.each([...LANGUAGE_CODES])(
    'has the notice in %s, naming both organizations',
    (lng) => {
      const t = i18n.getFixedT(lng)
      const said = t('errors:tenantMoved', { asked: '«A»', current: '«B»' })
      expect(said).toContain('«A»')
      expect(said).toContain('«B»')
      expect(said).not.toBe('tenantMoved')
      expect(t('errors:tenantMovedNone')).not.toBe('tenantMovedNone')
      if (lng !== 'en')
        expect(said).not.toBe(
          i18n.getFixedT('en')('errors:tenantMoved', {
            asked: '«A»',
            current: '«B»',
          }),
        )
    },
  )
})
