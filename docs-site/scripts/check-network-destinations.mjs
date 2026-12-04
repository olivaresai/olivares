// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import path from 'node:path'

const root = process.argv[2] ?? fileURLToPath(new URL('../../', import.meta.url))
try {
  const page = await readFile(path.join(root, 'docs-site/src/content/docs/reference/network-destinations.md'), 'utf8')
  const { generate } = await import('./gen-network-destinations.mjs')
  if (page !== await generate(root)) throw new Error('Network destinations differ from their sources; run npm --prefix docs-site run generate:network-destinations')
  console.log('network destinations: page matches source tables')
} catch (error) {
  console.error(error.message)
  process.exitCode = 1
}
