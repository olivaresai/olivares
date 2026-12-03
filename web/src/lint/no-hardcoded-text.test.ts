// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// NO HARDCODED SENTENCE IN THE CONSOLE'S JSX (COURSE journey 6: a member in their own language).
//
// Every word a person reads goes through `t()`, so it is translated, reviewed and held by the
// parity and English-copy gates. `eslint-rules/no-hardcoded-text.js` flags the JSX text and the
// literal `placeholder`, `label`, `aria-label`, `description`, `title` and `alt` of the product's
// files that hold two letters in a row, unless the exact text is in
// `eslint-rules/hardcoded-text-allowed.json` with its reason (a product, a protocol, a key cap,
// a token or an example value that reads the same in every language) and the files that hold it:
// a row exempts its text in those files and nowhere else. This file drives the rule with
// `RuleTester`, asks ESLint how it resolves it for the real files, lints a snippet and the
// files that hold example values through the real config, and checks the allowlist itself.
/// <reference types="node" />
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { ESLint, RuleTester } from 'eslint'
import { describe, expect, it } from 'vitest'
import rule from '../../eslint-rules/no-hardcoded-text.js'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'

// vitest runs with cwd = web/.
const WEB = process.cwd()
const SRC = resolve(WEB, 'src')
const ALLOWED_FILE = resolve(WEB, 'eslint-rules/hardcoded-text-allowed.json')

// A row exempts its text in the files it names, relative to web/, and in no other file.
const HOLDER = 'src/features/a/holder.tsx'
const OTHER = 'src/features/a/other.tsx'
const allow = {
  Esc: { reason: 'a key cap', files: ['features/a/holder.tsx'] },
  'OPA / Rego': {
    reason: 'a policy language name',
    files: ['features/a/holder.tsx'],
  },
}

type Entry = [number | string, { allow?: Record<string, string> }?] | undefined

