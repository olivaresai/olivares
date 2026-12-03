// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Registers the `attestation` i18n namespace. Imported by the view (so the
// strings are present when the lazy chunk loads) and by the tests. Languages:
// en/es since zh/ja/de/ru/fr added in (console multilingual), then it and ko.
import { registerTranslations } from '@/lib/i18n'
import en from './en.json'

// English is bundled; the active language's dictionary is fetched when this chunk loads, so the
// chunk carries one language, not eleven. Awaited: no view renders before its words.
await registerTranslations(
  'attestation',
  { en },
  import.meta.glob<string>(['./*.json', '!./en.json'], {
    query: '?url',
    import: 'default',
    eager: true,
  }),
)

export { en }
