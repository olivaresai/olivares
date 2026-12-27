// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useLayoutEffect, useRef, useState } from 'react'

const FOCUSABLE =
  'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), summary, [tabindex]:not([tabindex="-1"])'

/**
 * A page that is longer than the window and holds nothing to focus cannot be read to the
 * end with a keyboard (WCAG 2.1.1): the box that scrolls becomes a named tab stop then, and
 * only then, so no other page gains a stop. The name is the page's own heading.
 */
export function usePageScrollStop() {
  const ref = useRef<HTMLDivElement>(null)
  const [stop, setStop] = useState<{ label: string | undefined } | null>(null)
  useLayoutEffect(() => {
    const page = ref.current
    if (!page) return
    const measure = () => {
      const needed =
        page.scrollHeight > page.clientHeight + 1 &&
        !page.querySelector(FOCUSABLE)
      const label = page.querySelector('h1')?.textContent?.trim() || undefined
      setStop((prev) =>
        !needed ? null : prev && prev.label === label ? prev : { label },
      )
    }
    measure()
    // The page's content, not its box, is what grows when the data arrives.
    const observer = new ResizeObserver(measure)
    observer.observe(page)
    if (page.firstElementChild) observer.observe(page.firstElementChild)
    return () => observer.disconnect()
  }, [])
  return {
    ref,
    ...(stop && {
      tabIndex: 0,
      // A region needs a name; without a heading the stop alone still scrolls.
      role: stop.label ? 'region' : undefined,
      'aria-label': stop.label,
    }),
  }
}
