// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Whoami } from '@/lib/api/types'
import { FEATURE_VIEWS } from '@/features/registry'
import {
  createPersonalNavigationSession,
  decodeFavorites,
  favoriteStorageKey,
  MAX_FAVORITES,
  personalLink,
  type FavoritesCall,
  type FavoritesRemote,
} from './personal-navigation-store'

const principal = { kind: 'user', user_id: 'operator-a' } as Whoami
const key = favoriteStorageKey(
  'https://console.invalid',
  principal,
  'tenant-a',
)!
const home = personalLink('home')!
const settings = personalLink('settings')!
const session = () =>
  createPersonalNavigationSession({ key, current: () => true })
beforeEach(() => localStorage.clear())

describe('personal navigation storage boundary', () => {
  it('keeps unsaved favorites in memory without a browser copy', () => {
    const a = session()
    a.setFavorite(home, true)
    a.setFavorite(settings, true)
    expect(a.getSnapshot().favorites).toEqual([home, settings])
    expect(localStorage.getItem(key)).toBeNull()
    expect(session().getSnapshot().favorites).toEqual([])
    a.clearFavorites()
    expect(a.getSnapshot().favorites).toEqual([])
  })

  it('partitions origin, kind/user_id and tenant without deriving token identities', () => {
    expect(
      favoriteStorageKey('https://other.invalid', principal, 'tenant-a'),
    ).not.toBe(key)
    expect(
      favoriteStorageKey('https://console.invalid', principal, 'tenant-b'),
    ).not.toBe(key)
    expect(
      favoriteStorageKey(
        'https://console.invalid',
        { ...principal, user_id: 'operator-b' },
        'tenant-a',
      ),
    ).not.toBe(key)
    expect(
      favoriteStorageKey(
        'https://console.invalid',
        { ...principal, kind: 'token' },
        'tenant-a',
      ),
    ).toBeNull()
    expect(
      favoriteStorageKey(
        'https://console.invalid',
        { ...principal, user_id: '  ' },
        'tenant-a',
      ),
    ).toBeNull()
    expect(
      favoriteStorageKey(
        'https://console.invalid',
        { ...principal, display_name: 'Changed' },
        'tenant-a',
      ),
    ).toBe(key)
  })

  it('validates schema, reconstructs IDs and drops URLs, detail routes and extra data', () => {
    for (const raw of [
      '{',
      'null',
      '[]',
      '{"version":2,"favorites":[]}',
      '{"version":1,"favorites":"home"}',
    ])
      expect(decodeFavorites(raw)).toEqual([])
    expect(
      decodeFavorites(
        JSON.stringify({
          version: 1,
          favorites: [
            {
              ...home,
              url: '/console?secret=fixture',
              name: 'fixture payload',
            },
            home,
            { kind: 'feature', id: 'https://invalid.test' },
            { kind: 'feature', id: 'sessionViewer' },
            { kind: 'feature', id: 'settings' },
            { kind: 'utility', id: 'home' },
            null,
            settings,
          ],
        }),
      ),
    ).toEqual([home, settings])
  })

  it('allows the entire current set with no favorite quota', () => {
    const all = FEATURE_VIEWS.flatMap((v) => personalLink(v.id) ?? [])
    const a = session()
    all.forEach((link) => a.setFavorite(link, true))
    a.setFavorite(settings, true)
    expect(a.getSnapshot().favorites).toHaveLength(all.length + 1)
  })

  it('falls back to memory for missing identity and denied/full storage', () => {
    for (const key of [null, 'test']) {
      const a = createPersonalNavigationSession({
        key,
        current: () => true,
        storage: () => {
          throw new DOMException('fixture denied', 'SecurityError')
        },
      })
      a.setFavorite(home, true)
      expect(a.getSnapshot()).toEqual({ favorites: [home], temporary: true })
      a.setFavorite(home, false)
      expect(a.getSnapshot().favorites).toEqual([])
    }
    const a = createPersonalNavigationSession({
      key,
      current: () => true,
      storage: () =>
        ({
          getItem: () => null,
          setItem: () => {
            throw new DOMException('fixture full', 'QuotaExceededError')
          },
        }) as unknown as Storage,
    })
    a.setFavorite(settings, true)
    expect(a.getSnapshot()).toEqual({ favorites: [settings], temporary: true })
  })

  it('latches a departed identity and rejects late callbacks even after A→B→A', () => {
    let current = true
    const a = createPersonalNavigationSession({ key, current: () => current })
    a.setFavorite(home, true)
    current = false
    expect(a.live()).toBe(false)
    current = true
    a.setFavorite(settings, true)
    a.clearFavorites()
    expect(a.getSnapshot().favorites).toEqual([])
    expect(session().getSnapshot().favorites).toEqual([])
  })

  it('consumes only current-partition localStorage events and reads latest bytes', () => {
    const a = session()
    localStorage.setItem(key, JSON.stringify({ version: 1, favorites: [home] }))
    a.storageChanged(
      new StorageEvent('storage', { key: 'other', storageArea: localStorage }),
    )
    expect(a.getSnapshot().favorites).toEqual([])
    a.storageChanged(
      new StorageEvent('storage', { key, storageArea: sessionStorage }),
    )
    expect(a.getSnapshot().favorites).toEqual([])
    a.storageChanged(
      new StorageEvent('storage', {
        key,
        storageArea: localStorage,
        newValue: 'stale fixture',
      }),
    )
    expect(a.getSnapshot().favorites).toEqual([home])
    localStorage.clear()
    a.storageChanged(
      new StorageEvent('storage', { key: null, storageArea: localStorage }),
    )
    expect(a.getSnapshot().favorites).toEqual([])
  })
})

