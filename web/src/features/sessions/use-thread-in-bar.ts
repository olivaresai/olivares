// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useMinWidth } from '@/lib/hooks/use-min-width'
import type { SessionAddress } from './session-address'
import type { SessionResolution } from './use-session-resolution'

/** Below this width the console's bar wraps and has no room for a session's title. */
const BAR_FITS_A_THREAD_PX = 761

/**
 * Whether the console's bar is the header of the session on screen: one session is open, in
 * front of the list and with no other beside it, and the bar has room for its name. The list's
 * header asks it too, to give the bar up to that session.
 */
export function useThreadInBar(
  address: Pick<SessionAddress, 'pane' | 'beside'>,
  resolution: Pick<SessionResolution, 'target'>,
  beside: Pick<SessionResolution, 'target'> | undefined,
): boolean {
  const roomy = useMinWidth(BAR_FITS_A_THREAD_PX)
  return (
    roomy &&
    !!resolution.target &&
    address.pane !== 'rail' &&
    !(address.beside && beside?.target)
  )
}
