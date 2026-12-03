// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A read the console cannot finish (a cursor that repeats, a page that does not advance, a response
// with no session) throws an InvariantError. It carries a CODE, never a sentence: a sentence thrown
// here would be English on the screen of every member that sees `error.message`. A screen that shows
// the reason of a failed step reads it through `reasonOf`.

export class InvariantError extends Error {
  readonly code: string

  constructor(code: string) {
    super(code)
    this.name = 'InvariantError'
    this.code = code
  }
}

/**
 * The reason to show a person for a failed step: an invariant of the console in their language
 * (the list could not be completed), any other Error as it came (the engine's own words), and the
 * fallback for what is not an Error.
 */
export function reasonOf(
  error: unknown,
  t: (key: string) => string,
  fallback: string,
): string {
  if (error instanceof InvariantError) return t('common:errors.incomplete')
  return error instanceof Error ? error.message : fallback
}
