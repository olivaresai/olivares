// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE QUIET LINE WHERE A TAB OF THE SIDE PANE HAS NOTHING TO SHOW YET: the tab's icon and the
// reason, in one dashed box, the same in Agents, Changes, Files and Preview. A tab with
// nothing in it is one line, never an empty page and never a paragraph.
import type { HTMLAttributes, ReactNode } from 'react'
import { cn } from '@/lib/utils'

export function PaneNote({
  icon,
  children,
  className,
  ...props
}: HTMLAttributes<HTMLParagraphElement> & {
  /** The tab's icon, drawn quiet; decoration only. */
  icon?: ReactNode
}) {
  return (
    <p
      data-slot="pane-note"
      className={cn(
        'flex min-w-0 items-start gap-2 rounded-card border border-dashed border-line px-3 py-2.5 text-caption text-text-2',
        '[&>svg]:mt-px [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-text-3',
        className,
      )}
      {...props}
    >
      {icon}
      <span className="min-w-0 [overflow-wrap:anywhere]">{children}</span>
    </p>
  )
}
