// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The API paths of the sidebar break after a slash. A browser sees no place to break in «/v1/console/activation/apply»,
// so in the sidebar it cut the path in the middle of a word. This is a Starlight route middleware: it runs after
// starlight-openapi, which adds those links to the sidebar.

/** A place to break a line, with no width: it changes no letter of the path. */
const BREAK = '\u200b'

/** The same entries, with a place to break after each slash of a path but the first and the last. */
export const withBreaks = (entries) =>
  entries.map((entry) => {
    if (entry.type === 'group') return { ...entry, entries: withBreaks(entry.entries) }
    return entry.label.startsWith('/') ? { ...entry, label: entry.label.replace(/(?<=.\/)(?=.)/gu, BREAK) } : entry
  })

export const onRequest = ({ locals }) => {
  locals.starlightRoute.sidebar = withBreaks(locals.starlightRoute.sidebar)
}
