// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE BOX OF THE OVERVIEW: a region named by its own heading, on one card, with the way to its
// page at the end of the heading's line. Every box of the page is this one, so the page has one
// card, one heading size and one place where a link stands, and no box holds a second card.
import { useId, type ComponentProps, type ReactNode } from 'react'
import { ArrowRight } from 'lucide-react'
import { AppLink } from '@/components/ui/app-link'
import {
  Card,
  CardDescription,
  CardHeader,
  CardTitle,
  type CardTone,
} from '@/components/ui/card'
import { cn } from '@/lib/utils'

export function HomeBox({
  title,
  headingId,
  count,
  sub,
  end,
  tone,
  children,
  ...section
}: Omit<ComponentProps<'section'>, 'title'> & {
  title: string
  /** The heading's id, where something else on the page names it. */
  headingId?: string
  /** How many the box holds, right after its title. */
  count?: ReactNode
  /** One line under the title. */
  sub?: ReactNode
  /** The box's way on, or its one control, at the end of the heading's line. */
  end?: ReactNode
  /** The card's line: a box that waits for the person says so in words too. */
  tone?: CardTone
}) {
  const ownId = useId()
  const id = headingId ?? ownId
  return (
    <section aria-labelledby={id} {...section}>
      <Card tone={tone} className="min-w-0 overflow-hidden">
        <CardHeader>
          <div className="min-w-0">
            <div className="flex items-baseline gap-2">
              <CardTitle id={id}>{title}</CardTitle>
              {count}
            </div>
            {sub ? <CardDescription>{sub}</CardDescription> : null}
          </div>
          {end}
        </CardHeader>
        {children}
      </Card>
    </section>
  )
}

/** The way from a box to the page that holds the whole of it. */
export function HomeBoxLink({
  href,
  children,
  ...anchor
}: ComponentProps<typeof AppLink>) {
  return (
    <span className="shrink-0 text-caption text-text-2 hover:text-text">
      <AppLink
        href={href}
        {...anchor}
        className="inline-flex min-h-6 items-center gap-1 rounded-sm outline-none hover:underline focus-ring"
      >
        {children}
        <ArrowRight aria-hidden className="size-3.5" />
      </AppLink>
    </span>
  )
}

/** The rows of a box, on the box's own card: hairlines between them and none above the first. */
export function HomeRows({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="boxed-list"
      className={cn(
        'min-w-0 [&>[data-slot=boxed-list-row]:first-child]:border-t-0',
        className,
      )}
      {...props}
    />
  )
}
