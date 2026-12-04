// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import test from 'node:test'
import assert from 'node:assert/strict'
import { tableBreaks } from './check-tables.mjs'

const T = '| a | b |\n|---|---|\n| 1 | 2 |\n'
test('a blank line between two rows is found, with its line number', () => {
  assert.deepEqual(tableBreaks(T + '\n| 3 | 4 |\n'), [4])
})
test('a table, a blank line and a new table with its own header pass', () => {
  assert.deepEqual(tableBreaks(T + '\n| c | d |\n|---|---|\n| 5 | 6 |\n'), [])
})
test('a table followed by prose passes', () => {
  assert.deepEqual(tableBreaks(T + '\nText.\n'), [])
})
test('rows inside a fenced block are not read', () => {
  assert.deepEqual(tableBreaks('```\n| a |\n\n| b |\n```\n'), [])
})
