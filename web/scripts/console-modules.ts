// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import path from 'node:path'
import type { Plugin } from 'vite'

// The console's own record of what it is built from: every source module under web/src of every
// chunk, written into the dist that the binary embeds. scripts/check-community-binary.py reads it
// from the Community binary, by this name and shape, and fails on a module of a folder placed above
// Community (ci/edition-paths.tsv), whatever its minified form. In a licensed build it is
// data only.
export const CONSOLE_MODULES_FILE = 'console-modules.json'
export const CONSOLE_MODULES_SCHEMA = 'olivares.console-modules/v1'

type BundleItem = { type: string; moduleIds?: readonly string[] }

/** The repository-relative modules under web/src of every chunk, once each and sorted. */
export function consoleModules(
  items: Iterable<BundleItem>,
  root: string,
): string[] {
  const modules = new Set<string>()
  for (const item of items) {
    if (item.type !== 'chunk') continue
    for (const id of item.moduleIds ?? []) {
      if (id.startsWith('\0')) continue
      const file = path
        .relative(root, id.split('?')[0])
        .split(path.sep)
        .join('/')
      if (file.startsWith('web/src/') && !file.includes('/node_modules/')) {
        modules.add(file)
      }
    }
  }
  return [...modules].sort()
}

/** Writes CONSOLE_MODULES_FILE into the build output; root is the repository root. */
export function consoleModulesPlugin(root: string): Plugin {
  return {
    name: 'olivares-console-modules',
    apply: 'build',
    generateBundle(_options, bundle) {
      const modules = consoleModules(Object.values(bundle), root)
      if (!modules.length) {
        this.error(
          'console modules: no source module under web/src in the bundle',
        )
      }
      this.emitFile({
        type: 'asset',
        fileName: CONSOLE_MODULES_FILE,
        source: JSON.stringify({ schema: CONSOLE_MODULES_SCHEMA, modules }),
      })
    },
  }
}