describe('favorites on the engine', () => {
  const settle = () => new Promise((resolve) => setTimeout(resolve, 0))
  const engine = (stored: { favorites: unknown[]; stored: boolean }) => {
    let release: () => void = () => {}
    const loaded = new Promise<void>((resolve) => (release = resolve))
    const remote = {
      load: vi.fn(async (_call: FavoritesCall) => {
        await loaded
        return stored
      }),
      save: vi.fn(async () => ({})),
    } satisfies FavoritesRemote
    return { remote, release }
  }

  it('shows the account copy over this browser copy, and removes the legacy browser copy', async () => {
    localStorage.setItem(key, JSON.stringify({ version: 1, favorites: [home] }))
    const { remote, release } = engine({ favorites: [settings], stored: true })
    const a = createPersonalNavigationSession({
      key,
      current: () => true,
      remote,
    })
    expect(a.getSnapshot().favorites).toEqual([home])
    release()
    await settle()
    expect(a.getSnapshot().favorites).toEqual([settings])
    expect(localStorage.getItem(key)).toBeNull()
    expect(remote.save).not.toHaveBeenCalled()
  })

  it('moves this browser copy to the account once, then saves every change', async () => {
    localStorage.setItem(key, JSON.stringify({ version: 1, favorites: [home] }))
    const { remote, release } = engine({ favorites: [], stored: false })
    const a = createPersonalNavigationSession({
      key,
      current: () => true,
      remote,
    })
    release()
    await settle()
    expect(remote.save).toHaveBeenLastCalledWith([home], expect.anything())
    a.setFavorite(settings, true)
    await settle()
    expect(remote.save).toHaveBeenLastCalledWith(
      [home, settings],
      expect.anything(),
    )
  })

  it('keeps a change made while the read was out, and stops when revoked', async () => {
    const { remote, release } = engine({ favorites: [settings], stored: true })
    const a = createPersonalNavigationSession({
      key,
      current: () => true,
      remote,
    })
    a.setFavorite(home, true)
    release()
    await settle()
    expect(a.getSnapshot().favorites).toEqual([home])
    expect(remote.save).toHaveBeenCalledWith([home], expect.anything())
    const call = remote.load.mock.calls[0]![0]
    a.revoke()
    expect(call.signal.aborted).toBe(true)
    expect(() => call.guard()).toThrow()
  })

  it('reports a failed save without persisting a browser-only change', async () => {
    const remote = {
      load: vi.fn(async () => ({ favorites: [], stored: true })),
      save: vi.fn(async () => {
        throw new Error('HTTP 503')
      }),
    } satisfies FavoritesRemote
    const onSaveError = vi.fn()
    const a = createPersonalNavigationSession({
      key,
      current: () => true,
      remote,
      onSaveError,
    })
    await settle()
    a.setFavorite(home, true)
    await settle()
    expect(onSaveError).toHaveBeenCalledOnce()
    expect(a.getSnapshot().favorites).toEqual([home])
    expect(localStorage.getItem(key)).toBeNull()
  })

  it('retains legacy favorites until the engine accepts the migration', async () => {
    const legacy = JSON.stringify({ version: 1, favorites: [home] })
    localStorage.setItem(key, legacy)
    const remote = {
      load: vi.fn(async () => ({ favorites: [], stored: false })),
      save: vi.fn(async () => {
        throw new Error('offline')
      }),
    }
    createPersonalNavigationSession({ key, current: () => true, remote })
    await settle()
    expect(localStorage.getItem(key)).toBe(legacy)
    const accepted = { load: remote.load, save: vi.fn(async () => ({})) }
    createPersonalNavigationSession({
      key,
      current: () => true,
      remote: accepted,
    })
    await settle()
    expect(accepted.save).toHaveBeenCalledWith([home], expect.anything())
    expect(localStorage.getItem(key)).toBeNull()
  })

  it('lets a person star every page the console offers', () => {
    const pages = FEATURE_VIEWS.flatMap((v) => personalLink(v.id) ?? [])
    expect(pages.length).toBeLessThanOrEqual(MAX_FAVORITES)
    const a = session()
    pages.forEach((p) => a.setFavorite(p, true))
    expect(a.getSnapshot().favorites).toHaveLength(pages.length)
  })
})
