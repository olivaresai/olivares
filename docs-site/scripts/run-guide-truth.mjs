// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// test:guide-truth — run the guide truth checker when present in the development tree.
// In an exported Community tree (identified by the public documentation placement
// projection .github/ci/edition-docs-paths.tsv), the development checker is absent and
// this step skips with one line. In a development tree, an absent checker fails closed.

import { existsSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

export function resolveMode(root) {
  const checker = path.join(root, 'scripts', 'check-guide-truth.py')
  const selfTest = path.join(root, 'scripts', 'test-check-guide-truth.py')
  if (existsSync(checker)) {
    return { action: 'run', checker, selfTest }
  }
  if (existsSync(path.join(root, '.github', 'ci', 'edition-docs-paths.tsv'))) {
    return {
      action: 'skip',
      message: 'guide-truth: skipped in exported Community tree (source check runs in development)',
    }
  }
  return {
    action: 'fail',
    message: '✗ guide-truth: checker script is missing in development tree',
  }
}

function main() {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  const mode = resolveMode(root)
  if (mode.action === 'skip') {
    console.log(mode.message)
    return
  }
  if (mode.action === 'fail') {
    console.error(mode.message)
    process.exit(1)
  }
  execFileSync('python3', ['-I', mode.selfTest], { cwd: root, stdio: 'inherit' })
  execFileSync('python3', ['-I', mode.checker], { cwd: root, stdio: 'inherit' })
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) {
  main()
}
