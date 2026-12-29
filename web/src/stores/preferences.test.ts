// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// DENSITY_ROW is the one place the density preference becomes a dimension; the
// virtualizer estimates with `px` while the DOM gets `className`. A drift between
// the two would make the scroll position lie until each row is measured, so the
// pair is pinned here rather than trusted.
import { describe, expect, it } from 'vitest'
import { preferenceStorage } from '@/lib/preference-storage'
import {
  DENSITY_ROW,
  densityHeightToken,
  usePreferencesStore,
  type Density,
} from './preferences'

describe('DENSITY_ROW', () => {
  it('maps each density to a spacing-scale height whose pixel value is the estimate', () => {
    for (const [density, row] of Object.entries(DENSITY_ROW)) {
      const token = densityHeightToken(density as Density)
      expect(row.className.split(' '), density).toContain(token)
      const step = Number(token.replace(/^h-/, ''))
      expect(Number.isInteger(step), density).toBe(true)
      // Tailwind spacing scale: 1 step = 0.25 rem = 4 px at the 16 px root.
      expect(row.px, density).toBe(step * 4)
    }
  })

  it('makes the header strip one row tall INCLUDING the rule it carries', () => {
    for (const [density, row] of Object.entries(DENSITY_ROW)) {
      // `border-collapse` draws the hairline under the header inside the strip's own
      // box, so a header given the row's height measures one pixel more than a row.
      expect(row.headPx, density).toBe(row.px - 1)
      expect(row.headClassName, density).toBe(`h-[${row.headPx}px]`)
    }
  })

  it('gives comfortable rows vertical padding and compact rows none', () => {
    expect(DENSITY_ROW.comfortable.className.split(' ')).toContain('py-1')
    expect(DENSITY_ROW.compact.className.split(' ')).toContain('py-0')
  })

  it('keeps compact strictly denser than comfortable and both above the pointer-target floor', () => {
    expect(DENSITY_ROW.compact.px).toBeLessThan(DENSITY_ROW.comfortable.px)
    // WCAG 2.5.8 Target Size (Minimum): 24 × 24 CSS px.
    expect(DENSITY_ROW.compact.px).toBeGreaterThanOrEqual(24)
  })

  it('defaults the persisted preference to comfortable', () => {
    expect(usePreferencesStore.getState().density).toBe('comfortable')
  })
})

describe('the navigation fold and the persisted blob (0.5)', () => {
  it('folds and opens the left navigation without touching density', () => {
    usePreferencesStore.setState({ density: 'compact', navCollapsed: false })
    usePreferencesStore.getState().setNavCollapsed(true)
    expect(usePreferencesStore.getState().navCollapsed).toBe(true)
    expect(usePreferencesStore.getState().density).toBe('compact')
    usePreferencesStore.getState().setNavCollapsed(false)
    usePreferencesStore.setState({ density: 'comfortable' })
  })

  it('rehydrates the rest of the blob and drops the retired navigation fields', () => {
    const merge = usePreferencesStore.persist.getOptions().merge as unknown as (
      persisted: unknown,
      current: unknown,
    ) => Record<string, unknown>
    expect(typeof merge).toBe('function')
    const current = usePreferencesStore.getState()
    const merged = merge(
      {
        density: 'compact',
        reduceMotion: true,
        collapsedNavGroups: ['operate'],
        sidebarCollapsed: true,
        sidebarChoices: {
          'user:fixture-a': { collapsed: true, pending: true },
        },
        sidebarUnsent: true,
        navAreas: { v: 1, open: ['system'], closed: ['ai'] },
        navCollapsed: 'yes',
      },
      current,
    )
    expect(merged.density).toBe('compact')
    expect(merged.reduceMotion).toBe(true)
    expect(merged.collapsedNavGroups).toEqual(['operate'])
    // Anything but a boolean is no choice yet: the page decides (Sessions folds).
    expect(merged.navCollapsed).toBeNull()
    for (const retired of [
      'sidebarCollapsed',
      'sidebarChoices',
      'sidebarUnsent',
      'navAreas',
    ])
      expect(retired in merged, retired).toBe(false)
    expect(merge({ navCollapsed: true }, current).navCollapsed).toBe(true)
  })
})

describe('the title style (0.5)', () => {
  it('defaults to the engine’s own default and keeps the one chosen', () => {
    usePreferencesStore.setState({ titleStyle: 'sentence' })
    expect(usePreferencesStore.getState().titleStyle).toBe('sentence')
    usePreferencesStore.getState().setTitleStyle('short')
    expect(usePreferencesStore.getState().titleStyle).toBe('short')
  })

  it('takes the default for anything a stored blob holds that the engine does not know', () => {
    const merge = usePreferencesStore.persist.getOptions().merge as unknown as (
      persisted: unknown,
      current: unknown,
    ) => Record<string, unknown>
    const current = usePreferencesStore.getState()
    expect(merge({ titleStyle: 'poetic' }, current).titleStyle).toBe('sentence')
    expect(merge({ titleStyle: 7 }, current).titleStyle).toBe('sentence')
    expect(merge({}, current).titleStyle).toBe('sentence')
    expect(merge({ titleStyle: 'long' }, current).titleStyle).toBe('long')
  })
})

