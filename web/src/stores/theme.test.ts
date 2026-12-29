// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { readStoredThemeForTest, resolveDark, useThemeStore } from './theme'

beforeEach(() => {
  localStorage.clear()
  document.documentElement.classList.remove('dark', 'black')
})

afterEach(() => {
  delete document.documentElement.dataset.defaultTheme
  useThemeStore.getState().setDefaultTheme(undefined)
})

describe('theme store', () => {
  it('applies the dark class and persists the raw key on setTheme', () => {
    useThemeStore.getState().setTheme('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    expect(localStorage.getItem('olivares.theme')).toBe('dark')
    expect(useThemeStore.getState().resolved).toBe('dark')

    useThemeStore.getState().setTheme('light')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
    expect(localStorage.getItem('olivares.theme')).toBe('light')
    expect(useThemeStore.getState().resolved).toBe('light')
  })

  it('persists the raw string under the same key the no-FOUC bootstrap reads', () => {
    useThemeStore.getState().setTheme('system')
    // NOT a JSON-wrapped value — index.html reads it verbatim before any JS bundle.
    expect(localStorage.getItem('olivares.theme')).toBe('system')
  })

  it('resolveDark mirrors the bootstrap logic', () => {
    expect(resolveDark('dark')).toBe(true)
    expect(resolveDark('light')).toBe(false)
    // 'system' depends on matchMedia, stubbed to no-match in tests → light.
    expect(resolveDark('system')).toBe(false)
  })

  it('follows the system when nothing is stored', () => {
    localStorage.clear()
    expect(readStoredThemeForTest()).toBe('system')
    // `matchMedia` is stubbed to no-match here: an OS asking for light gets light.
    expect(resolveDark(readStoredThemeForTest())).toBe(false)
  })

  it('the index.html bootstrap paints what the store resolves, for every stored value, server default and OS', () => {
    const html = readFileSync(join(__dirname, '..', '..', 'index.html'), 'utf8')
    const script = /<script nonce="__CSP_NONCE__">([\s\S]*?)<\/script>/.exec(
      html,
    )?.[1]
    expect(script).toBeTruthy()
    const original = window.matchMedia
    try {
      for (const osDark of [false, true]) {
        window.matchMedia = ((query: string) => ({
          matches: osDark && query.includes('dark'),
          media: query,
          addEventListener: () => {},
          removeEventListener: () => {},
        })) as unknown as typeof window.matchMedia
        // null: nothing stored by the person, or no default of the server's own.
        const values = [null, 'system', 'light', 'dark', 'black', 'garbage']
        for (const stored of values)
          for (const named of values) {
            localStorage.clear()
            if (stored !== null) localStorage.setItem('olivares.theme', stored)
            const root = document.documentElement
            if (named === null) delete root.dataset.defaultTheme
            else root.dataset.defaultTheme = named
            root.classList.remove('dark', 'black')
            root.style.colorScheme = ''
            new Function(script as string)()
            const painted = {
              dark: root.classList.contains('dark'),
              black: root.classList.contains('black'),
              scheme: root.style.colorScheme,
            }
            const theme = readStoredThemeForTest()
            const dark = resolveDark(theme)
            expect({ stored, named, osDark, painted }).toEqual({
              stored,
              named,
              osDark,
              painted: {
                dark,
                black: theme === 'black',
                scheme: dark ? 'dark' : 'light',
              },
            })
          }
      }
    } finally {
      window.matchMedia = original
    }
  })

  it("takes the server's own default for a person who chose nothing, and only for them", () => {
    document.documentElement.dataset.defaultTheme = 'black'
    expect(readStoredThemeForTest()).toBe('black')
    localStorage.setItem('olivares.theme', 'system')
    expect(readStoredThemeForTest()).toBe('system')
    localStorage.clear()
    document.documentElement.dataset.defaultTheme = 'sepia'
    expect(readStoredThemeForTest()).toBe('system')
  })

  it('follows a default that changes until the person chooses, and again after a reset', () => {
    const html = document.documentElement
    const { setDefaultTheme, setTheme, resetTheme } = useThemeStore.getState()
    setDefaultTheme('black')
    expect(useThemeStore.getState()).toMatchObject({
      theme: 'black',
      resolved: 'dark',
      defaultTheme: 'black',
    })
    expect(html.classList.contains('black')).toBe(true)
    // Following the default stores nothing of the person's own.
    expect(localStorage.getItem('olivares.theme')).toBeNull()

    setTheme('light')
    setDefaultTheme('dark')
    expect(useThemeStore.getState()).toMatchObject({
      theme: 'light',
      defaultTheme: 'dark',
    })
    expect(html.classList.contains('dark')).toBe(false)

    resetTheme()
    expect(localStorage.getItem('olivares.theme')).toBeNull()
    expect(useThemeStore.getState().theme).toBe('dark')
    expect(html.classList.contains('dark')).toBe(true)

    // A server with no default of its own: the system's, as in Community.
    setDefaultTheme(undefined)
    expect(useThemeStore.getState()).toMatchObject({
      theme: 'system',
      defaultTheme: 'system',
    })
  })

  it('an explicit light choice still wins, so parity is not a courtesy', () => {
    localStorage.setItem('olivares.theme', 'light')
    expect(readStoredThemeForTest()).toBe('light')
    expect(resolveDark('light')).toBe(false)
  })

  it('Black is the dark theme on true black: both classes, stored as "black"', () => {
    useThemeStore.getState().setTheme('black')
    const html = document.documentElement
    expect(html.classList.contains('dark')).toBe(true)
    expect(html.classList.contains('black')).toBe(true)
    expect(localStorage.getItem('olivares.theme')).toBe('black')
    expect(useThemeStore.getState().resolved).toBe('dark')
    expect(resolveDark('black')).toBe(true)
    // Leaving Black takes the class away, whichever theme comes next.
    useThemeStore.getState().setTheme('dark')
    expect(html.classList.contains('black')).toBe(false)
    expect(html.classList.contains('dark')).toBe(true)
  })

  it('the index.html bootstrap paints Black before the bundle, as the store does', () => {
    const html = readFileSync(join(__dirname, '..', '..', 'index.html'), 'utf8')
    const script = /<script nonce="__CSP_NONCE__">([\s\S]*?)<\/script>/.exec(
      html,
    )?.[1]
    localStorage.setItem('olivares.theme', 'black')
    const root = document.documentElement
    root.classList.remove('dark', 'black')
    new Function(script as string)()
    expect(root.classList.contains('dark')).toBe(true)
    expect(root.classList.contains('black')).toBe(true)
    expect(readStoredThemeForTest()).toBe('black')
  })
})
