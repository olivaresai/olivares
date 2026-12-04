// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { ApiError } from '@/lib/api/errors'

/** The engine's refusal of a session start until the person signs in to their own account
 * (409 `sign_in_required`, sessions provider_profile_access.go). */
export function isSignInRequired(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'sign_in_required'
}
