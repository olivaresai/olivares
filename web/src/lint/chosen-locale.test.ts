// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Drives the `locale/chosen` rule: a date, number or list is formatted in the language the
// person chose, never the browser's. vitest runs with cwd = web/.
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { RuleTester, type Rule } from 'eslint'

const mod = (await import(
  pathToFileURL(resolve(process.cwd(), 'eslint-rules/chosen-locale.js')).href
)) as { default: Rule.RuleModule }

new RuleTester({
  languageOptions: { ecmaVersion: 'latest', sourceType: 'module' },
}).run('chosen-locale', mod.default, {
  valid: [
    'date.toLocaleString(currentLanguage())',
    'new Intl.NumberFormat(currentLanguage(), { style: "decimal" })',
    'Intl.DateTimeFormat().resolvedOptions().timeZone',
  ],
  invalid: [
    'date.toLocaleString()',
    'date.toLocaleDateString(undefined)',
    'date["toLocaleTimeString"]()',
    'new Intl.NumberFormat(undefined, {})',
    'Intl.DateTimeFormat()',
    'new Intl.RelativeTimeFormat(null)',
  ].map((code) => ({ code, errors: [{ messageId: 'locale' as const }] })),
})
