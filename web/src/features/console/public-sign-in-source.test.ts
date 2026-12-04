// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { FEATURE_EXTENSIONS } from '@/features/extensions'

// The build check: the public console source and its words carry none of the Business
// SSO UI. It reads every non-test source file under web/src, so moving the UI to another
// public file fails here as well. The generated API types (*.gen.ts) are skipped: they
// describe the engine's published API, which keeps every field.
const SRC = resolve(__dirname, '../..')
const BUSINESS_MARKERS = [
  'sso.scope.',
  'sso.idp.',
  'sso.enforcement.',
  'sso.domains.',
  'sso.groupsClaim',
  'sso.groupsAttr',
  'sso.groups.title',
  'sso.groups.caption',
  'routed_by',
  'groups_mapped_by',
]

function sources(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const full = join(dir, name)
    if (statSync(full).isDirectory()) sources(full, out)
    else if (/\.tsx?$/.test(name) && !/\.(test|gen)\.tsx?$/.test(name))
      out.push(full)
  }
  return out
}

describe('public console build: no Business SSO UI', () => {
  it.skipIf(FEATURE_EXTENSIONS.length > 0)(
    'confines Business SSO controls and signals to the installed Business source',
    () => {
      const files = sources(SRC)
      // A scan that read nothing would pass by vacuity.
      expect(files).toContain(join(SRC, 'features/identity/identity-page.tsx'))
      const found = files.flatMap((f) => {
        const text = readFileSync(f, 'utf8')
        return BUSINESS_MARKERS.filter((m) => text.includes(m)).map(
          (m) => `${relative(SRC, f)}: ${m}`,
        )
      })
      expect(found).toEqual([])
    },
  )

  it('the public console words carry no Business SSO string, in any language', () => {
    const dir = join(__dirname, 'i18n')
    const locales = readdirSync(dir).filter((f) => f.endsWith('.json'))
    expect(locales).toHaveLength(11)
    const found = locales.flatMap((file) => {
      const words = JSON.parse(readFileSync(join(dir, file), 'utf8')) as {
        sso: Record<string, unknown>
      }
      const sso = words.sso
      const groups = (sso.groups ?? {}) as Record<string, unknown>
      return [
        'scope' in sso && 'scope',
        'idp' in sso && 'idp',
        'enforcement' in sso && 'enforcement',
        'domains' in sso && 'domains',
        'groupsClaim' in sso && 'groupsClaim',
        'groupsAttr' in sso && 'groupsAttr',
        'title' in groups && 'groups.title',
        'caption' in groups && 'groups.caption',
      ]
        .filter(Boolean)
        .map((key) => `${file}: sso.${key}`)
    })
    expect(found).toEqual([])
  })
})
