// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { HTMLAttributes, ReactNode } from 'react'
import { StateBlock } from './state-block'
import type { StateSize } from './state-primitives'
export * from './state-primitives'

/**
 * EmptyState — the calm "nothing here yet" placeholder for a list, table, or panel
 * that has no rows (a fresh deployment, a filtered view with no matches). This is NOT
 * an error — it must read as expected and unalarming (use the error state for failures,
 * and ForbiddenState for permission/paywall views).
 *
 * ⛔ `description` IS REQUIRED, AND THAT IS THE POINT.
 *
 *    An earlier review measured the console's 300 `<EmptyState>` call sites and found
 *    94 that carried neither a description nor an action; re-measured here with
 *    `src/test/empty-state-census.ts` the true figure was **100**, because six more
 *    passed `description=""` and a census that only asks "is the prop present" counts
 *    those as described. A title saying "no data" and nothing telling the operator
 *    what the surface will hold is the reported defect, stated as a number.
 *
 *    All 100 are fixed, and this type is what keeps them fixed. A census would find
 *    the 101st the day after someone writes it; a REQUIRED prop cannot be written
 *    past, because TypeScript demands a required property be present even when its
 *    type admits `undefined` — and `NonNullable<ReactNode>` closes the
 *    `description={undefined}` door as well. `tsc -b`, which every build and every
 *    `task test:web` already runs, IS the gate. The census stays as the SECOND
 *    instrument: the compiler cannot see that a description is the empty string, and
 *    it cannot count how many empty states offer an action.
 *
 *    The cost is stated rather than discovered: an `<EmptyState>` written without a
 *    description gets a compile error, and the error IS the requirement.
 *
 * ⛔ ONE PRIMARY ACTION, and `secondaryAction` is deliberately quieter. An empty state
 *    that offers three equal buttons has not decided what the operator should do next,
 *    which is the same defect as offering none.
 */

interface EmptyStateBase extends Omit<HTMLAttributes<HTMLDivElement>, 'title'> {
  title: ReactNode
  /**
   * ONE sentence: what this surface will show, and — when there is nothing to
   * click — why there is nothing here yet. Required; see the note above.
   */
  description: NonNullable<ReactNode>
}

/**
 * ⛔ AND THE OTHER HALF OF THE RULE: SOME SURFACES ARE EMPTY BECAUSE NOTHING IS WRONG.
 *
 *    "One sentence and the next action" is written for a surface that is empty because
 *    work has not been done yet. An approvals queue with nothing in it, a policy with
 *    no drift, a kill switch never pulled, an identity plane with no leavers — those
 *    are the good state, and manufacturing a button for them invents work the operator
 *    does not owe. Measured on the seeded estate: four of the ten empty states with no
 *    action are exactly this, and the rest of the bar still applies to them — one
 *    sentence, no grey panel with a large icon.
 *
 *    `quiet` is that state, and the type is what keeps it honest: a quiet state CANNOT
 *    carry an action. It is a compile error, not a review comment.
 */
type QuietProps =
  | {
      quiet: true
      action?: never
      secondaryAction?: never
      icon?: never
      size?: never
      heading?: never
    }
  | {
      quiet?: false
      /** `panel` inside a side panel, a sheet, a card or a table body. */
      size?: StateSize
      /** The title's heading level, for a state that fills a region and is the only
       *  thing naming it (a page's first run). Without it the title is a paragraph, as
       *  inside a list, a table or a panel whose own heading already names the place. */
      heading?: 2 | 3
      /** The place's own icon, drawn inside the 48 px tile. A generic one stands in
       *  when the place gives none. */
      icon?: ReactNode
      /** The single primary CTA (typically a <Button>), below the description,
       *  drawn as a pill. */
      action?: ReactNode
      /** An optional quieter alternative beside it — "Learn more", "Clear the
       *  filter". Never a second way to do the same thing. */
      secondaryAction?: ReactNode
    }

export type EmptyStateProps = EmptyStateBase & QuietProps

/** Compatibility entry point; StateBlock owns the rendering. */
export function EmptyState(props: EmptyStateProps) {
  return <StateBlock state="empty" {...props} data-slot="empty-state" />
}
