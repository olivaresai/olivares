// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { HTMLAttributes, ReactNode } from 'react'
import { ApiError, NetworkError } from '@/lib/api/errors'
import type { StateSize } from './state-primitives'
import { StateBlock } from './state-block'

/**
 * The cause of a failed read as text for support: the status, the code and the message the
 * engine answered and the request id it logged, or the transport's own sentence. Never the
 * response's details, body or headers, and never a crash's own words: those may hold what is
 * not the person's to paste.
 */
export function errorDetail(error: unknown): string | undefined {
  if (error instanceof ApiError) {
    const line = `${error.status} ${error.code}: ${error.message}`
    return error.requestId ? `${line}\nrequest_id=${error.requestId}` : line
  }
  if (error instanceof NetworkError) return `${error.name}: ${error.message}`
  return undefined
}

/**
 * ForbiddenState — the 403 / insufficient-permission / paywall view. This is
 * deliberately CALM and NEUTRAL (muted lock, never red): a free user or an
 * operator without the right role must read this as "you are not authorized to
 * see this", not as a broken page. Per the product's paywall/permission
 * empty-state pattern, never surface a genuine-error treatment here. Pass
 * `children` to attach an upgrade / request-access CTA.
 */
export interface ForbiddenStateProps extends Omit<
  HTMLAttributes<HTMLDivElement>,
  'title'
> {
  /** Override the default lucide Lock. Rendered in the third tone, never danger. */
  icon?: ReactNode
  title?: ReactNode
  description?: ReactNode
  /** `panel` inside a side panel, a sheet, a card or a table body. */
  size?: StateSize
}

export function ForbiddenState({ children, ...props }: ForbiddenStateProps) {
  return <StateBlock state="no-access" action={children} {...props} />
}
