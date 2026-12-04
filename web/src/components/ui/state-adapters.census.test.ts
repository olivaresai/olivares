// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE OWNER FOR THE STATES, AND A COUNT THAT ONLY FALLS.
//
// StateBlock owns the states. EmptyState and AsyncSection are thin adapters over
// it, and a feature that imports one directly picks its own look for "nothing
// here" and "loading". The baseline file lists the files that import an adapter
// today. A file that is not in it fails here, and so does a file that is in it and
// no longer imports one, so the list can only get shorter: to take a file off,
// migrate it to StateBlock and delete its line.
//
// QueryErrorState is not an adapter: it is the one mapping of a failed read (a
// step-up, an access or edition refusal, a module that is off, and only then the
// failure with Retry), and the module-gate census holds every failed read to it.
// A screen that shows a failed read imports it; a second mapping in a screen is
// the defect this file exists to prevent.
/// <reference types="node" />
import { existsSync, readFileSync } from 'node:fs'
import { posix, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { stripComments, walk } from '@/test/empty-state-census'
import baseline from './state-adapters.baseline.json'

const SRC = resolve(__dirname, '../..')
const NAMES = /\b(?:EmptyState|AsyncSection)\b/
// The modules that export an adapter, relative to src without extension; `features/_intel`
// is its index, which re-exports AsyncSection.
const ADAPTER_MODULES = new Set([
  'components/ui/empty-state',
  'features/_intel/async',
  'features/_intel',
])
// An import or export statement with a `from`: its clause and its specifier.
const STATEMENT =
  /\b(?:import|export)\s+(?:type\s+)?([^'";]*?)\s*from\s*['"]([^'"]+)['"]/g
// Built from two pieces so this file does not hold the text it forbids.
const REMOVED_TAG = new RegExp('<' + 'ErrorState\\b')

const rel = (path: string) => relative(SRC, path).split('\\').join('/')
const sources = () => walk(SRC, ['.ts', '.tsx'])

/**
 * Whether a file's text (comments stripped) imports or re-exports an adapter. `from` is
 * the file's path relative to src, against which a relative specifier is read.
 */
export function importsAdapter(text: string, from: string): boolean {
  for (const [, clause, specifier] of text.matchAll(STATEMENT)) {
    if (!ADAPTER_MODULES.has(moduleOf(specifier, from))) continue
    // A namespace import or a star re-export reaches every adapter of the module; a
    // braced clause reaches the adapters it names.
    if (/\*/.test(clause)) return true
    const braced = /\{([^}]*)\}/.exec(clause)
    if (braced && NAMES.test(braced[1])) return true
  }
  return false
}

/** The module a specifier names, relative to src, without extension or `/index`. */
function moduleOf(specifier: string, from: string): string {
  let path: string
  if (specifier.startsWith('@/')) path = specifier.slice(2)
  else if (specifier.startsWith('.'))
    path = posix.join(posix.dirname(from), specifier)
  else return specifier
  return posix
    .normalize(path)
    .replace(/\.(?:tsx?|jsx?)$/, '')
    .replace(/\/index$/, '')
}

/** The non-test files of src that import or re-export an adapter. */
export function directImporters(files: string[]): string[] {
  return files
    .filter((file) => {
      const path = rel(file)
      return !/\.test\.tsx?$/.test(path) && !path.startsWith('test/')
    })
    .filter((file) =>
      importsAdapter(stripComments(readFileSync(file, 'utf8')), rel(file)),
    )
    .map(rel)
    .sort()
}

/**
 * The baseline rows this tree is held to. The Community export withholds the Engineer and
 * Business folders and keeps the baseline whole, so there a row whose file is absent is
 * skipped; where the tree holds those folders, a row whose file is gone is stale.
 */
export function heldRows(
  rows: string[],
  exists: (file: string) => boolean,
  holdsEditionFolders: boolean,
): string[] {
  return holdsEditionFolders ? rows : rows.filter(exists)
}

describe('the state-adapter census (mutants first)', () => {
  it('sees a named import, a type-qualified one and a re-export', () => {
    for (const [text, from] of [
      [
        `import { EmptyState } from '@/components/ui/empty-state'`,
        'features/a/page.tsx',
      ],
      [
        `import {\n  type EmptyStateProps,\n  EmptyState as Empty,\n} from './empty-state'`,
        'components/ui/x.tsx',
      ],
      [
        `import type { AsyncSection } from '../_intel/async'`,
        'features/b/page.tsx',
      ],
      [
        `import { AsyncSection } from '@/features/_intel'`,
        'features/b/page.tsx',
      ],
      [`export { EmptyState } from './empty-state'`, 'components/ui/index.ts'],
    ])
      expect(importsAdapter(text, from), text).toBe(true)
  })

  it('sees a namespace import and a star re-export of an adapter module', () => {
    for (const [text, from] of [
      [
        `import * as States from '@/components/ui/empty-state'\nconst a = <States.EmptyState title="Nothing" />`,
        'features/a/page.tsx',
      ],
      [`export * from '@/features/_intel/async'`, 'features/a/index.ts'],
      [`import Empty, * as States from './empty-state'`, 'components/ui/x.tsx'],
    ])
      expect(importsAdapter(text, from), text).toBe(true)
  })

  it('does not take a props type, StateBlock, a similar name, QueryErrorState or a module that is not an adapter', () => {
    for (const [text, from] of [
      [
        `import { type EmptyStateProps } from './empty-state'`,
        'components/ui/x.tsx',
      ],
      [
        `import { StateBlock } from '@/components/ui/state-block'`,
        'features/a/page.tsx',
      ],
      [
        `import { ForbiddenState, errorDetail } from './error-state'`,
        'components/ui/x.tsx',
      ],
      [
        `import { SessionEmptyState } from './session-empty-state'`,
        'features/sessions/x.tsx',
      ],
      [`import { EmptyState } from './empty-state'`, 'features/sessions/x.tsx'],
      [
        `import * as States from '@/components/ui/state-block'`,
        'features/a/page.tsx',
      ],
      [`import { useIntel } from '@/features/_intel'`, 'features/a/page.tsx'],
      // The one mapping of a failed read, in every form an importer writes it.
      [
        `import { QueryErrorState } from '@/components/layout/query-error-state'`,
        'features/a/page.tsx',
      ],
      [
        `import * as Q from '../../components/layout/query-error-state'`,
        'features/a/page.tsx',
      ],
      [
        `export { QueryErrorState } from './query-error-state'`,
        'components/layout/index.ts',
      ],
    ])
      expect(importsAdapter(text, from), text).toBe(false)
  })

  it('does not count an import written inside a comment', () => {
    const text = `// import { EmptyState } from './empty-state'\nconst a = 1\n`
    expect(importsAdapter(stripComments(text), 'components/ui/x.tsx')).toBe(
      false,
    )
  })
})

describe('baseline rows of folders this tree withholds', () => {
  const rows = ['components/a.tsx', 'features/withheld/b.tsx']
  const here = (file: string) => file === 'components/a.tsx'

  it('skips a row whose file is absent where the edition folders are withheld', () => {
    expect(heldRows(rows, here, false)).toEqual(['components/a.tsx'])
  })

  it('keeps every row where the tree holds the edition folders', () => {
    expect(heldRows(rows, here, true)).toEqual(rows)
  })

  it('keeps a present row, so a present stale one still fails', () => {
    const now = new Set<string>()
    const stale = heldRows(rows, here, false).filter((f) => !now.has(f))
    expect(stale).toEqual(['components/a.tsx'])
  })
})

describe('the state-adapter baseline only falls', () => {
  it('lists its files sorted and once', () => {
    expect(baseline).toEqual([...new Set(baseline)].sort())
  })

  it('no new file imports EmptyState or AsyncSection directly', () => {
    const now = directImporters(sources())
    const added = now.filter((file) => !baseline.includes(file))
    expect(
      added,
      'migrate these to StateBlock; do not add them to the baseline',
    ).toEqual([])
  })

  it('every file in the baseline still imports one, so the list shrinks as files migrate', () => {
    const now = new Set(directImporters(sources()))
    const rows = heldRows(
      baseline,
      (file) => existsSync(resolve(SRC, file)),
      HOLDS_EDITION_FOLDERS,
    )
    const stale = rows.filter((file) => !now.has(file))
    expect(stale, 'delete these lines from the baseline').toEqual([])
  })
})

describe('ErrorState is gone', () => {
  it('no file under src, tests included, renders it', () => {
    const found = sources()
      .filter((file) => REMOVED_TAG.test(readFileSync(file, 'utf8')))
      .map(rel)
    expect(found).toEqual([])
  })

  it('error-state.tsx no longer exports it', () => {
    const text = readFileSync(resolve(__dirname, 'error-state.tsx'), 'utf8')
    expect(text).not.toMatch(/export\s+(?:function|const|type)\s+ErrorState/)
  })
})

describe('the route loading skeleton has one owner', () => {
  it('routes.tsx takes ViewLoading from lazy-view and draws no loading state of its own', () => {
    const routes = stripComments(
      readFileSync(resolve(SRC, 'app/routes.tsx'), 'utf8'),
    )
    expect(routes).toMatch(
      /import\s*\{[^}]*\bViewLoading\b[^}]*\}\s*from\s*'@\/features\/lazy-view'/,
    )
    expect(routes).not.toMatch(/state="loading"/)
  })
})
