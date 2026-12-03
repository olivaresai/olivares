// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * Formats a count from the workspace summary, saying whether it is a FLOOR.
 *
 * ⛔ THE RULE LIVES HERE AND NOT IN THE SIX CALLS. The panel renders the four counts in six
 *    places (four chips and two card headers); written six times, it takes just one being
 *    left un-updated for the same figure to come out honest above and lying below. With a
 *    single function, one mutant kills it in all six.
 *
 * ⛔ AND THE «≥» ONLY IF THE ENGINE SAID SO. `capped === true` is the only gate: `false`,
 *    `undefined` (an engine older than the count cap) or a missing field paint the EXACT number. Putting the
 *    «≥» on a count that is a total is the symmetric error to the one this corrects, and it misleads
 *    just the same — only in the other direction.
 */
export function cuentaConSuelo(
  n: number,
  capped: boolean | undefined,
  formatea: (n: number) => string,
): string {
  return capped === true ? `≥ ${formatea(n)}` : formatea(n)
}
