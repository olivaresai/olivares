// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { duplicateKeys } from './i18n-duplicate-keys.mjs'

test('a key written twice in one object is found by its path and line', () => {
  const text = [
    '{',
    '  "actions": {',
    '    "disposition_refused": "Removal refused under a legal hold",',
    '    "dr_backup_created": "Backup created",',
    '    "disposition_refused": "Deletion refused under a legal hold"',
    '  }',
    '}',
  ].join('\n')
  assert.deepEqual(duplicateKeys(text), [
    { path: 'actions.disposition_refused', line: 5 },
  ])
})

test('the same key in two objects, in arrays, values or escapes is no duplicate', () => {
  const text = JSON.stringify(
    {
      a: { title: 'A', note: '"title": not a key' },
      b: { title: 'B', list: [{ title: 'one' }, { title: 'two' }] },
      'c\\"d': { title: 'C' },
    },
    null,
    2,
  )
  assert.deepEqual(duplicateKeys(text), [])
})

test('a duplicate at the top and inside an array element is named', () => {
  const text = '{"x": 1, "list": [{"k": 1, "k": 2}], "x": 3}'
  assert.deepEqual(duplicateKeys(text), [
    { path: 'list.k', line: 1 },
    { path: 'x', line: 1 },
  ])
})
