// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// Run by Node's own test runner, with no install (Node strips the types):
//   node --test web/scripts/console-modules.test.ts
// The community-binary job of the development merge gate runs it on the exported tree.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  CONSOLE_MODULES_FILE,
  CONSOLE_MODULES_SCHEMA,
  consoleModules,
  consoleModulesPlugin,
} from './console-modules.ts'

const root = '/build/community'

test('lists every source module under web/src of every chunk, once and sorted', () => {
  const chunks = [
    {
      type: 'chunk',
      moduleIds: [
        `${root}/web/src/main.tsx`,
        `${root}/web/src/features/sessions/views.tsx`,
        `${root}/web/src/features/sessions/views.tsx?used`,
        `${root}/web/node_modules/react/index.js`,
        `${root}/node_modules/.pnpm/x/node_modules/y/web/src/z.js`,
        '\0vite/preload-helper.js',
        '/elsewhere/web/src/other.ts',
      ],
    },
    {
      type: 'chunk',
      moduleIds: [
        `${root}/web/src/features/finops/edition-views.tsx`,
        `${root}/web/src/main.tsx`,
        `${root}/web/src/index.css?direct`,
      ],
    },
    { type: 'asset', fileName: 'licenses/console.json' },
  ]
  assert.deepEqual(consoleModules(chunks, root), [
    'web/src/features/finops/edition-views.tsx',
    'web/src/features/sessions/views.tsx',
    'web/src/index.css',
    'web/src/main.tsx',
  ])
})

test('the build emits the list as one JSON file of the exact name and shape', () => {
  const emitted: { type: string; fileName: string; source: string }[] = []
  const context = {
    emitFile: (file: { type: string; fileName: string; source: string }) => {
      emitted.push(file)
      return 'ref'
    },
    error: (message: string): never => {
      throw new Error(message)
    },
  }
  const plugin = consoleModulesPlugin(root)
  assert.equal(plugin.apply, 'build')
  const hook = plugin.generateBundle as (
    this: unknown,
    options: unknown,
    bundle: unknown,
  ) => void
  hook.call(
    context,
    {},
    {
      'assets/index.js': {
        type: 'chunk',
        moduleIds: [`${root}/web/src/main.tsx`],
      },
    },
  )
  assert.equal(CONSOLE_MODULES_FILE, 'console-modules.json')
  assert.deepEqual(emitted, [
    {
      type: 'asset',
      fileName: CONSOLE_MODULES_FILE,
      source: `{"schema":"${CONSOLE_MODULES_SCHEMA}","modules":["web/src/main.tsx"]}`,
    },
  ])
  // A bundle with no source module is not a console: the build stops.
  assert.throws(
    () =>
      hook.call(context, {}, { 'a.js': { type: 'chunk', moduleIds: ['\0x'] } }),
    /no source module/,
  )
})
