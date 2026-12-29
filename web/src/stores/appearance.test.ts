// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// Density and reduced motion are two switches the design tokens honor: the stylesheet
// keys the spacing tokens on `html[data-density]` and zeroes the motion tokens under
// `html[data-motion="reduce"]` (and under the operating system's reduced-motion
// preference). These cases pin the other half: the stored preference reaches the root
// element on every change, so a switch the operator sets is one the tokens can see.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { preferenceStorage } from '@/lib/preference-storage'
import { applyAppearance, usePreferencesStore } from './preferences'

const root = () => document.documentElement

afterEach(() => {
  usePreferencesStore.setState({
    density: 'comfortable',
    densityChosen: false,
    defaultDensity: 'comfortable',
    reduceMotion: false,
    font: 'default',
    fontSize: 'default',
    moreContrast: false,
  })
  delete root().dataset.defaultDensity
})

describe('the appearance switches reach the root element', () => {
  it('writes the density the operator chose, comfortable by default', () => {
    usePreferencesStore.getState().setDensity('comfortable')
    expect(root().dataset.density).toBe('comfortable')
    usePreferencesStore.getState().setDensity('compact')
    expect(root().dataset.density).toBe('compact')
    usePreferencesStore.getState().setDensity('comfortable')
    expect(root().dataset.density).toBe('comfortable')
  })

  it("follows the server's own default density until the operator chooses one", () => {
    const { setDefaultDensity, setDensity, resetDensity } =
      usePreferencesStore.getState()
    setDefaultDensity('compact')
    expect(root().dataset.density).toBe('compact')
    expect(usePreferencesStore.getState().densityChosen).toBe(false)
    setDensity('comfortable')
    expect(root().dataset.density).toBe('comfortable')
    // The choice holds whatever the server's default becomes, and a reset drops it.
    setDefaultDensity(undefined)
    setDefaultDensity('compact')
    expect(root().dataset.density).toBe('comfortable')
    resetDensity()
    expect(root().dataset.density).toBe('compact')
    setDefaultDensity(undefined)
    expect(root().dataset.density).toBe('comfortable')
  })

  it("starts from the default the document came with, and never saves it as the operator's", async () => {
    root().dataset.defaultDensity = 'compact'
    vi.resetModules()
    try {
      const { usePreferencesStore: fresh } = await import('./preferences')
      expect(fresh.getState()).toMatchObject({
        density: 'compact',
        densityChosen: false,
        defaultDensity: 'compact',
      })
    } finally {
      delete root().dataset.defaultDensity
      vi.resetModules()
    }
    usePreferencesStore.getState().setDefaultDensity('compact')
    const saved = JSON.parse(
      preferenceStorage.getItem('olivares.prefs') ?? '{}',
    )
    expect(saved.state).toMatchObject({ densityChosen: false })
    expect(saved.state).not.toHaveProperty('defaultDensity')
    // The same default again is no change, so the operator's row is not written.
    const write = vi.spyOn(preferenceStorage, 'setItem')
    usePreferencesStore.getState().setDefaultDensity('compact')
    expect(write).not.toHaveBeenCalled()
    write.mockRestore()
  })

  it('reads a density saved before the choice was marked', () => {
    const merge = usePreferencesStore.persist.getOptions().merge!
    // The default is the document's of now, not the one the store began with.
    root().dataset.defaultDensity = 'compact'
    const read = (blob: unknown) => {
      const { density, densityChosen } = merge(
        blob,
        usePreferencesStore.getState(),
      ) as ReturnType<typeof usePreferencesStore.getState>
      return [density, densityChosen]
    }
    // Comfortable was everyone's, so it chose nothing; compact was a choice.
    expect(read({ density: 'comfortable' })).toEqual(['compact', false])
    expect(read({ density: 'compact' })).toEqual(['compact', true])
    expect(read({})).toEqual(['compact', false])
    expect(read(undefined)).toEqual(['compact', false])
    // With the mark, the operator's own.
    expect(read({ density: 'comfortable', densityChosen: true })).toEqual([
      'comfortable',
      true,
    ])
    expect(read({ density: 'huge', densityChosen: true })).toEqual([
      'comfortable',
      true,
    ])
    expect(read({ density: 'compact', densityChosen: 'yes' })).toEqual([
      'compact',
      false,
    ])
    delete root().dataset.defaultDensity
    expect(read({ density: 'compact', densityChosen: false })).toEqual([
      'comfortable',
      false,
    ])
  })

  it('marks reduced motion only while the operator asks for it', () => {
    expect(usePreferencesStore.getState().reduceMotion).toBe(false)
    usePreferencesStore.getState().setReduceMotion(true)
    expect(root().dataset.motion).toBe('reduce')
    usePreferencesStore.getState().setReduceMotion(false)
    expect(root().hasAttribute('data-motion')).toBe(false)
  })

  it('applies a stored preference without waiting for a change', () => {
    root().removeAttribute('data-density')
    root().removeAttribute('data-motion')
    applyAppearance({ density: 'compact', reduceMotion: true })
    expect(root().dataset.density).toBe('compact')
    expect(root().dataset.motion).toBe('reduce')
  })

  it('keeps a stored blob without the new field at full motion', () => {
    // A preference saved before the switch existed has no `reduceMotion`: it rehydrates to
    // false, never to an undefined that a strict comparison would read as "unknown".
    const merge = usePreferencesStore.persist.getOptions().merge!
    const merged = merge(
      { density: 'compact' },
      usePreferencesStore.getState(),
    ) as ReturnType<typeof usePreferencesStore.getState>
    expect(merged.reduceMotion).toBe(false)
    expect(merged.density).toBe('compact')
  })

  it("writes the font the operator chose, the console's own by default", () => {
    expect(usePreferencesStore.getState().font).toBe('default')
    for (const font of ['system', 'mono', 'default'] as const) {
      usePreferencesStore.getState().setFont(font)
      expect(root().dataset.font).toBe(font)
    }
  })

  it('keeps the font over a reload, and takes no font it does not know', async () => {
    usePreferencesStore.getState().setFont('mono')
    const saved = preferenceStorage.getItem('olivares.prefs')!
    expect(JSON.parse(saved).state).toMatchObject({ font: 'mono' })
    // A new page: the store and the document start from nothing and read the saved row.
    usePreferencesStore.setState({ font: 'default' })
    root().removeAttribute('data-font')
    preferenceStorage.setItem('olivares.prefs', saved)
    await usePreferencesStore.persist.rehydrate()
    expect(root().dataset.font).toBe('mono')
    // A row from before the setting, or a value no font names: the console's own.
    const merge = usePreferencesStore.persist.getOptions().merge!
    for (const blob of [{}, { font: 'comic' }, { font: 1 }])
      expect(merge(blob, usePreferencesStore.getState())).toMatchObject({
        font: 'default',
      })
  })

  it('writes the font size the operator chose, the browser size by default', () => {
    expect(usePreferencesStore.getState().fontSize).toBe('default')
    usePreferencesStore.getState().setFontSize('larger')
    expect(root().dataset.fontSize).toBe('larger')
    usePreferencesStore.getState().setFontSize('large')
    expect(root().dataset.fontSize).toBe('large')
    usePreferencesStore.getState().setFontSize('default')
    expect(root().dataset.fontSize).toBe('default')
  })

  it('marks more contrast only while the operator asks for it', () => {
    expect(usePreferencesStore.getState().moreContrast).toBe(false)
    usePreferencesStore.getState().setMoreContrast(true)
    expect(root().dataset.contrast).toBe('more')
    usePreferencesStore.getState().setMoreContrast(false)
    expect(root().hasAttribute('data-contrast')).toBe(false)
  })

  it('applies a stored font size and contrast without waiting for a change', () => {
    root().removeAttribute('data-font-size')
    applyAppearance({
      density: 'comfortable',
      reduceMotion: false,
      fontSize: 'large',
      moreContrast: true,
    })
    expect(root().dataset.fontSize).toBe('large')
    expect(root().dataset.contrast).toBe('more')
  })

  it('keeps the two with the existing preferences, and refuses anything else', () => {
    const merge = usePreferencesStore.persist.getOptions().merge!
    const kept = merge(
      { fontSize: 'larger', moreContrast: true },
      usePreferencesStore.getState(),
    )
    expect(kept).toMatchObject({ fontSize: 'larger', moreContrast: true })
    // A blob from before the setting, or a value no size names: the theme as it was.
    for (const blob of [{}, { fontSize: 'huge', moreContrast: 'yes' }]) {
      const merged = merge(blob, usePreferencesStore.getState())
      expect(merged).toMatchObject({ fontSize: 'default', moreContrast: false })
    }
    // The store saves itself under the existing preference key, the server row's.
    usePreferencesStore.getState().setFontSize('large')
    usePreferencesStore.getState().setMoreContrast(true)
    const saved = JSON.parse(
      preferenceStorage.getItem('olivares.prefs') ?? '{}',
    )
    expect(saved.state).toMatchObject({ fontSize: 'large', moreContrast: true })
  })

  it('stops animations under the setting exactly as under the system preference', () => {
    const css = readFileSync('src/index.css', 'utf8').replace(
      /\/\*[\s\S]*?\*\//g,
      '',
    )
    expect(css).toMatch(
      /\[data-motion='reduce'\] \*,\s*\[data-motion='reduce'\] ::before,\s*\[data-motion='reduce'\] ::after\s*\{\s*animation-duration: 0\.01ms !important;/,
    )
    expect(css).toContain('translateY(var(--motion-shift))')
  })
})
