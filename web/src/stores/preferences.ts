// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { preferenceStorage } from '@/lib/preference-storage'
import { create } from 'zustand'
import { persist, createJSONStorage } from 'zustand/middleware'

/**
 * UI preferences — non-sensitive operator settings kept in the user's server row. Table density is a foundation primitive: the data tables build
 * read it so the whole console switches compact/comfortable as one.
 */
export type Density = 'compact' | 'comfortable'

/** The console's font size, as a factor of the browser's root size (`--font-scale`). */
export const FONT_SIZES = ['default', 'large', 'larger'] as const
export type FontSize = (typeof FONT_SIZES)[number]

/** The console's font: its own faces, the device's, or the face of code (`--face-text`). */
export const FONTS = ['default', 'system', 'mono'] as const
export type Font = (typeof FONTS)[number]

/** How much of a session's first message its title keeps; the engine's own set. */
export const TITLE_STYLES = ['short', 'sentence', 'long'] as const
export type TitleStyle = (typeof TITLE_STYLES)[number]

/** The shapes the Cockpit gives the sessions, where the edition has it. */
export const SESSION_SHAPES = [
  'cards',
  'rows',
  'terminals',
  'conversations',
] as const
export type SessionShape = (typeof SESSION_SHAPES)[number]

/**
 * The ONE place the density preference becomes a dimension. `DataTable` reads it for
 * header/body/skeleton row heights, for the virtualizer's row estimate and for the
 * sticky-header scroll padding, so the four cannot drift apart.
 *
 * Values are the console's spacing scale (Tailwind `h-8` = 2 rem = 32 px, `h-9` =
 * 2.25 rem = 36 px), the same scale that sizes the base controls (`Button` base `h-8`,
 * inputs, icon buttons `size-8`). Measured on the rendered console
 * (console-ui-current-baseline, 2026-09-06): the previous pair was `h-7`/`h-8`
 * (28/32 px) as a MINIMUM height on cells whose content was already taller, so the
 * Settings control changed nothing an operator could see. 32 px keeps every row a
 * WCAG 2.5.8 pointer target with room for the inset focus ring; 40 px is the
 * comfortable step, one control height, not a redesign of the type scale.
 *
 * A row is a MINIMUM height plus vertical cell padding: `comfortable` adds 4 px above
 * and below the content, `compact` none. A single-line row and a row holding a 32 px
 * control therefore sit exactly at the minimum in both densities (36 / 32).
 *
 * ⛔ A TWO-LINE ROW IS NO LONGER "the common case in this console", and that sentence
 *    used to be here. It was true and it was the defect: the measurement put
 *    the sessions table at 110 px a row because its widest column stacked a badge over
 *    a three-line profile reference, and four other tables the same way. The
 *    work-first pass made
 *    those cells ONE line each — nothing dropped, the identifiers on `title` and in the
 *    detail pane, which is where an identifier is the thing being operated on. The
 *    preference is still visible on a row holding a control or two lines of content; it
 *    is simply no longer the case that most rows are two lines.
 *
 * `px` is the number the row virtualizer estimates with before it measures the real
 * element; `stores/preferences.test.ts` pins that it equals the `h-*` token.
 *
 * ⛔ `headPx` IS `px` MINUS ONE, AND THE ONE IS THE RULE. The header strip carries the
 *    hairline that separates it from the first row, and `border-collapse` draws that
 *    hairline INSIDE the row box it belongs to. A header cell given the row's own `h-*`
 *    therefore measures one pixel MORE than a row — which is exactly the pixel that put
 *    `/audit`'s first ledger row at y=137 against a budget of 136, while the two screens
 *    built on `StaticTable` (whose header is a caption line plus `py-2`, 34 + 1) landed
 *    at 136. One row tall means one row tall INCLUDING the rule, at either density, and
 *    `preferences.test.ts` pins the subtraction so the pair cannot drift.
 */
export const DENSITY_ROW: Record<
  Density,
  { className: string; px: number; headClassName: string; headPx: number }
