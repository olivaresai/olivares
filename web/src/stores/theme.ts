// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { create } from 'zustand'

/**
 * Theme store. The persisted value lives in localStorage under the RAW key
 * `olivares.theme` (a plain "light"|"dark"|"black"|"system" string, NOT JSON) so the
 * no-FOUC bootstrap in index.html — which runs before any JS bundle — reads the
 * exact same key and applies `.dark` before first paint. This store mirrors that
 * logic for in-app toggling and keeps it in sync with the OS while in "system".
 */
export type Theme = 'light' | 'dark' | 'black' | 'system'
export type ResolvedTheme = 'light' | 'dark'

const STORAGE_KEY = 'olivares.theme'

function isTheme(v: unknown): v is Theme {
  return v === 'light' || v === 'dark' || v === 'black' || v === 'system'
}

/**
 * The theme of an operator who never chose one (see readStored), as the document came with it:
 * a server that has a default theme of its own writes it on <html> (`data-default-theme`),
 * where the bootstrap reads it too; any other server has the system's.
 */
function readDefault(): Theme {
  const named =
    typeof document === 'undefined'
      ? undefined
      : document.documentElement.dataset.defaultTheme
  return isTheme(named) ? named : 'system'
}

/**
 * THE DEFAULT FOLLOWS THE SYSTEM (acceptance, Root 2026-10-01). It was DARK from C1 to
 * 26.10; the hands-on review reversed that: an operator who never chose a theme gets
 * the one their operating system asks for (or the server's own default, readDefault), and
 * Light or Dark only when they pick one.
 * The theme toggle still offers all three, and every token pair stays AA+ in both.
 *
 * ⛔ THE BOOTSTRAP IN `index.html` MUST AGREE WITH THIS FUNCTION. It runs before any
 *    bundle, and a disagreement is a visible flash of the wrong theme on every cold
 *    load. `resolveDark` below is the mirror; theme.test.ts runs the bootstrap itself
 *    against both OS preferences, so a drift fails there.
 */
function readStored(fallback: Theme): Theme {
  try {
    const v = localStorage.getItem(STORAGE_KEY)
    if (isTheme(v)) return v
  } catch {
    /* localStorage may be unavailable (private mode) */
  }
  return fallback
}

function systemPrefersDark(): boolean {
  return (
    typeof window !== 'undefined' &&
    !!window.matchMedia?.('(prefers-color-scheme: dark)').matches
  )
}

/**
 * The persisted choice, exposed for the one test that pins the DEFAULT.
 *
 * The store reads `readStored()` once at module load, so by the time a test can clear
 * `localStorage` the initial value is already fixed and unreadable. This is the same
 * function under a name that says it is a seam, not a second implementation.
 */
export function readStoredThemeForTest(): Theme {
  return readStored(readDefault())
}

/** resolveDark mirrors the index.html bootstrap exactly. */
export function resolveDark(theme: Theme): boolean {
  return (
    theme === 'dark' ||
    theme === 'black' ||
    (theme === 'system' && systemPrefersDark())
  )
}

function applyTheme(theme: Theme): ResolvedTheme {
  const dark = resolveDark(theme)
  const root = document.documentElement
  root.classList.toggle('dark', dark)
  // Black is the dark theme on true black: both classes, so every dark style
  // applies and the `.dark.black` tokens swap the values.
  root.classList.toggle('black', theme === 'black')
  root.style.colorScheme = dark ? 'dark' : 'light'
  return dark ? 'dark' : 'light'
}

/**
 * What a brand or a pack may set on the document: the accent family and the logo, and
 * nothing else. Every other variable (surfaces, text, lines, status colours, focus) stays
 * the host's, and the trust surfaces (`TrustChrome`) re-declare even the accent, so a
 * pack cannot make a decision look like something else.
 */
export const THEME_SETTABLE_VARIABLES: readonly string[] = [
  '--accent',
  '--on-accent',
  '--accent-text',
  '--accent-soft',
  '--accent-line',
  '--accent-border',
  '--accent-foreground',
  '--accent-hover',
  '--accent-active',
  '--accent-soft-foreground',
  '--accent-strong',
  '--brand-logo',
]

/**
 * Makes the document root hold exactly these allowlisted variables: one left out goes back to
 * the host's. Returns the names it refused.
 */
export function applyThemeVariables(
  variables: Readonly<Record<string, string>>,
  root: HTMLElement = document.documentElement,
): string[] {
  for (const name of THEME_SETTABLE_VARIABLES) {
    const value = variables[name]
    if (value === undefined) root.style.removeProperty(name)
    else root.style.setProperty(name, value)
  }
  return Object.keys(variables).filter(
    (name) => !THEME_SETTABLE_VARIABLES.includes(name),
  )
}

interface ThemeState {
  theme: Theme
  resolved: ResolvedTheme
  /** What a person who chose no theme gets; Settings resets to it. */
  defaultTheme: Theme
  setTheme: (theme: Theme) => void
  /** Forgets the person's choice: they follow the default again. */
  resetTheme: () => void
  /** The server's own default theme, or undefined when it has none. */
  setDefaultTheme: (theme: Theme | undefined) => void
}

const initialDefault = readDefault()
const initial = readStored(initialDefault)

export const useThemeStore = create<ThemeState>((set, get) => ({
  theme: initial,
  resolved: resolveDark(initial) ? 'dark' : 'light',
  defaultTheme: initialDefault,
  setTheme: (theme) => {
    try {
      localStorage.setItem(STORAGE_KEY, theme)
    } catch {
      /* ignore */
    }
    set({ theme, resolved: applyTheme(theme) })
  },
  resetTheme: () => {
    try {
      localStorage.removeItem(STORAGE_KEY)
    } catch {
      /* ignore */
    }
    const theme = get().defaultTheme
    set({ theme, resolved: applyTheme(theme) })
  },
  setDefaultTheme: (named) => {
    const defaultTheme = named ?? 'system'
    const theme = readStored(defaultTheme)
    set({ defaultTheme, theme, resolved: applyTheme(theme) })
  },
}))

// Track the OS preference so a "system" choice updates live.
if (typeof window !== 'undefined' && window.matchMedia) {
  const mq = window.matchMedia('(prefers-color-scheme: dark)')
  mq.addEventListener?.('change', () => {
    const { theme } = useThemeStore.getState()
    if (theme === 'system') {
      useThemeStore.setState({ resolved: applyTheme('system') })
    }
  })
}
