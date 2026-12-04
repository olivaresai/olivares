// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Area 4949, V8 (WCAG 3.3.1 and 3.3.3): a field's error says what is wrong AND what to do, in the
// same announcement. `Field` takes a `fix` line for that. This reads every file of the console and
// holds that the places that draw a field error pass one: a `<Field>` that has an `error`, every
// `<FieldError>` and the references editor of the handoff dialogs. It uses the empty-state census's
// scanner, so a tag it cannot parse is reported, never skipped.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { LANGUAGE_CODES } from '@/lib/i18n'
import common from '@/lib/i18n/locales/en/common.json'
import {
  endOfOpeningTag,
  stripComments,
  topLevelProps,
  walk,
} from '@/test/empty-state-census'
import { floorFor, HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'

// The elements that draw an error under a field, and the prop that carries it.
const DRAWERS = [
  { tag: 'Field', needs: 'error' },
  { tag: 'FieldError', needs: null },
  { tag: 'ReferenceEditor', needs: 'error' },
] as const

interface Site {
  where: string
  tag: string
  props: string[]
}

const files = walk('src').filter(
  (f) => !f.endsWith('.test.tsx') && !f.endsWith('/ui/field.tsx'),
)
const sources = new Map(
  files.map((f) => [f, stripComments(readFileSync(f, 'utf8'))]),
)

const sites: Site[] = []
const unparsed: string[] = []
for (const [file, src] of sources) {
  for (const { tag } of DRAWERS) {
    const re = new RegExp(`<${tag}(?=[\\s/>])`, 'g')
    let m: RegExpExecArray | null
    while ((m = re.exec(src)) !== null) {
      const where = `${file}:${src.slice(0, m.index).split('\n').length}`
      const end = endOfOpeningTag(src, m.index)
      if (end === -1) {
        unparsed.push(where)
        continue
      }
      const attrs = src.slice(m.index + tag.length + 1, end - 1)
      sites.push({ where, tag, props: topLevelProps(attrs) })
    }
  }
}

describe('a field error says what to do (V8)', () => {
  it('parses every element it finds, and finds the callers', () => {
    expect(unparsed).toEqual([])
    expect(sites.filter((s) => s.tag === 'Field').length).toBeGreaterThan(100)
  })

  it('gives every field that has an error a fix line under it', () => {
    const bare = sites.filter((s) => {
      const rule = DRAWERS.find((d) => d.tag === s.tag)
      if (rule?.needs && !s.props.includes(rule.needs)) return false
      return !s.props.includes('fix')
    })
    expect(bare.map((s) => `${s.where} <${s.tag}>`)).toEqual([])
  })

  it('writes the shared fix lines in the dictionary the callers name', () => {
    const named = new Set<string>()
    for (const src of sources.values())
      for (const m of src.matchAll(/t\(\s*'common:fix\.([A-Za-z]+)'/g))
        named.add(m[1])
    const held = Object.keys(
      (common as { fix?: Record<string, string> }).fix ?? {},
    )
    expect([...named].sort().filter((k) => !held.includes(k))).toEqual([])
    expect(named.size).toBeGreaterThan(3)
  })
})

// A census of keys cannot see a value: a fix that is "" draws nothing, so the person who reads that
// language gets an error with no step. Every fix line is held in every language, by value.
type Dictionary = { [key: string]: string | Dictionary }

const leaves = (d: Dictionary, prefix = ''): [string, unknown][] =>
  Object.entries(d).flatMap(([k, v]) =>
    typeof v === 'object' && v !== null
      ? leaves(v, `${prefix}${k}.`)
      : [[`${prefix}${k}`, v] as [string, unknown]],
  )
const isFix = (key: string) => key.startsWith('fix.') || /Fix$/.test(key)
const readLeaves = (file: string) =>
  leaves(JSON.parse(readFileSync(file, 'utf8')) as Dictionary)
// A feature keeps `i18n/<language>.json`; the foundation keeps `locales/<language>/*.json`.
const inLanguage = (english: string, lang: string) =>
  english.includes('/locales/en/')
    ? english.replace('/locales/en/', `/locales/${lang}/`)
    : english.replace(/\/en\.json$/, `/${lang}.json`)

describe('a fix line is said in every language (V8)', () => {
  const dictionaries = [
    ...walk('src/features', ['en.json']).filter((f) => f.includes('/i18n/')),
    ...walk('src/lib/i18n/locales/en', ['.json']),
  ]

  it('finds the fix lines and the 11 languages', () => {
    expect(LANGUAGE_CODES).toHaveLength(11)
    const held = dictionaries.flatMap((f) =>
      readLeaves(f).filter(([k]) => isFix(k)),
    )
    // The exported Community tree keeps 44 of the 74 fix keys; the rest sit in edition folders.
    expect(held.length).toBeGreaterThan(floorFor(50, 30))
  })

  it('holds a non-empty fix line in every language', () => {
    const empty: string[] = []
    for (const english of dictionaries) {
      const keys = readLeaves(english)
        .map(([k]) => k)
        .filter(isFix)
      for (const lang of LANGUAGE_CODES) {
        const file = inLanguage(english, lang)
        const values = new Map(readLeaves(file))
        for (const key of keys) {
          const value = values.get(key)
          if (typeof value !== 'string' || value.trim() === '')
            empty.push(`${file} ${key}`)
        }
      }
    }
    expect(empty).toEqual([])
  })
})

// A fix is the step, not the reason the field exists (V8: "what to do"). The error above a name
// field already says "Enter a name", so its fix gives the person something to type. The two
// features are edition folders (ci/edition-paths.tsv), absent from the exported Community tree;
// the session-template editor's name fix lives with that editor in the licensed console.
const describeEdition = HOLDS_EDITION_FOLDERS ? describe : describe.skip
describeEdition('a name field gives an example name (V8)', () => {
  const NAME_FIXES = [
    ['eventing', 'dialog.errors.nameRequiredFix'],
    ['models', 'routing.dialog.nameRequiredFix'],
  ] as const

  it.each(NAME_FIXES)('%s: %s says "for example"', (feature, key) => {
    const english = new Map(readLeaves(`src/features/${feature}/i18n/en.json`))
    expect(english.get(key)).toMatch(/\bfor example\b/i)
  })
})

// A word said twice in a row is a typo a reader sees at once ("so that that it is short").
// A command between backticks is not prose: `docker exec olivares olivares …` names the
// container, then the program.
describe('the Spanish dictionaries do not say a word twice', () => {
  it('has no repeated word in any value', () => {
    const files = [
      ...walk('src/features', ['es.json']).filter((f) => f.includes('/i18n/')),
      ...walk('src/lib/i18n/locales/es', ['.json']),
    ]
    const twice = files.flatMap((file) =>
      readLeaves(file).flatMap(([key, value]) =>
        typeof value === 'string' &&
        /(?<![\p{L}\p{N}_])(\p{L}{2,}) \1(?![\p{L}\p{N}_])/iu.test(
          value.replace(/`[^`]*`/g, '`…`'),
        )
          ? [`${file} ${key}`]
          : [],
      ),
    )
    expect(twice).toEqual([])
  })
})
