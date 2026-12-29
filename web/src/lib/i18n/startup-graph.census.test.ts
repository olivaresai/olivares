// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE STARTUP GRAPH CARRIES ONE LANGUAGE (, row 1). What `main.tsx` imports
// statically is what the browser loads before the first paint. Measured on main `cbcb22ff`:
// the foundation dictionaries of all eleven languages and whole feature bundles (communications
// through the access gate, health through the document title) made 2.2 MB of JSON in it, about
// 2.0 MB in languages the person does not use, and the public pages met once (setup, an
// invitation, trust, pairing) carried their feature bundles into every page. This census walks
// the static imports (not `import()`, not `import type`, not a `?url` reference) and fails on
// each way back in.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const SRC = resolve(__dirname, '../..')
const IMPORT =
  /^\s*(?:import|export)\s+(?!type\b)(?:[^'";]*?\s+from\s+)?['"]([^'"]+)['"]/gm

function resolveSpecifier(specifier: string, from: string): string | undefined {
  if (specifier.includes('?')) return undefined
  const base = specifier.startsWith('@/')
    ? join(SRC, specifier.slice(2))
    : specifier.startsWith('.')
      ? resolve(dirname(from), specifier)
      : undefined
  if (!base) return undefined
  return [
    base,
    `${base}.ts`,
    `${base}.tsx`,
    join(base, 'index.ts'),
    join(base, 'index.tsx'),
  ].find((candidate) => existsSync(candidate) && statSync(candidate).isFile())
}

function importSpecifiers(file: string): string[] {
  if (!/\.tsx?$/.test(file)) return []
  const source = readFileSync(file, 'utf8')
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/^\s*\/\/.*$/gm, '')
  return [...source.matchAll(IMPORT)].map((m) => m[1])
}

function staticImports(file: string): string[] {
  return importSpecifiers(file)
    .map((specifier) => resolveSpecifier(specifier, file))
    .filter((f): f is string => f !== undefined)
}

/** Every module `main.tsx` reaches by static imports, with the module that brought it in. */
function startupGraph(): Map<string, string | undefined> {
  const start = join(SRC, 'main.tsx')
  const seen = new Map<string, string | undefined>([[start, undefined]])
  const queue = [start]
  for (let file = queue.pop(); file; file = queue.pop())
    for (const next of staticImports(file))
      if (!seen.has(next)) {
        seen.set(next, file)
        queue.push(next)
      }
  return seen
}

const graph = startupGraph()
const rel = (file: string) => relative(SRC, file)
const via = (file: string) => {
  const chain: string[] = []
  for (let f: string | undefined = file; f; f = graph.get(f)) chain.push(rel(f))
  return chain.join(' <- ')
}

describe('the startup graph', () => {
  it('is walked from main.tsx', () => {
    expect(graph.size).toBeGreaterThan(100)
    expect([...graph.keys()].map(rel)).toContain('lib/i18n/index.ts')
  })

  it('imports the foundation dictionaries of English only', () => {
    const others = [...graph.keys()].filter((f) =>
      /lib\/i18n\/locales\/(?!en\/)[^/]+\/[^/]+\.json$/.test(f),
    )
    expect(others.map(via)).toEqual([])
  })

  it('keeps non-English edition nav and dictionary URL globs out of the startup graph', () => {
    const indexSource = readFileSync(join(SRC, 'lib/i18n/index.ts'), 'utf8')
    expect(indexSource).not.toMatch(/features\/\*\/i18n\/\*\/nav\.json/)
    expect(indexSource).not.toMatch(/locales\/\*\/\*\.json/)
    expect([...graph.keys()].map(rel)).not.toContain(
      'lib/i18n/dictionary-urls.ts',
    )
  })

  it('reaches no feature translation bundle: a feature registers its words in its own chunk', () => {
    const bundles = [...graph.keys()].filter((f) =>
      /\/features\/[^/]+\/i18n\/index\.ts$/.test(f),
    )
    expect(bundles.map(via)).toEqual([])
  })

  // No first screen validates with Zod: the pages that do are lazy, and the library's one setting
  // is made by the document (security/zod-jitless.test.ts), which costs no import.
  it('loads no Zod: a page that validates with it brings it in its own chunk', () => {
    const users = [...graph.keys()].filter((f) =>
      importSpecifiers(f).some((s) =>
        /^(?:zod|@hookform\/resolvers\/zod)(?:\/|$)/.test(s),
      ),
    )
    expect(users.map(via)).toEqual([])
  })

  it('bundles each feature in English only: its other languages are fetched when active', () => {
    const features = join(SRC, 'features')
    const offenders = readdirSync(features)
      .map((name) => join(features, name, 'i18n', 'index.ts'))
      .filter((file) => existsSync(file))
      .flatMap((file) =>
        staticImports(file)
          .filter((f) => f.endsWith('.json') && !f.endsWith('/en.json'))
          .map((f) => `${rel(file)} -> ${rel(f)}`),
      )
    expect(offenders).toEqual([])
  })
})