// V12: Show finished brings the finished sessions back into the Sessions list; they
// are hidden until it is chosen, and only an explicit choice of true shows them.
describe('Show finished (V12)', () => {
  it('hides the finished sessions as shipped', () => {
    expect(usePreferencesStore.getInitialState().finishedShown).toBe(false)
  })

  it('reads a stored blob as hidden unless it says true', () => {
    const merge = usePreferencesStore.persist.getOptions().merge as unknown as (
      persisted: unknown,
      current: unknown,
    ) => Record<string, unknown>
    const current = usePreferencesStore.getInitialState()
    expect(merge({}, current).finishedShown).toBe(false)
    expect(merge({ finishedShown: 'yes' }, current).finishedShown).toBe(false)
    expect(merge({ finishedShown: false }, current).finishedShown).toBe(false)
    expect(merge({ finishedShown: true }, current).finishedShown).toBe(true)
  })
})

// Two choices about the Cockpit, where the edition has it: Settings › Appearance offers them
// and the console reads them. Until a person chooses, the console opens as it does today.
describe('opening the Cockpit first, and the shape of its sessions', () => {
  const merge = usePreferencesStore.persist.getOptions().merge as unknown as (
    persisted: unknown,
    current: unknown,
  ) => Record<string, unknown>
  const current = usePreferencesStore.getInitialState()

  it('opens on the Overview and shows the sessions as cards, as shipped', () => {
    expect(current.openCockpitFirst).toBe(false)
    expect(current.showSessionsAs).toBe('cards')
  })

  it('keeps what the person chose', () => {
    usePreferencesStore.getState().setOpenCockpitFirst(true)
    usePreferencesStore.getState().setShowSessionsAs('terminals')
    expect(usePreferencesStore.getState().openCockpitFirst).toBe(true)
    expect(usePreferencesStore.getState().showSessionsAs).toBe('terminals')
    usePreferencesStore.setState({
      openCockpitFirst: false,
      showSessionsAs: 'cards',
    })
  })

  it('reads a stored blob, and takes the default for anything it does not know', () => {
    expect(merge({ openCockpitFirst: true }, current).openCockpitFirst).toBe(
      true,
    )
    for (const shape of ['cards', 'rows', 'terminals', 'conversations'])
      expect(merge({ showSessionsAs: shape }, current).showSessionsAs).toBe(
        shape,
      )
    for (const stored of [{}, { openCockpitFirst: 'yes', showSessionsAs: 7 }]) {
      expect(merge(stored, current).openCockpitFirst).toBe(false)
      expect(merge(stored, current).showSessionsAs).toBe('cards')
    }
  })
})

// row 3: "both choices survive a reload". A reload is what the next page load reads: the
// person's saved row, not the memory of the page that wrote it. The first page load saves through
// the patch the storage hands its saver; the next one wipes the storage's memory and the store's,
// attaches the saved row as the sign-in does, and rebuilds the store from it. Proof test: the
// persistence exists on main.
describe('the sidebar fold and the right panel survive a reload', () => {
  const DETAILS_KEY = 'olivares.sessions.sidePane'

  /** The person's saved row, as the engine keeps it: every patch the saver is handed applied. */
  function pageLoadSavingTo(row: Record<string, string>) {
    preferenceStorage.attach((patch) => {
      for (const [key, value] of Object.entries(patch)) {
        if (value === null) delete row[key]
        else row[key] = value
      }
    }, {})
  }

  /** The next page load: nothing in memory, the saved row attached, the store rebuilt from it. */
  async function nextPageLoad(row: Record<string, string>) {
    preferenceStorage.attach(null, {})
    usePreferencesStore.setState({ navCollapsed: null, panelOpen: null })
    expect(usePreferencesStore.getState().navCollapsed).toBeNull()
    preferenceStorage.attach(null, { ...row })
    await usePreferencesStore.persist.rehydrate()
  }

  it('saves both choices and the Details choice, and the next page load reads them back', async () => {
    const row: Record<string, string> = {}
    pageLoadSavingTo(row)
    usePreferencesStore.setState({ navCollapsed: null, panelOpen: null })
    usePreferencesStore.getState().setNavCollapsed(true)
    usePreferencesStore.getState().setPanelOpen(false)
    preferenceStorage.setItem(DETAILS_KEY, 'closed')
    // What the first page load saved, and only that, is what the next one has.
    const saved = JSON.parse(row['olivares.prefs'] ?? '{}')
    expect(saved.state.navCollapsed).toBe(true)
    expect(saved.state.panelOpen).toBe(false)
    expect(row[DETAILS_KEY]).toBe('closed')
    await nextPageLoad(row)
    expect(usePreferencesStore.getState().navCollapsed).toBe(true)
    expect(usePreferencesStore.getState().panelOpen).toBe(false)
    expect(preferenceStorage.getItem(DETAILS_KEY)).toBe('closed')
    preferenceStorage.attach(null, {})
    usePreferencesStore.setState({ navCollapsed: null, panelOpen: null })
  })

  it('reads the opposite choices back just as well, never a default', async () => {
    const row: Record<string, string> = {}
    pageLoadSavingTo(row)
    usePreferencesStore.getState().setNavCollapsed(false)
    usePreferencesStore.getState().setPanelOpen(true)
    preferenceStorage.setItem(DETAILS_KEY, 'open')
    await nextPageLoad(row)
    expect(usePreferencesStore.getState().navCollapsed).toBe(false)
    expect(usePreferencesStore.getState().panelOpen).toBe(true)
    expect(preferenceStorage.getItem(DETAILS_KEY)).toBe('open')
    preferenceStorage.attach(null, {})
    usePreferencesStore.setState({ navCollapsed: null, panelOpen: null })
  })
})
