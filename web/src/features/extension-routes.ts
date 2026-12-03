// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// The route witnesses of the composed editions, as data only. Playwright and the other Node readers
// import them from here, never from ./extensions.ts: in the Business console that module is the whole
// composition (views, i18n, JSON catalogs) and Node cannot load it without the app's bundler.
export const EXTENSION_ROUTES: readonly {
  id: string
  path: string
  heading: string
}[] = Object.freeze([])

/** Independent witnesses for anonymous route, capture and accessibility coverage. */
export const ANONYMOUS_EXTENSION_ROUTES: readonly {
  readonly id: string
  readonly path: string
  readonly heading: string
}[] = Object.freeze([])
