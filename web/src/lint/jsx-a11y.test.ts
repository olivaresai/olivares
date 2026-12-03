// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE KEYBOARD AND NAME RULES OF eslint-plugin-jsx-a11y ARE ON FOR THE PRODUCT'S FILES.
//
// The a11y gates read what a walk renders; they cannot see a `<div onClick>` that no walk
// opens, a `<label>` with no control, or an `autoFocus` on a page. These four rules read the
// source: `click-events-have-key-events`, `no-static-element-interactions`,
// `label-has-associated-control` and `no-autofocus`. Every finding that existed when they were
// switched on was fixed in place; the ones that cannot be (a wrapper whose keys belong to the
// controls it holds, a row whose keyboard path is a button beside it) carry a line-level
// `eslint-disable-next-line` with a reason. This file holds the disables to a committed count
// per file: the count is exact, so it fails when it is too high and when it is too low, and a
// fixed site has to lower its number.
//
// What it proves, in three parts: ESLint itself resolves the rules for the product's files
// (and not for the tests); the rules fire on the shapes they exist for and are quiet on the
// accessible ones; and no disable is a block, a whole file or a bare switch-off.
/// <reference types="node" />
import { existsSync, readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { ESLint } from 'eslint'
import { describe, expect, it } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { walk } from '@/test/empty-state-census'

// vitest runs with cwd = web/.
const WEB = process.cwd()
const SRC = resolve(WEB, 'src')

const RULES = [
  'jsx-a11y/click-events-have-key-events',
  'jsx-a11y/no-static-element-interactions',
  'jsx-a11y/label-has-associated-control',
  'jsx-a11y/no-autofocus',
]

/** Files that carry a line-level jsx-a11y disable, with how many. Falls only. */
const DISABLES: Readonly<Record<string, number>> = {
  'features/access-map/access-map-view.tsx': 1,
  'features/agentops/workspace-browser.tsx': 1,
  'features/sessions/conversation-work.tsx': 1,
  'features/sessions/session-conversation.tsx': 1,
  'features/sessions/session-terminal.tsx': 1,
  'features/sessions/work-rail.tsx': 2,
  'features/shared/graph/sigma-graph.tsx': 1,
}

type Entry = [number | string, unknown?] | number | string | undefined

const severity = (e: Entry) => (Array.isArray(e) ? e[0] : e)
const isError = (e: Entry) => severity(e) === 2 || severity(e) === 'error'

describe('eslint-plugin-jsx-a11y as ESLint resolves it here', () => {
  const eslint = new ESLint({ cwd: WEB })
  const entry = async (file: string, rule: string) => {
    const path = resolve(WEB, file)
    const config = (await eslint.calculateConfigForFile(path)) as {
      rules?: Record<string, Entry>
    }
    return config.rules?.[rule]
  }

  it('is an error on the product files', async () => {
    const files = [
      'src/components/layout/app-layout.tsx',
      'src/features/eventing/components.tsx',
      'src/app/pages/login.tsx',
    ]
    for (const file of files)
      for (const rule of RULES)
        expect(isError(await entry(file, rule)), `${file} ${rule}`).toBe(true)
  })

  it('is not applied to the tests', async () => {
    const file = 'src/components/layout/side-panel.test.tsx'
    for (const rule of RULES)
      expect(isError(await entry(file, rule)), rule).toBe(false)
  })

  it('lets autoFocus stand only in the files listed with a reason', async () => {
    const list = resolve(WEB, 'eslint-rules/autofocus-allowed.json')
    const allowed: Record<string, string> = JSON.parse(
      readFileSync(list, 'utf8'),
    )
    // Exactly the three files whose autoFocus sits in a DialogContent: a fourth row is a
    // decision added on purpose, here and in the list.
    expect(Object.keys(allowed).sort()).toEqual([
      'features/agentops/workspace-browser.tsx',
      'features/saved-views/saved-views-menu.tsx',
      'features/sessions/session-menu.tsx',
    ])
    for (const [file, reason] of Object.entries(allowed)) {
      expect(reason.length, file).toBeGreaterThan(5)
      const e = await entry(`src/${file}`, 'jsx-a11y/no-autofocus')
      expect(isError(e), file).toBe(false)
    }
  })
})

describe('what the rules flag and what they leave alone', () => {
  const eslint = new ESLint({ cwd: WEB })
  const lint = async (code: string) => {
    const text = `export const X = () => (${code})\n`
    const filePath = resolve(SRC, 'features/sample/sample.tsx')
    const [result] = await eslint.lintText(text, { filePath })
    return result.messages
      .filter((m) => m.ruleId?.startsWith('jsx-a11y/'))
      .map((m) => m.ruleId)
      .sort()
  }

  it('flags a div that is clicked and has no key handler or role', async () => {
    const found = await lint('<div onClick={() => {}}>open</div>')
    expect(found).toEqual([
      'jsx-a11y/click-events-have-key-events',
      'jsx-a11y/no-static-element-interactions',
    ])
  })

  it('leaves a button, a keyed element and a presentational wrapper alone', async () => {
    const button = '<button type="button" onClick={() => {}}>x</button>'
    const keyed =
      '<div role="button" tabIndex={0} onClick={() => {}} onKeyDown={() => {}}>x</div>'
    const wrapper =
      '<div role="presentation" onClick={(e) => e.stopPropagation()}>x</div>'
    expect(await lint(button)).toEqual([])
    expect(await lint(keyed)).toEqual([])
    expect(await lint(wrapper)).toEqual([])
  })

  it('flags a label with no control and accepts the associated ones', async () => {
    expect(await lint('<label>Name</label>')).toEqual([
      'jsx-a11y/label-has-associated-control',
    ])
    expect(await lint('<label htmlFor="n">Name</label>')).toEqual([])
    expect(await lint('<label>Name<input /></label>')).toEqual([])
  })

  it('counts the console controls as controls, not only the native ones', async () => {
    const controls = ['Input', 'Textarea', 'Checkbox', 'Switch', 'EffortSelect']
    for (const control of controls) {
      const found = await lint(`<label>Name<${control} /></label>`)
      expect(found, control).toEqual([])
    }
  })

  it('flags autoFocus in a file that is not listed', async () => {
    const found = await lint('<input autoFocus />')
    expect(found).toEqual(['jsx-a11y/no-autofocus'])
  })
})

describe('the disables of these rules', () => {
  const DIRECTIVE = /eslint-disable(?:-next-line|-line)?[^\n]*jsx-a11y\/[^\n]*/g
  // A line-level disable naming its rules, then `--` and a reason of a few words.
  const ACCEPTED =
    /^eslint-disable-(?:next-)?line\s+jsx-a11y\/[\w-]+(?:\s*,\s*jsx-a11y\/[\w-]+)*\s+--\s+\S.{9,}/
  const sites: Array<{ rel: string; text: string }> = []
  for (const file of walk(SRC, ['.ts', '.tsx'])) {
    if (/\.test\.tsx?$/.test(file)) continue
    const rel = relative(SRC, file).split('\\').join('/')
    // Comments are what this reads, so they are not stripped first.
    for (const m of readFileSync(file, 'utf8').matchAll(DIRECTIVE))
      sites.push({ rel, text: m[0].replace(/\s*\*\/\}?\s*$/, '') })
  }

  it('are line-level, name their rule and give a reason after --', () => {
    const wrong = sites
      .filter(({ text }) => !ACCEPTED.test(text))
      .map(({ rel, text }) => `${rel}: ${text}`)
    expect(wrong).toEqual([])
  })

  it('are never a bare eslint-disable, which no rule name would count', () => {
    const bare = /eslint-disable(?:-next-line|-line)?\s*(?:\*\/|$)/m
    const wrong: string[] = []
    for (const file of walk(SRC, ['.ts', '.tsx'])) {
      if (/\.test\.tsx?$/.test(file)) continue
      if (bare.test(readFileSync(file, 'utf8')))
        wrong.push(relative(SRC, file).split('\\').join('/'))
    }
    expect(wrong).toEqual([])
    expect(bare.test('/* eslint-disable */')).toBe(true)
    expect(bare.test('// eslint-disable-next-line')).toBe(true)
    expect(bare.test('// eslint-disable-next-line no-undef -- why')).toBe(false)
  })

  it('are only in the committed baseline, which only falls', () => {
    const counts: Record<string, number> = {}
    for (const { rel } of sites) counts[rel] = (counts[rel] ?? 0) + 1
    // The Community export withholds the edition folders and keeps this list whole: there a
    // row whose file is absent is skipped. A tree that holds those folders reads every row,
    // so a row whose file is gone fails there.
    const held = Object.keys(DISABLES).filter(
      (rel) => HOLDS_EDITION_FOLDERS || existsSync(resolve(SRC, rel)),
    )
    const files = new Set([...Object.keys(counts), ...held])
    const wrong: string[] = []
    for (const rel of [...files].sort()) {
      const found = counts[rel] ?? 0
      const baseline = DISABLES[rel] ?? 0
      if (found !== baseline)
        wrong.push(`${rel}: ${found} found, baseline ${baseline}`)
    }
    expect(wrong).toEqual([])
  })

  it('sees a disable and refuses a block or a bare switch-off (the control positive)', () => {
    const hit =
      'eslint-disable-next-line jsx-a11y/no-static-element-interactions -- the keys are the buttons'
    expect(`// ${hit}`.match(DIRECTIVE)).toHaveLength(1)
    expect('// the jsx-a11y rules are on'.match(DIRECTIVE)).toBeNull()
    expect(ACCEPTED.test(hit)).toBe(true)
    expect(ACCEPTED.test('eslint-disable jsx-a11y/no-autofocus')).toBe(false)
    expect(
      ACCEPTED.test('eslint-disable-next-line jsx-a11y/no-autofocus'),
    ).toBe(false)
    expect(
      ACCEPTED.test('eslint-disable-next-line jsx-a11y/no-autofocus -- x'),
    ).toBe(false)
  })
})
