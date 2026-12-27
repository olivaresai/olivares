// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { serverInfo } = vi.hoisted(() => ({
  // What server-info says; no answer yet means everything above Community stays closed.
  serverInfo: { current: { isSuccess: false } as Record<string, unknown> },
}))

vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => serverInfo.current,
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ can: (permission: string) => permission !== 'not:held' }),
}))
const { stored } = vi.hoisted(() => ({
  // What a paid build's panels still hold, and what the page asked about.
  stored: { ids: [] as string[], asked: [] as (readonly string[])[] },
}))
vi.mock('./extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      useStoredPanels: (closed: readonly string[]) => {
        stored.asked.push(closed)
        return stored.ids
      },
    },
  }
})

import { useOfferedPanels, type PanelExtension } from './panels'

const Component = () => null
// A tab or card a paid build adds, placed like a page (FeatureView.minEdition).
const panels: readonly PanelExtension[] = [
  { id: 'everywhere', Component },
  { id: 'cockpit-fleet', minEdition: 'engineer', Component },
  { id: 'break-glass', minEdition: 'business', Component },
  { id: 'organizations', minEdition: 'enterprise', Component },
  { id: 'not-held', permission: 'not:held', Component },
]

function offeredUnder(licensed_edition?: string, edition = 'business') {
  serverInfo.current = {
    isSuccess: true,
    data: { edition, licensed_edition },
  }
  return renderHook(() => useOfferedPanels(panels)).result.current.map(
    (p) => p.id,
  )
}

beforeEach(() => {
  serverInfo.current = { isSuccess: false }
  stored.ids = []
  stored.asked = []
})

describe('the panels a page offers, by the edition the licence holds', () => {
  it('skips a panel placed above an Engineer licence, as a page is', () => {
    expect(offeredUnder('engineer')).toEqual(['everywhere', 'cockpit-fleet'])
  })

  it('offers what a Business licence holds, and keeps Enterprise to Enterprise', () => {
    expect(offeredUnder('business')).toEqual([
      'everywhere',
      'cockpit-fleet',
      'break-glass',
    ])
    expect(offeredUnder('enterprise')).toEqual([
      'everywhere',
      'cockpit-fleet',
      'break-glass',
      'organizations',
    ])
  })

  it('offers no placed panel on a Community build, whatever licence it shows', () => {
    expect(offeredUnder('business', 'community')).toEqual(['everywhere'])
  })

  it('offers only what Community holds until server-info answers: a pending licence is closed', () => {
    expect(
      renderHook(() => useOfferedPanels(panels)).result.current.map(
        (p) => p.id,
      ),
    ).toEqual(['everywhere'])
  })

  it('still asks the permission of every panel', () => {
    expect(offeredUnder('enterprise')).not.toContain('not-held')
  })
})

describe('a panel below its edition that still holds something stored', () => {
  it('is offered where it stands, and the others stay closed', () => {
    stored.ids = ['break-glass']
    expect(offeredUnder('engineer')).toEqual([
      'everywhere',
      'cockpit-fleet',
      'break-glass',
    ])
    expect(offeredUnder('community')).toEqual(['everywhere', 'break-glass'])
  })

  it('is asked only about the closed panels the person may read', () => {
    offeredUnder('engineer')
    expect(stored.asked).toEqual([['break-glass', 'organizations']])
  })

  it('is asked about nothing where the license holds every panel', () => {
    offeredUnder('enterprise')
    expect(stored.asked).toEqual([[]])
  })
})

it('opens a panel that reads below its edition with the page that holds it', () => {
  const incidents: readonly PanelExtension[] = [
    { id: 'incidents', minEdition: 'business', readsBelow: true, Component },
  ]
  const offered = (info: Record<string, unknown>) => {
    serverInfo.current = info
    return renderHook(() => useOfferedPanels(incidents)).result.current.length
  }
  expect(offered({ isSuccess: false })).toBe(0)
  expect(
    offered({
      isSuccess: true,
      data: { edition: 'business', licensed_edition: 'engineer' },
    }),
  ).toBe(1)
})
