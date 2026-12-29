// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LEFT NAVIGATION'S ROW AND THE NAME OF ITS GROUPS, drawn once: the places (sidebar.tsx) and
// the sections of Settings (settings-section-navigation.tsx) are the same list.
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

/** One state layer: hover, pressed, current. The current row takes the neutral tone step and the
 * full ink at the same weight, so no row changes its width, and the bar says its name beside it.
 * Nothing scales or moves when pressed. 44 px on a phone. */
export const NAV_ROW = cn(
  'relative flex min-h-[34px] min-w-0 items-center gap-2.5 rounded-ctl px-[9px] py-1.5 text-left text-body font-medium text-text-2',
  'hover:bg-hover hover:text-text active:bg-[var(--pressed)] focus-ring',
  'aria-[current=page]:bg-active aria-[current=page]:text-text',
  'max-[760px]:min-h-11',
)

/** The row's icon: quiet at rest, in the row's own ink on the current one. */
export const NAV_ICON =
  '[&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-text-3 aria-[current=page]:[&>svg]:text-text'

/** Folded to its icons: a 40 px square in the middle of the rail. */
export const NAV_FOLDED = 'mx-auto size-10 justify-center px-0'

/** The name of a group; folded, a line stands in its place and only a screen reader hears it. */
export function NavGroup({
  folded = false,
  children,
}: {
  folded?: boolean
  children: ReactNode
}) {
  return folded ? (
    <h2 className="mx-auto my-2 w-6 border-t border-line">
      <span className="sr-only">{children}</span>
    </h2>
  ) : (
    <h2 className="px-[9px] pt-3.5 pb-[5px] text-overline font-medium text-text-3">
      {children}
    </h2>
  )
}
