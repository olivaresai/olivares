// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Non-English foundation and edition-nav dictionary URLs live in this lazy module so the
// startup graph and English-only tests never load or transform them until another language
// is actually requested.
export const dictionaryUrls = import.meta.glob<string>(
  ['./locales/*/*.json', '!./locales/en/*.json'],
  { query: '?url', import: 'default', eager: true },
)

export const editionNavUrls = import.meta.glob<string>(
  ['../../features/*/i18n/*/nav.json', '!../../features/*/i18n/en/nav.json'],
  { query: '?url', import: 'default', eager: true },
)
