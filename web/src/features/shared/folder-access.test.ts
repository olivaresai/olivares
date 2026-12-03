// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { folderLabels, mayOpen, mayWorkIn, ownFolder } from './folder-access'

const distinct = (folder: string, detail: string) => `${folder} · ${detail}`
const row = (
  ref: string,
  name: string,
  extra: Partial<Parameters<typeof folderLabels>[0][number]> = {},
) => ({ workspace_ref: ref, name, root_path: `/srv/${ref}`, ...extra })

describe('what a listed folder is to the person', () => {
  it('offers to start in a folder the listing says they may work in, or says nothing of', () => {
    expect(mayWorkIn({ access: 'work' })).toBe(true)
    expect(mayWorkIn({})).toBe(true)
    expect(mayWorkIn({ access: 'read' })).toBe(false)
    expect(mayWorkIn({ access: 'manage' })).toBe(false)
    expect(mayOpen({ access: 'read' })).toBe(true)
    expect(mayOpen({ access: 'manage' })).toBe(false)
  })

  it("finds the person's own «My files»", () => {
    const mine = row('c', 'My files', { personal_kind: 'own' })
    expect(
      ownFolder([row('a', 'My files', { personal_kind: 'other' }), mine]),
    ).toBe(mine)
    expect(ownFolder([row('a', 'docs')])).toBeUndefined()
  })

  it('names a folder alone, and tells two of one name apart by owner, else by path', () => {
    const labels = folderLabels(
      [
        row('a', 'docs'),
        row('b', 'My files', { owner_name: 'Olivia Hayes' }),
        row('c', 'My files', { owner_name: 'Noah Bennett' }),
        row('d', 'reports', { owner_name: 'Liam Foster' }),
        row('e', 'reports', { owner_name: 'Liam Foster' }),
        row('f', 'notes'),
        row('g', 'notes', { owner_name: 'Ava Mitchell' }),
      ],
      distinct,
    )
    expect(Object.fromEntries(labels)).toEqual({
      a: 'docs',
      b: 'My files · Olivia Hayes',
      c: 'My files · Noah Bennett',
      d: 'reports · /srv/d',
      e: 'reports · /srv/e',
      f: 'notes · /srv/f',
      g: 'notes · /srv/g',
    })
  })
})
