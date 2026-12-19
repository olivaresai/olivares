// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import enCommon from '@/lib/i18n/locales/en/common.json'
import enSettings from '@/lib/i18n/locales/en/settings.json'
import { editionPageInfo, withheldEditionView } from './business-build'
import census from './route-census.json'
import { FEATURE_EXTENSIONS } from './extensions'
import {
  BUSINESS_ONLY_VIEW_IDS,
  FEATURE_VIEWS,
  ROUTE_ALIASES,
} from './registry'

// docs/editions.md ("Console pages") lists the pages it places in Business.
const editions = readFileSync(
  resolve(__dirname, '../../../docs/editions.md'),
  'utf8',
)
const MARKER = 'console-business-pages'
const block = new RegExp(
  `<!-- ${MARKER}:start -->([\\s\\S]*?)<!-- ${MARKER}:end -->`,
).exec(editions)?.[1]
const BUSINESS_PAGES = [...(block ?? '').matchAll(/^- `([^`]+)`$/gm)].map(
  (match) => match[1]!,
)

describe('edition placement of the console routes', () => {
  it('keeps the census equal to the pages docs/editions.md places in Business', () => {
    expect(BUSINESS_PAGES.length).toBeGreaterThan(0)
    expect([...census.business_paths].sort()).toEqual(
      [...BUSINESS_PAGES].sort(),
    )
    for (const path of BUSINESS_PAGES)
      expect(census.paths, path).toContain(path)
  })

  it('serves a Business page only where the build carries the Business extension', () => {
    if (FEATURE_EXTENSIONS.length > 0) return
    expect(
      FEATURE_VIEWS.map((view) => view.path).filter((path) =>
        census.business_paths.includes(path),
      ),
    ).toEqual([])
  })

  // Paid source never enters Community, hidden or disabled (docs/editions.md): the Deployment
  // page's source lives in the private overlay and arrives through FEATURE_EXTENSIONS.
  it('ships no source of the Deployment page in the Community tree', () => {
    if (FEATURE_EXTENSIONS.length > 0) return
    expect(BUSINESS_ONLY_VIEW_IDS).not.toContain('deploy')
    expect(existsSync(resolve(__dirname, 'deploy'))).toBe(false)
  })

  it('answers a Business path with the Business notice, not a redirect', () => {
    for (const path of census.business_paths) {
      expect(
        ROUTE_ALIASES.some((alias) => alias.from === path),
        path,
      ).toBe(false)
    }
  })

  // Retention (classes, schedules, sweep) is Business, and its page
  // lives in the Business compliance folder, so Community answers its bookmark with the edition.
  it('answers the Retention bookmark with Business where the tree does not hold its folder', () => {
    expect(census.paths).toContain('/retention')
    expect(census.business_paths).not.toContain('/retention')
    expect((census.edition_paths as Record<string, string>)['/retention']).toBe(
      'business',
    )
    const retention = FEATURE_VIEWS.find((view) => view.path === '/retention')
    if (retention)
      expect(retention.permission).toBe('compliance:retention:read')
  })

  it('covers every route-census.json edition_path in EDITION_VIEW_LIST with matching edition, viewId, and localized capability', () => {
    const editionPaths = Object.entries(
      census.edition_paths as Readonly<Record<string, 'engineer' | 'business'>>,
    )
    expect(editionPaths.length).toBeGreaterThanOrEqual(38)
    const capabilities = enCommon.edition.capabilities as Record<string, string>
    const moduleNames = enSettings.modules.names as Record<string, string>

    for (const [path, expectedEdition] of editionPaths) {
      const info = editionPageInfo(path)
      expect(info, `missing editionPageInfo for ${path}`).toBeDefined()
      expect(info!.edition, `edition mismatch for ${path}`).toBe(
        expectedEdition,
      )
      expect(
        info!.viewId,
        `missing EDITION_VIEW_LIST entry for ${path}`,
      ).toBeTruthy()
      const meta = withheldEditionView(info!.viewId!)
      expect(
        meta,
        `withheldEditionView(${info!.viewId}) undefined`,
      ).toBeDefined()
      expect(meta!.path.toLowerCase()).toBe(path.toLowerCase())
      expect(meta!.minEdition).toBe(expectedEdition)
      const cap = meta!.capability ?? meta!.id
      const hasLabel =
        Object.hasOwn(capabilities, cap) || Object.hasOwn(moduleNames, cap)
      expect(
        hasLabel,
        `capability "${cap}" for ${path} (${meta!.id}) lacks a localized label in common:edition.capabilities or settings:modules.names`,
      ).toBe(true)
    }
  })

  it('resolves all thirteen previously missing edition views by id and path', () => {
    const expected: readonly [string, string, 'engineer' | 'business'][] = [
      ['communications', '/communications', 'engineer'],
      ['communicationsInbox', '/communications/inbox', 'engineer'],
      ['communicationsNew', '/communications/new', 'engineer'],
      ['communicationsHandoffs', '/communications/handoffs', 'engineer'],
      [
        'communicationsAdministration',
        '/communications/administration',
        'engineer',
      ],
      ['protocolBindings', '/communications/protocol-bindings', 'engineer'],
      ['routinePolicies', '/routine-policies', 'engineer'],
      ['sourceDiff', '/console/sources/diff', 'engineer'],
      ['dashboards', '/dashboards', 'business'],
      ['storedBudgets', '/stored-budgets', 'business'],
      ['security', '/security', 'engineer'],
      ['agentcoreExport', '/agentcore-export', 'business'],
      ['workspace-templates', '/workspace-templates', 'engineer'],
    ]
    for (const [id, path, minEdition] of expected) {
      const meta = withheldEditionView(id)
      expect(meta, id).toMatchObject({ id, path, minEdition })
      expect(editionPageInfo(path), path).toMatchObject({
        edition: minEdition,
        viewId: id,
      })
    }
  })
})
