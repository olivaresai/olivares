// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { formatMicroUsd } from '@/lib/format'

/**
 * WHO WORKS FOR THIS SESSION, ONE LINE EACH, the same for an agent of its own tool and for a
 * session it delegated to: the mark, the name, the model, what it does now (or what came of
 * it), how it stands with its time, and its cost. What its tool did not report is left out.
 * What it does now gives way first, the name last. The caller owns the row: a link to a
 * session, a button to an agent, a line that unfolds.
 */
export function AgentLine({
  mark,
  name,
  nameHint,
  model,
  now,
  facts,
  state,
  costMicroUsd,
}: {
  mark: ReactNode
  name: string
  /** The hover of the name, where it is not the name itself. */
  nameHint?: string
  model?: string | null
  now?: string | null
  facts?: ReactNode
  state?: ReactNode
  costMicroUsd?: number | null
}) {
  return (
    <>
      {mark}
      <span
        className="max-w-[60%] min-w-[8ch] shrink-0 truncate font-medium text-text"
        title={nameHint ?? name}
      >
        {name}
      </span>
      {model ? (
        <span className="hidden shrink-0 text-text-3 sm:inline">{model}</span>
      ) : null}
      <span
        data-slot="agent-now"
        className="min-w-0 flex-1 truncate text-text-2"
        title={now ?? undefined}
      >
        {now}
      </span>
      {facts}
      {state}
      {costMicroUsd != null ? (
        <span
          data-slot="agent-cost"
          className="shrink-0 tabular-nums text-text-2"
        >
          {formatMicroUsd(costMicroUsd)}
        </span>
      ) : null}
    </>
  )
}
