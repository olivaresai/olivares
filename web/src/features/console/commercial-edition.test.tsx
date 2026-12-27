// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHETHER A VIEW OPENS AT THE EDITION HELD HERE, decided once: editionCovers copies the
// engine's license.EditionCovers (core/license/envelope.go), and useOpensAtEdition reads the
// licensed edition server-info names, never a guess, in three states: not answered (paid views closed), a known value (editionCovers), a missing or unknown one (nothing above Community).
import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { PaidEdition } from '@/components/ui/edition-note'

const server = vi.hoisted(() => ({
  answer: { isSuccess: false, data: undefined } as {
    isSuccess: boolean
    isError?: boolean
    isRefetchError?: boolean
    data?: Record<string, unknown>
  },
}))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => server.answer,
}))

import {
  editionCovers,
  useHeldEdition,
  useLicensedCapability,
  useListedAtEdition,
  useOpensAtEdition,
  usePlacedCapability,
  useStoredOnlyView,
} from './commercial-edition'

const answered = (data: Record<string, unknown>) => {
  server.answer = { isSuccess: true, data }
}

const opens = (view: { minEdition?: PaidEdition }) =>
  renderHook(() => useOpensAtEdition()).result.current(view)

describe('editionCovers', () => {
  it('orders the editions as the engine does', () => {
    expect(editionCovers('enterprise', 'business')).toBe(true)
    expect(editionCovers('business', 'business')).toBe(true)
    expect(editionCovers('business', 'enterprise')).toBe(false)
    expect(editionCovers('engineer', 'engineer')).toBe(true)
    expect(editionCovers('engineer', 'business')).toBe(false)
    expect(editionCovers('community', 'engineer')).toBe(false)
  })

  it('an absent minimum is held by every edition, even an unknown one', () => {
    expect(editionCovers('community')).toBe(true)
    expect(editionCovers(null)).toBe(true)
    expect(editionCovers('platinum', undefined)).toBe(true)
  })

  it('an unknown or absent licensed value holds nothing above Community', () => {
    for (const licensed of ['platinum', '', null, undefined])
      expect(editionCovers(licensed, 'engineer')).toBe(false)
  })
})

describe('useOpensAtEdition', () => {
  beforeEach(() => {
    server.answer = { isSuccess: false, data: undefined }
  })

  it('keeps paid views and unresolved route placement closed until an answer', () => {
    const { result, rerender } = renderHook(() => ({
      opens: useOpensAtEdition(),
      status: useHeldEdition().status,
      placed: usePlacedCapability('identity-binding'),
    }))
    const view = {
      minEdition: 'engineer',
      readsBelow: true,
      listedBelow: true,
    } as const
    expect(result.current.status).toBe('pending')
    expect(result.current.opens({})).toBe(true)
    expect(result.current.opens(view)).toBe(false)
    expect(result.current.placed.held).toBe(false)
    server.answer = { isSuccess: false, isError: true }
    rerender()
    expect(result.current.status).toBe('failed')
    expect(result.current.opens(view)).toBe(false)
    server.answer = {
      isSuccess: false,
      isError: true,
      isRefetchError: true,
      data: { edition: 'enterprise', licensed_edition: 'business' },
    }
    rerender()
    expect(result.current.opens(view)).toBe(false)
    expect(result.current.placed.held).toBe(false)
    answered({ edition: 'enterprise', licensed_edition: 'engineer' })
    rerender()
    expect(result.current.status).toBe('resolved')
    expect(result.current.opens(view)).toBe(true)
    expect(result.current.opens({ minEdition: 'business' })).toBe(false)
  })

  it('applies stored-read rules only after resolution in the carrying build', () => {
    const view = { minEdition: 'business', readsBelow: true } as const
    const { result, rerender } = renderHook(() => useOpensAtEdition())
    expect(result.current(view)).toBe(false)
    answered({ edition: 'community', licensed_edition: 'business' })
    rerender()
    expect(result.current(view)).toBe(false)
    expect(result.current({ ...view, listedBelow: true })).toBe(true)
    answered({ edition: 'enterprise', licensed_edition: 'community' })
    rerender()
    expect(result.current(view, true)).toBe(true)
    expect(result.current(view, false)).toBe(false)
    expect(result.current({ minEdition: 'business' })).toBe(false)
    server.answer = {
      isSuccess: false,
      isError: true,
      data: server.answer.data,
    }
    rerender()
    expect(result.current(view, true)).toBe(false)
  })

  // The page that opens under a lapsed licence opens for what it stored, never for the rest.
  it('says which views open only for what they stored', () => {
    const view = { minEdition: 'engineer', readsBelow: true } as const
    const { result, rerender } = renderHook(() => useStoredOnlyView())
    expect(result.current(view)).toBe(false)
    answered({ edition: 'enterprise', licensed_edition: 'community' })
    rerender()
    expect(result.current(view)).toBe(true)
    expect(result.current({ ...view, listedBelow: true })).toBe(false)
    expect(result.current({ minEdition: 'engineer' })).toBe(false)
    expect(result.current({})).toBe(false)
    answered({ edition: 'enterprise', licensed_edition: 'engineer' })
    rerender()
    expect(result.current(view)).toBe(false)
    expect(result.current({ ...view, minEdition: 'business' })).toBe(true)
  })

  it('a failed Community refetch stays closed above Community', () => {
    server.answer = {
      isSuccess: false,
      isRefetchError: true,
      data: { edition: 'community', license: { status: 'none' } },
    }
    expect(opens({ minEdition: 'engineer' })).toBe(false)
  })

  it('a view with no minimum opens in every edition', () => {
    answered({ edition: 'community', license: { status: 'none' } })
    expect(opens({})).toBe(true)
  })

  it('a Community build holds nothing above Community, whatever license it shows', () => {
    answered({
      edition: 'community',
      licensed_edition: 'business',
      license: { status: 'valid' },
    })
    expect(opens({ minEdition: 'engineer' })).toBe(false)
  })

  it('a Business build opens what its licensed edition holds, and no more', () => {
    answered({
      edition: 'enterprise',
      licensed_edition: 'engineer',
      license: { status: 'valid' },
    })
    expect(opens({ minEdition: 'engineer' })).toBe(true)
    expect(opens({ minEdition: 'business' })).toBe(false)
  })

  // On main a missing value is a product this build does not know
  // (core/api/handlers_core.go), which the engine holds to Community: never guessed from
  // the support profile, however valid the license looks.
  it('a missing licensed value opens nothing above Community', () => {
    answered({
      edition: 'enterprise',
      license: { status: 'valid', support_profile: 'enterprise' },
    })
    expect(opens({ minEdition: 'engineer' })).toBe(false)
    expect(opens({})).toBe(true)
  })

  it('an unknown licensed value opens nothing above Community', () => {
    answered({
      edition: 'enterprise',
      licensed_edition: 'platinum',
      license: { status: 'valid' },
    })
    expect(opens({ minEdition: 'engineer' })).toBe(false)
    expect(opens({})).toBe(true)
  })
})

