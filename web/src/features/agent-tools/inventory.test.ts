// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, it } from 'vitest'
import type { ProviderSnapshot, ToolInventory } from './api'
import { newerRelease, toolFacts } from './inventory'

it('names a newer release only when it is newer than the one installed', () => {
  expect(newerRelease('2.1.261', '2.1.300')).toBe('2.1.300')
  expect(newerRelease('2.1.261', '2.1.261')).toBeUndefined()
  expect(newerRelease('2.1.300', '2.1.261')).toBeUndefined()
  expect(newerRelease('0.9.0', '0.10.0')).toBe('0.10.0')
  expect(newerRelease('1.2', '1.2.1')).toBe('1.2.1')
  expect(newerRelease(undefined, '2.1.300')).toBeUndefined()
  expect(newerRelease('2.1.261', undefined)).toBeUndefined()
  expect(newerRelease('nightly', '2.1.300')).toBeUndefined()
})

it('reads the newest release of each tool from the inventory, against the version it runs', () => {
  const inventory: ToolInventory = {
    drivers: ['codex'],
    inventory: { installed: [], leftovers: [] },
    read_only: false,
    jobs: [],
    newest_releases: {
      codex: { version: '0.200.0', checked_at: '2026-11-15T10:00:00Z' },
    },
  }
  const snap = {
    instance: 'codex',
    driver: 'codex',
    installed: true,
    version: 'codex-cli 0.162.0',
  } as ProviderSnapshot
  const [codex] = toolFacts(inventory, [snap])
  expect(codex.version).toBe('0.162.0')
  expect(codex.updateTo).toBe('0.200.0')
  expect(codex.newestKnown).toBe(true)
})

// Two versions of one tool on disk (one installed beside the other): the tool's version is
// the newest of them, whatever the order the inventory lists them in, and «Update to x»
// only names a release newer than every version installed.
it('names the newest installed version, and an update only past every installed one', () => {
  const opencode = (versions: string[], newest: string) =>
    toolFacts(
      {
        drivers: ['opencode'],
        inventory: {
          installed: versions.map((version) => ({
            driver: 'opencode',
            version,
            state: 'installed',
            executable: `/tools/opencode/${version}/opencode`,
          })),
          leftovers: [],
        },
        read_only: false,
        jobs: [],
        newest_releases: {
          opencode: { version: newest, checked_at: '2026-11-21T12:32:16Z' },
        },
      } as ToolInventory,
      [],
    )[0]!
  for (const order of [
    ['1.19.5', '1.19.6'],
    ['1.19.6', '1.19.5'],
  ]) {
    const now = opencode(order, '1.19.6')
    expect(now.version).toBe('1.19.6')
    expect(now.updateTo).toBeUndefined()
    expect(now.newestKnown).toBe(true)
    expect(opencode(order, '1.19.7').updateTo).toBe('1.19.7')
  }
  // A version the tool reports from an install outside Olivares counts as installed too.
  const [outside] = toolFacts(
    {
      drivers: ['opencode'],
      inventory: {
        installed: [
          {
            driver: 'opencode',
            version: '1.19.5',
            state: 'installed',
            executable: '/tools/opencode/1.19.5/opencode',
          },
        ],
        leftovers: [],
      },
      read_only: false,
      jobs: [],
      newest_releases: {
        opencode: { version: '1.19.6', checked_at: '2026-11-21T12:32:16Z' },
      },
    } as ToolInventory,
    [
      {
        instance: 'opencode',
        driver: 'opencode',
        installed: true,
        version: 'opencode 1.19.6',
      } as ProviderSnapshot,
    ],
  )
  expect(outside!.version).toBe('1.19.6')
  expect(outside!.updateTo).toBeUndefined()
})