> = {
  compact: {
    className: 'h-8 py-0',
    px: 32,
    headClassName: 'h-[31px]',
    headPx: 31,
  },
  // Comfortable tables use a 44 px row; the compact preference stays 32 px.
  comfortable: {
    className: 'h-11 py-1',
    px: 44,
    headClassName: 'h-[43px]',
    headPx: 43,
  },
}

/**
 * The density of a person who chose none, as the document came with it: a server that has a
 * default of its own writes it on <html> (`data-default-density`), as it does its default
 * theme (stores/theme.ts); any other server is comfortable.
 */
function readDefaultDensity(): Density {
  return typeof document !== 'undefined' &&
    document.documentElement.dataset.defaultDensity === 'compact'
    ? 'compact'
    : 'comfortable'
}

/** The `h-*` token of a density class (the minimum row height). */
export function densityHeightToken(density: Density): string {
  return DENSITY_ROW[density].className
    .split(' ')
    .find((c) => /^h-\d+$/.test(c)) as string
}

/**
 * The appearance switches the design tokens honor, written onto <html>:
 * `data-density` keys the spacing tokens (comfortable by default, compact on request),
 * `data-font` the faces of text and titles, `data-font-size` the root size every rem
 * follows, `data-contrast="more"` the higher contrast set of each theme, and
 * `data-motion="reduce"` stops the motion tokens and animations, exactly as the operating
 * system's reduced-motion preference does (styles/tokens.css, index.css). The motion and
 * contrast attributes are absent unless the operator asks for them, so the system preference
 * still applies on its own.
 */
export function applyAppearance(p: {
  density: Density
  reduceMotion: boolean
  font?: Font
  fontSize?: FontSize
  moreContrast?: boolean
}): void {
  if (typeof document === 'undefined') return
  const root = document.documentElement
  root.dataset.density = p.density
  root.dataset.font = p.font ?? 'default'
  root.dataset.fontSize = p.fontSize ?? 'default'
  if (p.moreContrast) root.dataset.contrast = 'more'
  else root.removeAttribute('data-contrast')
  if (p.reduceMotion) root.dataset.motion = 'reduce'
  else root.removeAttribute('data-motion')
}

export interface DiffDisplay {
  layout: 'unified' | 'split'
  wrap: boolean
  whitespace: boolean
}

interface PreferencesState {
  diffDisplay: DiffDisplay
  setDiffDisplay: (patch: Partial<DiffDisplay>) => void
  density: Density
  /** The person chose the density; until they do it is the default. */
  densityChosen: boolean
  /** What a person who chose no density gets. The server's, so it is never saved with theirs. */
  defaultDensity: Density
  /** Settings › Appearance: the font, its size, and the higher contrast set of every theme. */
  font: Font
  fontSize: FontSize
  moreContrast: boolean
  /** The console's own Reduce motion setting; the system preference applies regardless. */
  reduceMotion: boolean
  /** Nav group ids the operator collapsed in the expanded sidebar. Retired hub ids;
   * kept so an existing persisted preference keeps its shape. Not read by the N1 sidebar. */
  collapsedNavGroups: string[]
  /** The left navigation folded to its icons (0.5), as the person chose it; null until
   * they choose, when the sidebar names its places as the drawer does. */
  panelOpen: boolean | null
  setPanelOpen: (panelOpen: boolean) => void
  navCollapsed: boolean | null
  /** Every place in the left navigation, not only the first ones. A new person starts
   * without it; a person who had preferences before the fold keeps what they saw. */
  navAll: boolean
  /** The style the console asks the engine for when it titles a session. */
  titleStyle: TitleStyle
  /** The Sessions list's Working section folded by the person; open by default. */
  workingFolded: boolean
  setWorkingFolded: (workingFolded: boolean) => void
  /** The Sessions list draws the sessions that finished (Show finished); hidden by default. */
  finishedShown: boolean
  setFinishedShown: (finishedShown: boolean) => void
  /** The folder the Sessions list is narrowed to; null shows every folder. */
  sessionsFolder: string | null
  setSessionsFolder: (sessionsFolder: string | null) => void
  /** Settings › Appearance, where the edition has the Cockpit: the console opens on it in
   * place of the Overview, and the shape it gives the sessions. */
  openCockpitFirst: boolean
  setOpenCockpitFirst: (openCockpitFirst: boolean) => void
  showSessionsAs: SessionShape
  setShowSessionsAs: (showSessionsAs: SessionShape) => void
  setTitleStyle: (titleStyle: TitleStyle) => void
  setNavCollapsed: (navCollapsed: boolean) => void
  setNavAll: (navAll: boolean) => void
  setDensity: (density: Density) => void
  /** Forgets the person's choice: they follow the default again. */
  resetDensity: () => void
  /** The server's own default density, or undefined when it has none. */
  setDefaultDensity: (density: Density | undefined) => void
  setFont: (font: Font) => void
  setFontSize: (fontSize: FontSize) => void
  setMoreContrast: (moreContrast: boolean) => void
  setReduceMotion: (reduceMotion: boolean) => void
  toggleNavGroup: (group: string) => void
}

