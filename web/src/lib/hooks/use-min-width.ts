// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useEffect, useState } from 'react'

/**
 * True while the viewport is at least `px` wide. The same shape as `useIsPhone`, for the
 * places where BEHAVIOUR (not only layout) changes with the width — a tab list that is a
 * vertical list on a wide screen and a scrolling strip on a narrow one moves its focus with
 * different arrow keys, which CSS alone cannot change.
 */
export function useMinWidth(px: number): boolean {
  return useMediaQuery(`(min-width: ${px}px)`)
}

/** True while the viewport is at most `px` wide. Without `matchMedia` it answers false: everything shows. */
export function useMaxWidth(px: number): boolean {
  return useMediaQuery(`(max-width: ${px}px)`)
}

/** True while the viewport is at most `px` high: a phone on its side, a very short window. */
export function useMaxHeight(px: number): boolean {
  return useMediaQuery(`(max-height: ${px}px)`)
}

function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(
    () =>
      typeof window !== 'undefined' &&
      typeof window.matchMedia === 'function' &&
      window.matchMedia(query).matches,
  )
  useEffect(() => {
    if (
      typeof window === 'undefined' ||
      typeof window.matchMedia !== 'function'
    )
      return
    const list = window.matchMedia(query)
    const sync = () => setMatches(list.matches)
    sync()
    list.addEventListener('change', sync)
    return () => list.removeEventListener('change', sync)
  }, [query])
  return matches
}
