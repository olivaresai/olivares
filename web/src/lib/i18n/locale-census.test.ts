// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE CONSOLE'S LOCALES. A private Server image run: right after the first-run setup the first
// administrator's page crashed («This view crashed»). A browser started with no locale set
// reports navigator.language «en-US@posix»; i18next kept it as its language, and Intl.ListFormat
// refused it (RangeError: Incorrect locale information provided). localeTag() makes any reported
// tag one Intl takes, and every Intl formatter, toLocale* call and localeCompare locale in the
// console takes its locale through it, currentLocale() or currentLanguage(): this census fails
// on one that does not.
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import i18n from 'i18next'
import { afterEach, describe, expect, it } from 'vitest'
import { currentLanguage, currentLocale, localeTag } from '@/lib/i18n'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '../..')
const CALL =
  /new\s+Intl\.[A-Za-z]+\s*\(|\.toLocale(?:Date|Time)?String\s*\(|\.localeCompare\s*\(/g
// A locale that cannot be refused: none (the runtime's own), a literal, or one of the three.
const SAFE =
  /^(?:|undefined|'[^']*'|"[^"]*"|currentLanguage\(\)|currentLocale\(\)|localeTag\([\s\S]*\))$/

/** The top-level arguments of the call whose «(» is at source[open]. */
function argumentsAt(source: string, open: number): string[] {
  const out: string[] = []
  let depth = 0
  let start = open + 1
  let quote = ''
  for (let i = open + 1; i < source.length; i++) {
    const c = source[i]
    if (quote) {
      if (c === '\\') i++
      else if (c === quote) quote = ''
    } else if (c === "'" || c === '"' || c === '`') quote = c
    else if ('([{'.includes(c)) depth++
    else if (')]}'.includes(c)) {
      if (depth === 0) {
        out.push(source.slice(start, i).trim())
        return out
      }
      depth--
    } else if (c === ',' && depth === 0) {
      out.push(source.slice(start, i).trim())
      start = i + 1
    }
  }
  return out
}

/** Each locale argument of an Intl formatter, toLocale* call or localeCompare in SOURCE. */
export function localeArguments(source: string): string[] {
  const found: string[] = []
  for (const m of source.matchAll(CALL)) {
    const args = argumentsAt(source, m.index! + m[0].length - 1)
    const at = m[0].includes('localeCompare') ? 1 : 0
    if (args.length > at) found.push(args[at])
  }
  return found
}

// Read from the disk, not from git: the Community tree the battery checks is restored from an
// artifact, not checked out, so git lists none of its files.
const consoleFiles = () =>
  walk(SRC, ['.ts', '.tsx']).filter(
    (f) => !/\.test\.|(^|\/)test\/|\.d\.ts$/.test(relative(SRC, f)),
  )

describe('the console takes every locale through localeTag', () => {
  it('passes no Intl formatter, toLocale* or localeCompare a locale it has not made valid', () => {
    const raw: string[] = []
    let seen = 0
    for (const file of consoleFiles()) {
      for (const arg of localeArguments(readFileSync(file, 'utf8'))) {
        seen++
        if (!SAFE.test(arg)) raw.push(`${relative(SRC, file)}: ${arg}`)
      }
    }
    expect(seen).toBeGreaterThan(30)
    expect(raw).toEqual([])
  })

  it('finds a raw locale, so the census can fail', () => {
    const source =
      'new Intl.ListFormat(i18n.language, {}); d.toLocaleString(lang); a.localeCompare(b, navigator.language)'
    expect(localeArguments(source).filter((a) => !SAFE.test(a))).toEqual([
      'i18n.language',
      'lang',
      'navigator.language',
    ])
  })
})

describe('localeTag', () => {
  afterEach(() => i18n.changeLanguage('en'))

  it('makes what a browser or a stored choice reports a tag Intl takes', () => {
    expect(() => new Intl.ListFormat('en-US@posix')).toThrow(RangeError)
    for (const [reported, tag] of [
      ['en-US@posix', 'en-US'],
      ['pt_BR.UTF-8', 'pt-BR'],
      ['de_DE@euro', 'de-DE'],
      ['en-GB', 'en-GB'],
      ['zh-hant-tw', 'zh-Hant-TW'],
      ['es', 'es'],
      ['C', 'en'],
      ['', 'en'],
      [undefined, 'en'],
    ] as const) {
      expect(localeTag(reported)).toBe(tag)
      expect(() => new Intl.ListFormat(localeTag(reported))).not.toThrow()
    }
  })

  it('keeps a normal tag and its region, and repairs a POSIX one', async () => {
    await i18n.changeLanguage('en-GB')
    expect(currentLocale()).toBe('en-GB')
    expect(currentLanguage()).toBe('en')
    // en-GB writes the day first: the region is not dropped on the way to Intl.
    expect(
      new Intl.DateTimeFormat(currentLocale(), { timeZone: 'UTC' }).format(
        new Date(Date.UTC(2026, 10, 2)),
      ),
    ).toBe('02/11/2026')
    await i18n.changeLanguage('en-US@posix')
    expect(currentLocale()).toBe('en-US')
    expect(currentLanguage()).toBe('en')
  })
})
