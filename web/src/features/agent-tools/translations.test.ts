// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// AI tools and Providers speak each language: a string left as the English copy is a defect
// (for example «Advanced: custom endpoint» in German, Japanese, Spanish and French). The words
// below are the same in English and in that language: names, units, addresses and loanwords
// the language uses as they are.
import { describe, expect, it } from 'vitest'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

type Tree = { [key: string]: string | Tree }

/** Each namespace's locale files, by language. */
function locales(files: Record<string, Tree>): Record<string, Tree> {
  return Object.fromEntries(
    Object.entries(files).map(([path, tree]) => [
      path.replace(/^.*\/(\w+)\.json$/, '$1'),
      tree,
    ]),
  )
}

const NAMESPACES: [string, Record<string, Tree>][] = [
  [
    'agent-tools',
    locales(
      import.meta.glob<Tree>('./i18n/*.json', {
        eager: true,
        import: 'default',
      }),
    ),
  ],
  [
    'providers',
    locales(
      import.meta.glob<Tree>('../providers/i18n/*.json', {
        eager: true,
        import: 'default',
      }),
    ),
  ],
]

const LOCALES = ['es', 'zh', 'ja', 'de', 'ru', 'fr', 'it', 'ko', 'uk', 'pt']

/** Keys whose English text is right in every language: product names, units, a sample address. */
const ANY = [/^kinds\./, /^probe\.latency$/, /^create\.baseURLPlaceholder$/]

/** `<locale>:<key>` whose English text is also that language's word. */
const SAME = new Set([
  'es:create.baseURL',
  'es:detail.endpoint',
  'pt:create.baseURL',
  'pt:detail.endpoint',
  'it:create.baseURL',
  'it:detail.endpoint',
  'it:create.kind',
  'it:detail.title',
  'de:columns.name',
  'de:actions.details',
  'de:create.name',
  'fr:columns.actions',
  'fr:create.namePlaceholder',
  'es:installed.skills',
  'de:installed.skills',
  'fr:installed.skills',
  'pt:installed.skills',
  'de:profiles.details',
  'de:add.name',
  'it:profiles.home',
  'it:add.account',
  'it:bind.profile',
  'it:versions.workspace',
  // Provider key references (the providers catalog took them from the models one).
  'de:keyReferences.columns.name',
  'de:keyReferences.columns.status',
  'de:keyReferences.dialog.name',
  'it:keyReferences.columns.provider',
  'it:keyReferences.kind.workspace',
  'it:keyReferences.dialog.provider',
  // «tokens» is the loanword Spanish and Portuguese use (scripts/i18n-english-copies.mjs keeps
  // «{{value}} tokens» for both).
  'es:runtime.tokens',
  'pt:runtime.tokens',
])

function flat(tree: Tree, prefix = '', out = new Map<string, string>()) {
  for (const [k, v] of Object.entries(tree)) {
    if (typeof v === 'string') out.set(prefix + k, v)
    else flat(v, `${prefix}${k}.`, out)
  }
  return out
}

for (const [ns, files] of NAMESPACES) {
  describe(ns, () => {
    const en = flat(files.en!)
    for (const loc of LOCALES)
      it(`${loc} has no English copy`, () => {
        const lang = flat(files[loc]!)
        const copies = [...en]
          .filter(([key, text]) => lang.get(key) === text)
          .filter(([, text]) => text.length > 3 && /\p{L}/u.test(text))
          .map(([key]) => key)
          .filter((key) => !ANY.some((re) => re.test(key)))
          .filter((key) => !SAME.has(`${loc}:${key}`))
        expect(copies).toEqual([])
      })
  })
}
