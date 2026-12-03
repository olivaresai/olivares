// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE ADDRESS, ONE PAGE. Two views of the built-in registry may name the same path only when
// one of them is a Community view (`features/<dir>/views.tsx`) that yields the path
// (`yieldsTo`) to a view of a placed folder (`features/<dir>/edition-views.tsx`), which the
// export withholds. The registry drops the view that yields where the tree holds the other
// (yieldWhereHeld), so the console mounts one page per address in every tree.
import { describe, expect, it } from 'vitest'
import {
  FEATURE_VIEWS,
  YIELDED_VIEWS,
  yieldWhereHeld,
  type ViewEntry,
} from './registry'

const community = Object.values(
  import.meta.glob<readonly ViewEntry[]>('./*/views.tsx', {
    eager: true,
    import: 'VIEWS',
  }),
).flat()
const placed = Object.values(
  import.meta.glob<readonly ViewEntry[]>('./*/edition-views.tsx', {
    eager: true,
    import: 'VIEWS',
  }),
).flat()

type Claim = { id: string; path: string; yieldsTo?: string }

/** Every path two or more views claim, with what is wrong with that claim, or nothing. */
function badClaims(
  views: readonly Claim[],
  placedIds: ReadonlySet<string>,
): string[] {
  const byPath = new Map<string, Claim[]>()
  for (const v of views) byPath.set(v.path, [...(byPath.get(v.path) ?? []), v])
  const bad: string[] = []
  for (const [path, claims] of byPath) {
    if (claims.length < 2) continue
    for (const v of claims.filter((c) => c.yieldsTo)) {
      if (!claims.some((c) => c.id === v.yieldsTo))
        bad.push(
          `${path}: ${v.id} yields to ${v.yieldsTo}, which does not claim it`,
        )
      else if (!placedIds.has(v.yieldsTo!))
        bad.push(
          `${path}: ${v.id} yields to ${v.yieldsTo}, which is not a view of a placed folder`,
        )
    }
    const stays = claims.filter((v) => !v.yieldsTo)
    if (stays.length !== 1)
      bad.push(
        `${path}: ${claims.map((c) => c.id).join(', ')} claim it and ${stays.length} do not yield`,
      )
  }
  return bad
}

describe('one address, one page (yieldsTo)', () => {
  it('finds two views on one path that do not say which gives way (control)', () => {
    const placedIds = new Set(['engineerPage'])
    expect(
      badClaims(
        [
          { id: 'communityPage', path: '/same' },
          { id: 'engineerPage', path: '/same' },
        ],
        placedIds,
      ),
    ).toEqual([
      '/same: communityPage, engineerPage claim it and 2 do not yield',
    ])
    expect(
      badClaims(
        [
          { id: 'communityPage', path: '/same', yieldsTo: 'engineerPage' },
          { id: 'engineerPage', path: '/same' },
        ],
        placedIds,
      ),
    ).toEqual([])
    expect(
      badClaims(
        [
          { id: 'a', path: '/same', yieldsTo: 'b' },
          { id: 'b', path: '/same' },
        ],
        placedIds,
      ),
    ).toEqual(['/same: a yields to b, which is not a view of a placed folder'])
  })

  it('lets two built-in views share a path only where one yields it to a placed view', () => {
    const placedIds = new Set(placed.map((v) => v.id))
    expect(badClaims([...community, ...placed], placedIds)).toEqual([])
  })

  it('yields only from a Community view, never from a placed one', () => {
    expect(placed.filter((v) => v.yieldsTo).map((v) => v.id)).toEqual([])
  })

  it('drops the view that yields where the tree holds the other, and keeps it where not', () => {
    const views = [
      { id: 'communityPage', path: '/same', yieldsTo: 'engineerPage' },
      { id: 'engineerPage', path: '/same' },
    ]
    expect(yieldWhereHeld(views).map((v) => v.id)).toEqual(['engineerPage'])
    expect(yieldWhereHeld(views.slice(0, 1)).map((v) => v.id)).toEqual([
      'communityPage',
    ])
  })

  // The view that yields is kept, keyed by the view it yields to, and stands in for it where
  // that view does not open at the edition held here (useStandIn): on its address, never
  // mounted beside it.
  it('keeps each view that yields where the tree holds the other, on that view’s address', () => {
    const mounted = new Map(FEATURE_VIEWS.map((v) => [v.id, v]))
    expect([...YIELDED_VIEWS.keys()]).toEqual(
      community.flatMap((v) =>
        v.yieldsTo && mounted.has(v.yieldsTo) ? [v.yieldsTo] : [],
      ),
    )
    for (const [target, view] of YIELDED_VIEWS) {
      expect(view.yieldsTo).toBe(target)
      expect(mounted.has(view.id)).toBe(false)
      expect(view.path).toBe(mounted.get(target)?.path)
    }
  })

  it('mounts one built-in page per address in this tree', () => {
    const builtin = new Set([...community, ...placed].map((v) => v.id))
    const paths = FEATURE_VIEWS.filter((v) => builtin.has(v.id)).map(
      (v) => v.path,
    )
    expect(paths.filter((p, i) => paths.indexOf(p) !== i)).toEqual([])
  })
})