const initialDensity = readDefaultDensity()

export const usePreferencesStore = create<PreferencesState>()(
  persist(
    (set, get) => ({
      diffDisplay: { layout: 'split', wrap: true, whitespace: false },
      setDiffDisplay: (patch) =>
        set((s) => ({ diffDisplay: { ...s.diffDisplay, ...patch } })),
      density: initialDensity,
      densityChosen: false,
      defaultDensity: initialDensity,
      font: 'default',
      fontSize: 'default',
      moreContrast: false,
      reduceMotion: false,
      collapsedNavGroups: [],
      navCollapsed: null,
      panelOpen: null,
      setPanelOpen: (panelOpen) => set({ panelOpen }),
      navAll: false,
      titleStyle: 'sentence',
      workingFolded: false,
      setWorkingFolded: (workingFolded) => set({ workingFolded }),
      finishedShown: false,
      setFinishedShown: (finishedShown) => set({ finishedShown }),
      sessionsFolder: null,
      setSessionsFolder: (sessionsFolder) => set({ sessionsFolder }),
      openCockpitFirst: false,
      setOpenCockpitFirst: (openCockpitFirst) => set({ openCockpitFirst }),
      showSessionsAs: 'cards',
      setShowSessionsAs: (showSessionsAs) => set({ showSessionsAs }),
      setTitleStyle: (titleStyle) => set({ titleStyle }),
      setNavCollapsed: (navCollapsed) => set({ navCollapsed }),
      setNavAll: (navAll) => set({ navAll }),
      setDensity: (density) => set({ density, densityChosen: true }),
      resetDensity: () =>
        set((s) => ({ density: s.defaultDensity, densityChosen: false })),
      setDefaultDensity: (named) => {
        const defaultDensity = named ?? 'comfortable'
        const s = get()
        // Every write here saves the person's row, so the same default again is none.
        if (s.defaultDensity === defaultDensity) return
        set({
          defaultDensity,
          density: s.densityChosen ? s.density : defaultDensity,
        })
      },
      setFont: (font) => set({ font }),
      setFontSize: (fontSize) => set({ fontSize }),
      setMoreContrast: (moreContrast) => set({ moreContrast }),
      setReduceMotion: (reduceMotion) => set({ reduceMotion }),
      toggleNavGroup: (group) =>
        set((s) => ({
          collapsedNavGroups: s.collapsedNavGroups.includes(group)
            ? s.collapsedNavGroups.filter((g) => g !== group)
            : [...s.collapsedNavGroups, group],
        })),
    }),
    {
      storage: createJSONStorage(() => preferenceStorage),
      name: 'olivares.prefs',
      partialize: ({ defaultDensity: _server, ...own }) => own,
      // The persisted blob is untrusted input. Every field the older store already had
      // rehydrates exactly as before; the navigation fields of earlier shells a blob
      // may still carry (the pre-Estate sidebar fold, All areas' `navAreas`) are read
      // and dropped here, so a corrupt or retired value can never reset density or
      // theme, and never folds the navigation.
      merge: (persisted, current) => {
        const p = (persisted ?? {}) as Partial<PreferencesState> & {
          sidebarCollapsed?: unknown
          sidebarChoices?: unknown
          sidebarUnsent?: unknown
          navAreas?: unknown
          reviewed?: unknown
        }
        const {
          navAreas: _areas,
          density,
          densityChosen,
          defaultDensity: _server,
          navCollapsed,
          panelOpen,
          navAll,
          reduceMotion,
          font,
          fontSize,
          moreContrast,
          titleStyle,
          workingFolded,
          finishedShown,
          diffDisplay,
          // Marks of the hashed form were kept here until 1.0: a hash names no path, so
          // they cannot move to the plain marks of stores/reviewed.ts and are left out.
          reviewed: _reviewed,
          sessionsFolder,
          openCockpitFirst,
          showSessionsAs,
          sidebarCollapsed: _collapsed,
          sidebarChoices: _choices,
          sidebarUnsent: _unsent,
          ...rest
        } = p
        // A blob from before the mark holds a density either way: compact is one the person
        // chose, comfortable is what everyone had.
        const chosen = (densityChosen ?? density === 'compact') === true
        const own: Density = density === 'compact' ? 'compact' : 'comfortable'
        // Read again: the server's default can have changed since the page loaded.
        const defaultDensity = readDefaultDensity()
        return {
          ...current,
          ...rest,
          densityChosen: chosen,
          defaultDensity,
          density: chosen ? own : defaultDensity,
          // A blob saved before the setting existed (or holding anything but `true`)
          // keeps full motion; the system preference still applies on its own.
          diffDisplay: {
            layout:
              (diffDisplay as Partial<DiffDisplay> | undefined)?.layout ===
              'unified'
                ? 'unified'
                : 'split',
            wrap:
              (diffDisplay as Partial<DiffDisplay> | undefined)?.wrap !== false,
            whitespace:
              (diffDisplay as Partial<DiffDisplay> | undefined)?.whitespace ===
              true,
          },
          reduceMotion: reduceMotion === true,
          // Anything but one of the fonts is the console's own; anything but one of the
          // sizes is the browser's; anything but `true` is the theme's own contrast.
          font: FONTS.find((f) => f === font) ?? 'default',
          fontSize: FONT_SIZES.find((f) => f === fontSize) ?? 'default',
          moreContrast: moreContrast === true,
          // A stored boolean is the person's choice; anything else is no choice yet.
          panelOpen: typeof panelOpen === 'boolean' ? panelOpen : null,
          navCollapsed: typeof navCollapsed === 'boolean' ? navCollapsed : null,
          // Stored preferences from before the fold keep every place; no stored
          // preferences at all is a new person, who starts with the first ones.
          navAll: persisted ? navAll !== false : current.navAll,
          // Anything but `true` keeps the Working sessions open.
          workingFolded: workingFolded === true,
          // Anything but `true` keeps the finished sessions out of the list.
          finishedShown: finishedShown === true,
          sessionsFolder:
            typeof sessionsFolder === 'string' ? sessionsFolder : null,
          // Anything but `true` opens on the Overview; anything but a shape is cards.
          openCockpitFirst: openCockpitFirst === true,
          showSessionsAs:
            SESSION_SHAPES.find((s) => s === showSessionsAs) ?? 'cards',
          // Anything but one of the engine's styles takes the default.
          titleStyle: TITLE_STYLES.find((s) => s === titleStyle) ?? 'sentence',
        }
      },
    },
  ),
)

// The switches reach <html> once the stored preference is read, and on every change after.
applyAppearance(usePreferencesStore.getState())
usePreferencesStore.subscribe((s, prev) => {
  if (
    s.density !== prev.density ||
    s.reduceMotion !== prev.reduceMotion ||
    s.font !== prev.font ||
    s.fontSize !== prev.fontSize ||
    s.moreContrast !== prev.moreContrast
  )
    applyAppearance(s)
})
