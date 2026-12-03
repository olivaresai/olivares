// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// NO TEXT UNDER 12 PX, WRITTEN AS A PIXEL SIZE (WCAG 1.4.4, 1.4.12).
//
// The type ladder ends at the 12 px floor, in `text-metadata` and `text-metadata-s`
// (src/styles/tokens.css). A class like `text-[11px]` is a second decision about the same
// thing, and it sits below the floor. `eslint-rules/no-small-text.js` flags every arbitrary
// text size under 12 px, in px or rem, with or without a variant prefix. This file drives
// the rule with `RuleTester` (what it flags and what it leaves alone) and asks ESLint itself
// how it resolves the rule for the product's files and the tests.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { ESLint, RuleTester } from 'eslint'
import { describe, expect, it } from 'vitest'
import rule from '../../eslint-rules/no-small-text.js'

// vitest runs with cwd = web/.
const WEB = process.cwd()

new RuleTester({
  languageOptions: {
    ecmaVersion: 'latest',
    sourceType: 'module',
    parserOptions: { ecmaFeatures: { jsx: true } },
  },
}).run('no-small-text', rule, {
  valid: [
    "const c = 'text-metadata text-text-2'",
    "const c = 'text-metadata-s md:text-metadata'",
    "const c = 'text-[12px] text-[13px] text-[0.75rem] text-[1rem]'",
    "const c = 'text-[var(--size)] text-[length:var(--size)] text-[#fff]'",
    "const c = 'w-[11px] h-[10px] rounded-[9px] leading-[11px]'",
    // A zero size is a way to hide the text of a rule, not text a person reads.
    "const c = 'my-2 w-6 border-t border-line text-[0px]'",
    'const c = `text-[14px] ${extra}`',
    'const view = <span className="text-[12px]" />',
  ],
  invalid: [
    {
      code: "const c = 'text-[11px] text-muted-foreground'",
      errors: [{ messageId: 'small', data: { cls: 'text-[11px]' } }],
    },
    {
      code: "const c = 'md:text-[10px]'",
      errors: [{ messageId: 'small', data: { cls: 'text-[10px]' } }],
    },
    {
      code: "const c = 'text-[9px] font-mono'",
      errors: [{ messageId: 'small' }],
    },
    {
      code: "const c = 'text-[0.6875rem]'",
      errors: [{ messageId: 'small', data: { cls: 'text-[0.6875rem]' } }],
    },
    {
      code: "const c = 'text-[.625rem] text-[11.5px]'",
      errors: [{ messageId: 'small' }, { messageId: 'small' }],
    },
    {
      code: 'const c = `text-[10px] ${extra}`',
      errors: [{ messageId: 'small' }],
    },
    {
      code: 'const view = <span className="px-1 text-[11px]" />',
      errors: [{ messageId: 'small' }],
    },
    {
      code: "const view = <span className={on ? 'text-[11px]' : 'text-metadata'} />",
      errors: [{ messageId: 'small' }],
    },
  ],
})

describe('the rule as ESLint resolves it for this repository', () => {
  const eslint = new ESLint({ cwd: WEB })
  // Read eslint.config.js directly as well so worker-shared ESM caching across ESLint tests
  // never hides this file's dependency on the repository config.
  const configSource = readFileSync(resolve(WEB, 'eslint.config.js'), 'utf8')
  const severity = async (file: string) => {
    const config = (await eslint.calculateConfigForFile(
      resolve(WEB, file),
    )) as { rules?: Record<string, unknown> }
    const entry = config.rules?.['olivares/no-small-text']
    return Array.isArray(entry) ? entry[0] : entry
  }

  it('is an error on the product files, in .ts and .tsx', async () => {
    for (const file of [
      'src/components/layout/app-layout.tsx',
      'src/features/health/health-view.tsx',
      'src/lib/format.ts',
    ])
      expect([2, 'error'], file).toContain(await severity(file))
  })

  it('is not applied to the tests', async () => {
    const found = await severity('src/components/layout/side-panel.test.tsx')
    expect([2, 'error']).not.toContain(found)
  })

  it('registers the rule in eslint.config.js', () => {
    expect(configSource).toContain("'olivares/no-small-text'")
  })
})
