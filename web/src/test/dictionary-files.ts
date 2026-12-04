// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Lazy dictionary table for tests: loaded only on the first fetch() for a non-English
// dictionary URL, so English-only test files never parse or construct this map.
export const dictionaries = import.meta.glob<string>(
  [
    '../lib/i18n/locales/*/*.json',
    '../features/**/i18n/*.json',
    '../features/*/i18n/*/nav.json',
  ],
  { query: '?raw', import: 'default' },
)
