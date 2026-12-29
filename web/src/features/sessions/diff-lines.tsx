// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { Well } from '@/components/ui/well'
import { cn } from '@/lib/utils'
import type { ConversationItem } from './conversation-frames'

/**
 * An edit's lines, in the well code stands in: each with its sign and its color, and its
 * number where the tool said where the edit is (a tool that did not leaves the column out).
 * `@` stands where unchanged lines were left out, a line across the well.
 * The numbers are drawn, not written: a selection, a copy and a find in the page read only the
 * code. Whole, the lines scroll sideways; the excerpt under a call cuts each at the edge.
 */
export function DiffLines({
  diff,
  label,
  whole = false,
  className,
  ...props
}: {
  diff: NonNullable<ConversationItem['toolDiff']>
  label: string
  whole?: boolean
  className?: string
  'data-testid'?: string
}) {
  return (
    <Well label={label} className={className} {...props}>
      {diff.lines.map((line, i) =>
        line === '@' ? (
          <div key={i} aria-hidden className="-mx-2.75 my-1 h-px bg-line" />
        ) : (
          <div
            key={i}
            className={cn(
              // To the well's own edges, past its padding.
              '-mx-2.75 flex gap-2 px-2.75',
              whole && 'w-max min-w-[calc(100%+1.375rem)]',
              line[0] === '+' && 'bg-success-soft text-success',
              line[0] === '-' && 'bg-danger-soft text-danger',
            )}
          >
            {diff.numbers ? (
              <span
                aria-hidden
                data-line={diff.numbers[i] ?? ''}
                className={cn(
                  'min-w-[3ch] shrink-0 text-right tabular-nums select-none before:content-[attr(data-line)]',
                  line[0] === ' ' && 'text-text-3',
                )}
              />
            ) : null}
            <span className="w-2 shrink-0 select-none">
              {line[0] === ' ' ? '' : line[0]}
            </span>
            <span className={cn(!whole && 'min-w-0 truncate whitespace-pre')}>
              {line.slice(1)}
            </span>
          </div>
        ),
      )}
    </Well>
  )
}

/** «+3 −2»: the lines an edit added and removed, each count only where there is one. */
export function DiffCounts({
  diff,
}: {
  diff: Pick<NonNullable<ConversationItem['toolDiff']>, 'added' | 'removed'>
}) {
  return (
    <>
      {diff.added > 0 ? (
        <span className="shrink-0 tabular-nums text-success">
          +{diff.added}
        </span>
      ) : null}
      {diff.removed > 0 ? (
        <span className="shrink-0 tabular-nums text-danger">
          −{diff.removed}
        </span>
      ) : null}
    </>
  )
}
