// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ComponentProps, ElementType } from 'react'
import { cn } from '@/lib/utils'

export type CardTone = 'ok' | 'warn' | 'bad'

// One line in every tone, in the same place, so a card that waits keeps the size of the cards
// beside it. Written out whole: Tailwind emits only a class it reads in the source.
const LINE: Record<CardTone | 'neutral', string> = {
  neutral: 'shadow-[var(--shadow-card)]',
  ok: 'shadow-[0_0_0_1px_color-mix(in_srgb,var(--ok)_60%,transparent)]',
  warn: 'shadow-[0_0_0_1px_color-mix(in_srgb,var(--warn)_60%,transparent)]',
  bad: 'shadow-[0_0_0_1px_color-mix(in_srgb,var(--bad)_60%,transparent)]',
}

/**
 * Card — the panel primitive. A `surface` plate one step above the page inside one line
 * (`--shadow-card`, the strong hairline, with no shadow under it). Its border paints
 * nothing, so forced colors, which remove shadows, still draw its edge. The header is parted
 * from the content by space alone; the footer keeps its hairline. It names itself
 * `data-slot="card"`, so what sits inside (a table) can lie flat. Compose
 * Header / Title / Description / Content / Footer; the header lays out a left title block
 * and right-aligned actions via `justify-between`, so dropping a Button as the last header
 * child just works. Every part starts 16 px from the side, where a table's cells start.
 *
 * `tone` is a card whose line says its state: `ok` passed, `warn` waits for a person or nears a
 * limit, `bad` failed. The words inside say it too.
 *
 * `interactive` is a card that opens something (a session tile): its line darkens under the
 * pointer, and it wears the focus ring while its link has focus. It never lifts, and a tone
 * keeps its color. The caller stretches that one link over the card (`after:absolute
 * after:inset-0`). The line changes in the fast step, which is 0 under reduced motion.
 */
export function Card({
  interactive = false,
  tone,
  className,
  ...props
}: ComponentProps<'div'> & { interactive?: boolean; tone?: CardTone }) {
  return (
    <div
      data-slot="card"
      data-interactive={interactive ? '' : undefined}
      data-tone={tone}
      className={cn(
        'rounded-card border border-transparent bg-surface',
        LINE[tone ?? 'neutral'],
        interactive && 'relative focus-within-ring',
        interactive &&
          !tone &&
          'transition-shadow duration-fast hover:shadow-[0_0_0_1px_color-mix(in_srgb,var(--line-strong),var(--text)_12%)]',
        className,
      )}
      {...props}
    />
  )
}

export function CardHeader({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-header"
      className={cn(
        'flex items-start justify-between gap-3 px-4 py-3',
        className,
      )}
      {...props}
    />
  )
}

/**
 * CardTitle — a section heading, a step under the page's own title. Renders an `<h2>` by
 * DEFAULT: a card title
 * sits directly under the page `<h1>` (PageHeader / IntelPage), so h2 keeps the
 * heading outline gap-free (h1 → h2) instead of the old h3 that skipped a level.
 * Pass `as` to override for genuinely nested sections (e.g. `as="h3"` for a card
 * inside an already-h2 section, or `as="p"` for a non-heading label card).
 */
export function CardTitle({
  as: Tag = 'h2',
  className,
  ...props
}: { as?: ElementType } & ComponentProps<'h2'>) {
  return (
    <Tag className={cn('text-body-l font-semibold', className)} {...props} />
  )
}

export function CardDescription({ className, ...props }: ComponentProps<'p'>) {
  return <p className={cn('text-caption text-text-3', className)} {...props} />
}

/** Under a header the content starts at the header's padding rather than adding its own,
 *  so a header alone, or one over a flush table, keeps the space below it. */
export function CardContent({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      className={cn('px-4 py-3 [[data-slot=card-header]+&]:pt-0', className)}
      {...props}
    />
  )
}

export function CardFooter({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      className={cn(
        'flex items-center gap-2 border-t border-border px-4 py-3',
        className,
      )}
      {...props}
    />
  )
}
