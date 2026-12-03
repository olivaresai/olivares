// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE APP FRAME: the left navigation on the darker frame, then one raised sheet.
//
//   frame ─┬─ sidebar (248 px, folds to its 60 px rail; from 761 px only, a drawer below)
//          └─ sheet (the canvas, 8 px from the window, raised; its edge an inset hairline)
//               ├─ header bar (52 px: title, the place's pages, search, notifications)
//               ├─ body: main [+ side panel 380 px; 340 px ≤ 1360 px; overlay < 1100 px]
//               └─ status line (28 px: engine, sessions, usage, stops … Stop all, the edition)
//
// DOM order is reading and Tab order: skip link, navigation, top bar, work, status bar.
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { SidePanelHost } from './side-panel'

export function AppFrame({
  sidebar,
  topbar,
  notice,
  statusBar,
  overlays,
  children,
}: {
  /** The one left navigation (sidebar.tsx). */
  sidebar: ReactNode
  topbar: ReactNode
  /** One line above everything in the sheet, only while something needs saying
   *  (engine-offline.tsx). */
  notice?: ReactNode
  /** The thin row under the work that says how things stand (status-bar.tsx). */
  statusBar?: ReactNode
  /** The palette, the navigation drawer and other portalled layers. */
  overlays?: ReactNode
  children: ReactNode
}) {
  const { t } = useTranslation('common')
  return (
    <div
      data-slot="app-frame"
      className="flex h-svh overflow-hidden bg-frame text-text print:block print:h-auto print:overflow-visible"
    >
      {/* WCAG 2.4.1 Bypass Blocks: the first stop on every page skips the navigation and
          the top bar. */}
      <a
        href="#main-content"
        onClick={() => {
          document.getElementById('main-content')?.focus()
        }}
        className="sr-only z-50 rounded-ctl outline-none focus-visible:not-sr-only focus-visible:absolute focus-visible:top-2 focus-visible:left-2 focus-visible:bg-accent focus-visible:px-3 focus-visible:py-2 focus-visible:text-body focus-visible:font-medium focus-visible:text-on-accent focus-ring"
      >
        {t('a11y.skipToContent')}
      </a>
      {sidebar}
      <div
        data-slot="sheet"
        className="my-2 mr-2 flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-panel border-0 bg-canvas shadow-[var(--shadow-raised),inset_0_0_0_1px_var(--line)] max-[760px]:m-0 max-[760px]:rounded-none max-[760px]:pb-14 max-[760px]:shadow-none print:overflow-visible"
      >
        {notice}
        {topbar}
        {/* The body is a ROW: the work, then the panel beside it. Nothing sits below
            the work inside it: `main` is the last element of its column. The status bar
            is the sheet's own last row, under the work and the panel alike. */}
        <div
          data-slot="sheet-body"
          className="relative flex min-h-0 flex-1 print:block"
        >
          {/* THE WORK REGION. `min-h-0` is load-bearing: without it a flex child refuses
              to shrink below its content, so a route that scrolls inside itself would
              grow the shell instead. No padding and no width: the frame of the work is
              the route's choice (page-frames.tsx). */}
          <main
            id="main-content"
            tabIndex={-1}
            className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden outline-none print:overflow-visible"
          >
            {children}
          </main>
          <SidePanelHost />
        </div>
        {statusBar}
      </div>
      {overlays}
    </div>
  )
}