new RuleTester({
  languageOptions: {
    ecmaVersion: 'latest',
    sourceType: 'module',
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
}).run('no-hardcoded-text', rule, {
  valid: [
    { code: "const v = <span>{t('a.b')}</span>" },
    { code: 'const v = <span>12</span>' },
    { code: 'const v = <span> · </span>' },
    { code: 'const v = <span>&gt;</span>' },
    { code: "const v = <input placeholder={t('a.b')} />" },
    { code: 'const v = <Foo label={label} aria-label={name} />' },
    // Attributes that are not text: the address, the shape, the id.
    { code: 'const v = <a href="https://olivares.ai" id="main-link" />' },
    // Text in an expression is the caller's business, not JSX text.
    { code: "const v = <span>{'Save'}</span>" },
    // An allowlisted text, however it is spaced.
    {
      code: 'const v = <kbd>Esc</kbd>',
      filename: HOLDER,
      options: [{ allow }],
    },
    {
      code: 'const v = <kbd>\n  Esc\n</kbd>',
      filename: HOLDER,
      options: [{ allow }],
    },
    {
      code: 'const v = <b>OPA  /  Rego</b>',
      filename: HOLDER,
      options: [{ allow }],
    },
    {
      code: 'const v = <input placeholder="Esc" />',
      filename: HOLDER,
      options: [{ allow }],
    },
  ],
  invalid: [
    {
      code: 'const v = <span>Save</span>',
      errors: [{ messageId: 'text', data: { text: 'Save' } }],
    },
    {
      code: 'const v = <p>Loading...</p>',
      errors: [{ messageId: 'text', data: { text: 'Loading...' } }],
    },
    {
      code: 'const v = <p>\n  Nothing here yet.\n</p>',
      errors: [{ messageId: 'text', data: { text: 'Nothing here yet.' } }],
    },
    {
      code: "const v = <p>{t('a.version')} history</p>",
      errors: [{ messageId: 'text', data: { text: 'history' } }],
    },
    {
      code: 'const v = <input placeholder="Search" />',
      errors: [{ messageId: 'text', data: { text: 'Search' } }],
    },
    {
      code: 'const v = <Field description="Seconds" />',
      errors: [{ messageId: 'text', data: { text: 'Seconds' } }],
    },
    {
      code: 'const v = <button aria-label="Close" />',
      errors: [{ messageId: 'text', data: { text: 'Close' } }],
    },
    {
      code: "const v = <Foo label={'Name'} title={`Name`} alt='Logo' />",
      errors: [
        { messageId: 'text', data: { text: 'Name' } },
        { messageId: 'text', data: { text: 'Name' } },
        { messageId: 'text', data: { text: 'Logo' } },
      ],
    },
    // An allowlist entry is the whole text, not a word of it.
    {
      code: 'const v = <kbd>Press Esc</kbd>',
      filename: HOLDER,
      options: [{ allow }],
      errors: [{ messageId: 'text', data: { text: 'Press Esc' } }],
    },
    // A row holds for the files it names, not for the text everywhere: the same text in another
    // file is a sentence that should go through t().
    {
      code: 'const v = <kbd>Esc</kbd>',
      filename: OTHER,
      options: [{ allow }],
      errors: [{ messageId: 'text', data: { text: 'Esc' } }],
    },
    {
      code: 'const v = <input placeholder="OPA / Rego" />',
      filename: OTHER,
      options: [{ allow }],
      errors: [{ messageId: 'text', data: { text: 'OPA / Rego' } }],
    },
    // No file name, no exemption.
    {
      code: 'const v = <kbd>Esc</kbd>',
      options: [{ allow }],
      errors: [{ messageId: 'text', data: { text: 'Esc' } }],
    },
  ],
})

describe('the rule as ESLint resolves it for this repository', () => {
  const eslint = new ESLint({ cwd: WEB })

  it('is an error on the product files with the committed allowlist', async () => {
    const committed = JSON.parse(readFileSync(ALLOWED_FILE, 'utf8'))
    for (const file of [
      'src/components/layout/app-layout.tsx',
      'src/features/knowledge/knowledge-view.tsx',
    ]) {
      const config = (await eslint.calculateConfigForFile(
        resolve(WEB, file),
      )) as { rules?: Record<string, unknown> }
      const entry = config.rules?.['olivares/no-hardcoded-text'] as Entry
      expect([2, 'error'], file).toContain(entry?.[0])
      expect(entry?.[1]?.allow, file).toEqual(committed)
    }
  })

  it('is not applied to the tests', async () => {
    const config = (await eslint.calculateConfigForFile(
      resolve(WEB, 'src/components/layout/side-panel.test.tsx'),
    )) as { rules?: Record<string, unknown> }
    const entry = config.rules?.['olivares/no-hardcoded-text']
    expect([2, 'error']).not.toContain(Array.isArray(entry) ? entry[0] : entry)
  })

  // The placeholders and one JSX text that hold an example value (a command's arguments, a PEM
  // block, a JSON sample, a model reference). Each reads the same in every language, so each is a
  // row of the allowlist for its file; ESLint resolves the real config and finds nothing else.
  // A file the Community export withholds is not in an exported tree, and is skipped there.
  it('finds nothing to say in the files that hold example values', async () => {
    const files = [
      'src/features/agent-tools/model-installer.tsx',
      'src/features/console/mcp-gateway-tab.tsx',
      'src/features/model-ops/admission.tsx',
      'src/features/model-ops/shared.tsx',
    ].filter((file) => existsSync(resolve(WEB, file)))
    expect(files.length).toBeGreaterThan(1)
    const found: string[] = []
    for (const file of files) {
      const [result] = await eslint.lintText(
        readFileSync(resolve(WEB, file), 'utf8'),
        { filePath: resolve(WEB, file) },
      )
      for (const m of result.messages)
        if (m.ruleId === 'olivares/no-hardcoded-text')
          found.push(`${file}:${m.line} ${m.message}`)
    }
    expect(found).toEqual([])
  })

  it('reports a new hardcoded sentence through the real config', async () => {
    const [result] = await eslint.lintText(
      'export const X = () => (<p>Save your changes</p>)\n',
      { filePath: resolve(SRC, 'features/sample/sample.tsx') },
    )
    const found = result.messages.filter(
      (m) => m.ruleId === 'olivares/no-hardcoded-text',
    )
    expect(found).toHaveLength(1)
  })
})

describe('the allowlist', () => {
  const allowed: Record<string, { reason: string; files: string[] }> =
    JSON.parse(readFileSync(ALLOWED_FILE, 'utf8'))

  it('gives every text a reason and the files that hold it', () => {
    expect(Object.keys(allowed).length).toBeGreaterThan(20)
    for (const [text, row] of Object.entries(allowed)) {
      expect(text.trim(), text).toBe(text)
      expect(row.reason.length, text).toBeGreaterThan(8)
      expect(row.files.length, text).toBeGreaterThan(0)
      expect(new Set(row.files).size, text).toBe(row.files.length)
      for (const file of row.files) expect(file, text).toMatch(/\.tsx$/)
    }
  })

  // A row names the files that hold its text, so this reads only those files. A file the
  // Community export withholds (`ci/edition-paths.tsv`) is not in an exported tree: its rows are
  // checked in the tree that holds it, where a missing file is a stale row.
  it('lists no text that its files do not hold, so a row cannot outlive its use', () => {
    const gone: string[] = []
    for (const [text, row] of Object.entries(allowed))
      for (const file of row.files) {
        const path = resolve(SRC, file)
        if (!existsSync(path)) {
          if (HOLDS_EDITION_FOLDERS) gone.push(`${text} -> ${file} (no file)`)
          continue
        }
        if (!readFileSync(path, 'utf8').includes(text.split(/\s+/)[0]))
          gone.push(`${text} -> ${file}`)
      }
    expect(gone).toEqual([])
  })
})
