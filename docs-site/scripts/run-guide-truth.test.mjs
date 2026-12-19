// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { resolveMode } from './run-guide-truth.mjs'

function withTempTree(fn) {
  const dir = mkdtempSync(path.join(tmpdir(), 'guide-truth-mode-'))
  try {
    fn(dir)
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
}

test('skips cleanly when checker is absent in an exported Community tree', () => {
  withTempTree((dir) => {
    mkdirSync(path.join(dir, '.github', 'ci'), { recursive: true })
    writeFileSync(path.join(dir, '.github', 'ci', 'edition-docs-paths.tsv'), 'pattern\tedition\trows\tnote\n')
    const mode = resolveMode(dir)
    assert.equal(mode.action, 'skip')
    assert.match(mode.message, /skipped/)
  })
})

test('fails closed when checker is absent in a development tree', () => {
  withTempTree((dir) => {
    const mode = resolveMode(dir)
    assert.equal(mode.action, 'fail')
    assert.match(mode.message, /missing/)
  })
})

test('runs when checker is present', () => {
  withTempTree((dir) => {
    mkdirSync(path.join(dir, 'scripts'), { recursive: true })
    writeFileSync(path.join(dir, 'scripts', 'check-guide-truth.py'), '#!/usr/bin/env python3\n')
    const mode = resolveMode(dir)
    assert.equal(mode.action, 'run')
  })
})
