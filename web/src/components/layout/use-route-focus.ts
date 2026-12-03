// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// FOCUS AFTER NAVIGATION (WCAG 2.4.3). A single-page console loads no document, so after a
// person chooses a place with the keyboard or a screen reader, focus would stay on the link
// they pressed, now in front of a page they have not been told about. When the path changes
// and focus is still on the page chrome (nothing, or the left navigation, the top bar or the
// phone bar), it moves to the work region, which announces itself. A page that put focus in
// its own field (the composer) keeps it. The phone drawer returns focus itself on close.
//
// A PATH THE CONSOLE REACHES BY ITSELF while a fresh page settles is no navigation of the
// person's: `/` redirects to the start page after the shell has drawn. Until they press a key or
// a pointer on this page, focus stays on the document, where a fresh page keeps it, so their
// first Tab still reaches the skip link (WCAG 2.4.1; it reached the first control of the page
// instead). Focus on the chrome is always a navigation they made.
import { useEffect, useRef } from 'react'

let acted = false
if (typeof window !== 'undefined') {
  const mark = () => {
    acted = true
    window.removeEventListener('keydown', mark, true)
    window.removeEventListener('pointerdown', mark, true)
  }
  window.addEventListener('keydown', mark, true)
  window.addEventListener('pointerdown', mark, true)
}

const CHROME =
  '[data-slot="sidebar"], [data-slot="topbar"], [data-slot="phone-navigation"]'

/** Puts focus on the work region (app-frame.tsx), without scrolling. */
export function focusPage() {
  document.getElementById('main-content')?.focus({ preventScroll: true })
}

export function useRouteFocus(pathname: string) {
  const previous = useRef(pathname)
  useEffect(() => {
    if (previous.current === pathname) return
    previous.current = pathname
    const active = document.activeElement
    if (!active || active === document.body) {
      if (!acted) return
    } else if (!active.closest(CHROME)) return
    focusPage()
  }, [pathname])
}
