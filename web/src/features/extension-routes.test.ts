// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Playwright loads its specs with Node, not with the app's bundler. In the Business console
// ./extensions.ts is the whole composition of the edition views (React, i18n, JSON catalogs
// imported without an import attribute), and Node refuses to load it: one spec that reached it
// left Playwright with no test at all in the assembled tree. The specs read the edition route
// witnesses from ./extension-routes.ts, which is data in every edition.
/// <reference types="node" />
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const WEB = resolve(__dirname, '../..')
const COMPOSITION = resolve(WEB, 'src/features/extensions.ts')
const WITNESSES = resolve(WEB, 'src/features/extension-routes.ts')

// `import … from` and `export … from` that run; `import type` and `export type` are erased.
const RUNTIME_IMPORT =
  /^\s*(?:import|export)\s+(?!type\s)(?:[^'";]*?\sfrom\s+)?['"]([^'"]+)['"]/gm

function runtimeImports(file: string): string[] {
  return [...readFileSync(file, 'utf8').matchAll(RUNTIME_IMPORT)].map(
    (m) => m[1],
  )
}

function resolveImport(from: string, spec: string): string | undefined {
  let base: string
  if (spec.startsWith('@/')) base = resolve(WEB, 'src', spec.slice(2))
  else if (spec.startsWith('.')) base = resolve(dirname(from), spec)
  else return undefined
  for (const candidate of [
    base,
    `${base}.ts`,
    `${base}.tsx`,
    join(base, 'index.ts'),
    join(base, 'index.tsx'),
  ]) {
    if (existsSync(candidate) && statSync(candidate).isFile()) return candidate
  }
  return undefined
}

// The specs of playwright.config.ts (testDir ./e2e), which scripts/web-e2e.sh and
// scripts/web-e2e-demo.sh run against a real engine of any edition; what they import is
// followed from there. The hermetic suites of the other configs render the Community console.
function nodeReaders(): string[] {
  const files: string[] = []
  const walk = (dir: string) => {
    for (const name of readdirSync(dir)) {
      const path = join(dir, name)
      if (statSync(path).isDirectory()) walk(path)
      else if (/\.tsx?$/.test(name)) files.push(path)
    }
  }
  walk(join(WEB, 'e2e'))
  return files
}

// The chain from `start` to the composition, or undefined when none of its runtime imports reaches it.
function chainToComposition(start: string): string[] | undefined {
  const parent = new Map<string, string | undefined>([[start, undefined]])
  const queue = [start]
  while (queue.length > 0) {
    const file = queue.shift() as string
    if (file === COMPOSITION) {
      const chain: string[] = []
      for (let at: string | undefined = file; at; at = parent.get(at))
        chain.push(relative(WEB, at))
      return chain.reverse()
    }
    if (!/\.tsx?$/.test(file)) continue
    for (const spec of runtimeImports(file)) {
      const next = resolveImport(file, spec)
      if (next && !parent.has(next)) {
        parent.set(next, file)
        queue.push(next)
      }
    }
  }
  return undefined
}

describe('the edition route witnesses that Node reads', () => {
  it('no spec of the e2e suite, nor what it imports, reaches the console composition', () => {
    const chains = nodeReaders().flatMap((file) => {
      const chain = chainToComposition(file)
      return chain ? [chain.join(' -> ')] : []
    })
    expect(chains).toEqual([])
  })

  it('extension-routes.ts imports only other route witnesses, which import nothing', () => {
    for (const spec of runtimeImports(WITNESSES)) {
      expect(spec, `extension-routes.ts imports ${spec}`).toMatch(
        /^\.\/[a-z0-9-]+\/routes(\.ts)?$/,
      )
      const target = resolveImport(WITNESSES, spec)
      expect(target, `${spec} resolves`).toBeDefined()
      expect(
        runtimeImports(target as string),
        `${spec} imports at run time`,
      ).toEqual([])
    }
  })
})
