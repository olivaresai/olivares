// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE FIGURES STRIP: the headline numbers a view leads with (total spend, pass rate, open
// findings…). One strip on a surface above the page, with the card shadow and no outline,
// whose cells are split by hairlines, not a card per number: a label in the second tone,
// the figure in the display face, one comparison line.
// The cells wrap as the width shrinks, and the hairlines follow them; from 761 to 960 px, where
// the sidebar is the rail, they go two per row; `columns={2}` keeps two columns at every width instead (a side column, and the phone, where four figures would
// otherwise take four rows). A cell with an `href` is one link to the page its figure comes
// from, the whole cell its target.
//
// The names are the ones the views already import (`StatGrid`, `MetricStat`, through
// `@/features/_intel`), so every view that had a row of number cards now draws this strip.
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { AppLink } from './app-link'

/** The strip: each cell draws its end and bottom hairline, and the strip clips the last
 *  column's and the last row's against its own edge. */
export function StatGrid({
  children,
  columns,
  className,
}: {
  children: ReactNode
  /** Two columns at every width, rather than as many 11rem cells as fit. */
  columns?: 2
  className?: string
}) {
  return (
    <div
      data-slot="figures"
      className={cn(
        'overflow-hidden rounded-card bg-surface shadow-[var(--shadow-card)]',
        className,
      )}
    >
      <div
        className={cn(
          '-me-px -mb-px grid',
          columns === 2
            ? 'grid-cols-2'
            : // From 761 to 960 px the sidebar is the rail and the figures go two per row
              // ( V13); elsewhere as many 11rem cells as fit.
              'grid-cols-[repeat(auto-fit,minmax(11rem,1fr))] min-[761px]:max-[960px]:grid-cols-2',
        )}
      >
        {children}
      </div>
    </div>
  )
}

export interface MetricStatProps {
  label: ReactNode
  value: ReactNode
  /** The one comparison line under the figure (units, period, against what). */
  caption?: ReactNode
  /** A small icon before the label; the label carries the meaning. */
  icon?: ReactNode
  /** A trend node at the bottom of the cell (e.g. a <Sparkline/>). */
  trend?: ReactNode
  /** Right-aligned slot next to the label (e.g. a badge). */
  aside?: ReactNode
  /** Tone tints the figure (used sparingly — e.g. a budget over its limit). */
  tone?: 'default' | 'success' | 'warning' | 'danger'
  /** `compact` for a narrow side column: a smaller figure and padding. */
  density?: 'default' | 'compact'
  /** The console page the figure comes from: the cell becomes one link named by all
   *  its visible text. Nothing inside the cell may then be interactive. */
  href?: string
  className?: string
}

const VALUE_TONE: Record<NonNullable<MetricStatProps['tone']>, string> = {
  default: 'text-foreground',
  success: 'text-success',
  warning: 'text-warning',
  danger: 'text-danger',
}

export function MetricStat({
  label,
  value,
  caption,
  icon,
  trend,
  aside,
  tone = 'default',
  density = 'default',
  href,
  className,
}: MetricStatProps) {
  const compact = density === 'compact'
  const cell = cn(
    'flex min-w-0 flex-col gap-1 border-e border-b border-line',
    compact ? 'px-3 py-2.5' : 'px-4.5 pt-4 pb-4',
    // The shared state layers; the focus ring is drawn inside, as the strip clips its edge.
    href &&
      'transition-colors duration-fast hover:bg-hover active:bg-[var(--pressed)] focus-ring',
    className,
  )
  const body = (
    <>
      <div className="flex items-start justify-between gap-2">
        <span className="flex min-w-0 items-center gap-1.5 text-caption text-text-2">
          {/* The label carries the meaning: the icon is decoration (WCAG 1.1.1). */}
          {icon ? (
            <span className="flex shrink-0 [&_svg]:size-3.5" aria-hidden>
              {icon}
            </span>
          ) : null}
          {label}
        </span>
        {aside}
      </div>
      <span
        className={cn(
          'font-display tabular-nums',
          compact ? 'text-heading font-semibold' : 'text-display',
          VALUE_TONE[tone],
        )}
      >
        {value}
      </span>
      {caption ? (
        <span className="min-w-0 text-caption text-balance text-text-3">
          {caption}
        </span>
      ) : null}
      {trend ? <div className="mt-auto pt-1">{trend}</div> : null}
    </>
  )
  if (href)
    return (
      <AppLink
        href={href}
        data-slot="figure"
        // Keep the caption and any badge in the native link name too: voice control
        // must be able to address the link by the words visible anywhere in the cell.
        className={cell}
      >
        {body}
      </AppLink>
    )
  return (
    <div data-slot="figure" className={cell}>
      {body}
    </div>
  )
}
