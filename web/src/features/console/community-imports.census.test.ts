// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

/**
 * A COMMUNITY CONSOLE FILE IMPORTS NO PAID-PLACED FILE.
 *
 * `edition-seam.census.test.ts` refuses an import of a path the export withholds, and a
 * path in ci/edition-export-debt.txt is not withheld yet. So every paid-placed file a
 * Community console file imports is a hidden obligation: the day that debt row burns, the
 * Community console stops building. This census asks the placement itself, debt or not:
 * a file `ci/edition-paths.tsv` places at Community, in the three Community folders that
 * hold the shell and the administration (console, settings, navigation), imports no file
 * the manifest places above Community. The paid piece is reached through the edition slots
 * (features/edition-slots.ts); a pure piece that a Community row needs moves into a
 * Community-placed file.
 *
 * KNOWN_OPEN lists each edge that is still there, with why. The list may only shrink: an
 * entry whose edge is gone fails the second test, so the fix removes the line.
 */
const WEB = resolve(__dirname, '../../..')
const ROOT = resolve(WEB, '..')
const MANIFEST = join(ROOT, '.github/ci/edition-paths.tsv')
const HAS_MANIFEST = existsSync(MANIFEST)
const FOLDERS = ['console', 'settings', 'navigation']

const LINES = HAS_MANIFEST
  ? readFileSync(MANIFEST, 'utf8')
      .split('\n')
      .filter((line) => line && !line.startsWith('#'))
      .slice(1)
      .map((line) => {
        const [pattern = '', edition = ''] = line.split('\t')
        return { pattern, edition }
      })
  : []

const GLOBS = new Map<string, RegExp>()
function matches(path: string, pattern: string): boolean {
  if (pattern.endsWith('/')) return path.startsWith(pattern)
  if (!/[*?[]/.test(pattern)) return path === pattern
  let glob = GLOBS.get(pattern)
  if (!glob) {
    const body = pattern
      .split('')
      .map((c) =>
        c === '*'
          ? '[^/]*'
          : c === '?'
            ? '[^/]'
            : c.replace(/[.+^${}()|\\]/g, '\\$&'),
      )
      .join('')
    glob = new RegExp(`^${body}$`)
    GLOBS.set(pattern, glob)
  }
  return glob.test(path)
}

/** Paid when any line above Community matches (the export's own rule: paid dominates). */
const paid = (path: string) =>
  LINES.some(
    (line) => line.edition !== 'community' && matches(path, line.pattern),
  )

const SOURCE = /\.(?:ts|tsx|mts|mjs|js)$/
const TEST = /\.test\.tsx?$/

function sources(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) sources(path, out)
    else if (SOURCE.test(name) && !name.endsWith('.d.ts') && !TEST.test(name))
      out.push(path)
  }
  return out
}

/** Static, type-only, side-effect and dynamic imports, and re-exports. */
const SPECIFIER =
  /(?:\bfrom\s*|\bimport\s*\(\s*|\bimport\s+)(['"])([^'"\n]+)\1/g
const CANDIDATES = ['', '.ts', '.tsx', '.json', '/index.ts', '/index.tsx']

function resolved(from: string, specifier: string): string | null {
  const base = specifier.startsWith('@/')
    ? join(WEB, 'src', specifier.slice(2))
    : specifier.startsWith('.')
      ? resolve(dirname(from), specifier)
      : null
  if (!base) return null
  for (const suffix of CANDIDATES) {
    const path = base + suffix
    if (existsSync(path) && statSync(path).isFile()) return path
  }
  return base
}

function edges(): string[] {
  const repo = (path: string) => relative(ROOT, path).split('\\').join('/')
  const found = new Set<string>()
  for (const file of FOLDERS.flatMap((dir) =>
    sources(join(WEB, 'src/features', dir)),
  )) {
    if (paid(repo(file))) continue
    for (const match of readFileSync(file, 'utf8').matchAll(SPECIFIER)) {
      const target = resolved(file, match[2]!)
      if (target && paid(repo(target)))
        found.add(`${repo(file)} -> ${repo(target)}`)
    }
  }
  return [...found].sort()
}

/** The edges that stay, and why. Each is somebody's decision, not a pass. */
const KNOWN_OPEN: Readonly<Record<string, string>> = {}

describe('the Community console, settings and navigation', () => {
  it('imports no paid-placed file except the edges listed as open', () => {
    if (!HAS_MANIFEST) return
    expect(
      edges().filter((edge) => !Object.hasOwn(KNOWN_OPEN, edge)),
      'A file placed at Community cannot import a file placed above it: the export ' +
        'would withhold the import once its debt row burns. Reach the paid capability ' +
        'through features/edition-slots.ts, or move the pure piece a Community row ' +
        'needs into a Community-placed file (ci/edition-paths.tsv, with its row).',
    ).toEqual([])
  }, 60_000)

  it('lists only edges that still exist', () => {
    if (!HAS_MANIFEST) return
    const found = new Set(edges())
    expect(Object.keys(KNOWN_OPEN).filter((edge) => !found.has(edge))).toEqual(
      [],
    )
  }, 60_000)
})
