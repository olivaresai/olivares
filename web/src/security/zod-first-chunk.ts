// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Zod probes whether it may compile validators with `new Function` the first time a schema object is built, unless
// `jitless` is set (zod-jitless.ts, the first import of main.tsx). Under the console's CSP that probe is
// a Trusted Types violation on every page load. Being first in main.tsx is not enough: a module is evaluated after
// everything it imports, and the bundler may put modules that build schemas at import time into the shared chunk
// that holds Zod, which the entry imports and evaluates before its own body. That is what the licensed console's
// build did (its `schemas-*.js` chunk). This group gives Zod and the module that configures it a chunk of their own,
// so the configuration runs right after Zod's code and before any chunk that can build a schema.

/** The package Zod itself, in a plain or a pnpm node_modules layout; not a package that only names it. */
const ZOD = /[\\/]node_modules[\\/]zod[\\/]/
const JITLESS = /[\\/]src[\\/]security[\\/]zod-jitless\.ts$/

export const zodFirstChunk = {
  name: 'zod',
  test: (id: string) => ZOD.test(id) || JITLESS.test(id),
  priority: 100,
}
