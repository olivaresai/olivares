// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * The cache scope of one authority boundary on the sessions plane: the observed pages (the
 * rail, Business's fleet grid) hang under it, and it is a prefix of every key under it, so
 * cancelling and removing the boundary that left is one call (`useAuthBoundary`).
 *
 * It lives here, below the features, because the boundary hook that clears it is in this
 * folder and the sessions feature that builds its keys on it imports from lib, never the
 * other way round. `epoch` is the opaque number `useAuthBoundary` derives for one
 * (principal, tenant, credential generation), never a user id, a session id or a token.
 */
export const sessionsBoundaryScope = (tenant: string | null, epoch: number) =>
  ['sessions', tenant, 'b', epoch] as const

/** The cache scope of one authority boundary on the agentops plane. */
export const agentOpsBoundaryScope = (tenant: string | null, epoch: number) =>
  ['agentops', tenant, 'b', epoch] as const
