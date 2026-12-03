// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
//
// Registers the `dictation` i18n namespace: the composer's microphone.
import { registerTranslations } from '@/lib/i18n'
import en from './en.json'

// English is bundled; the active language's dictionary is fetched when this chunk loads, so the
// chunk carries one language, not eleven. Awaited: no view renders before its words.
await registerTranslations(
  'dictation',
  { en },
  import.meta.glob<string>(['./*.json', '!./en.json'], {
    query: '?url',
    import: 'default',
    eager: true,
  }),
)

export { en }
