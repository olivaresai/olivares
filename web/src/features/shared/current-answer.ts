// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * THE ANSWER A ROLLUP MAY READ RIGHT NOW: the query's CURRENT successful data, and
 * only while the role may read the source. Anything else is `undefined` — not an
 * empty page — so the rollup marks the half unknown instead of counting nothing:
 *
 *  · not permitted: a query that was read before the permission went is disabled,
 *    but TanStack keeps its last data on the object; showing it would expose rows the
 *    role may no longer read, so the permission is checked here and not only in
 *    `enabled`;
 *  · pending: no answer yet;
 *  · failed after a success: the query keeps the retired data beside `isError`; a
 *    refusal or an outage must not keep painting a figure that is no longer current.
 *
 * It is a predicate over the query object the view already holds, not an
 * availability layer: the view keeps deciding skeletons, hints and exclusions from
 * the same object.
 */
export function currentAnswer<T>(
  permitted: boolean,
  query: { isSuccess: boolean; data: T | undefined },
): T | undefined {
  return permitted && query.isSuccess ? query.data : undefined
}