// WHAT NAVIGATION LISTS is narrower than what opens: a view that reads below its edition
// opens at its address (its stored data stays readable) and is no entry of the navigation,
// except the one open read of every edition.
describe('useListedAtEdition', () => {
  const listed = (view: {
    minEdition?: PaidEdition
    readsBelow?: boolean
    listedBelow?: boolean
  }) => renderHook(() => useListedAtEdition()).result.current(view)

  beforeEach(() => {
    server.answer = { isSuccess: false, data: undefined }
  })

  it('lists only views without a paid minimum while server-info is pending', () => {
    expect(listed({})).toBe(true)
    expect(
      listed({ minEdition: 'enterprise', readsBelow: true, listedBelow: true }),
    ).toBe(false)
  })

  it('lists no view placed above the edition held, reading below it or not', () => {
    answered({ edition: 'community', license: { status: 'none' } })
    expect(listed({})).toBe(true)
    expect(listed({ minEdition: 'engineer' })).toBe(false)
    expect(listed({ minEdition: 'engineer', readsBelow: true })).toBe(false)
    expect(opens({ minEdition: 'engineer' })).toBe(false)
  })

  it('lists the open read of every edition, at every edition', () => {
    answered({ edition: 'community', license: { status: 'none' } })
    expect(
      listed({ minEdition: 'engineer', readsBelow: true, listedBelow: true }),
    ).toBe(true)
  })

  it('lists what the licensed edition holds, and no more', () => {
    answered({
      edition: 'enterprise',
      licensed_edition: 'engineer',
      license: { status: 'valid' },
    })
    expect(listed({ minEdition: 'engineer', readsBelow: true })).toBe(true)
    expect(listed({ minEdition: 'business', readsBelow: true })).toBe(false)
  })
})

describe('useLicensedCapability', () => {
  // The license status a licensed build reports is the engine's, as it gives it: a build with
  // no license installed, or an invalid one, also names `licensed_edition: community`, so the
  // edition alone cannot tell them from a lapsed license (core/api licenseStatus).
  it.each(['none', 'invalid', 'expired', 'revoked', 'valid', 'grace'])(
    'gives a licensed build its license status %s',
    (status) => {
      answered({
        edition: 'business',
        licensed_edition: ['valid', 'grace'].includes(status)
          ? 'business'
          : 'community',
        license: { status },
      })
      const { licenseStatus, canAuthor } = renderHook(() =>
        useLicensedCapability('engineer'),
      ).result.current
      expect(licenseStatus).toBe(status)
      expect(canAuthor).toBe(['valid', 'grace'].includes(status))
    },
  )

  it('gives no license status to a Community build, nor before the engine answers', () => {
    answered({ edition: 'community', license: { status: 'none' } })
    expect(
      renderHook(() => useLicensedCapability('engineer')).result.current
        .licenseStatus,
    ).toBeUndefined()
    server.answer = { isSuccess: false, data: undefined }
    expect(
      renderHook(() => useLicensedCapability('engineer')).result.current
        .licenseStatus,
    ).toBeUndefined()
  })
})
