// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import ts from 'typescript'
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { FEATURE_VIEWS } from './registry'
import { CONSOLE_ENTRIES, PLACED_MODULES } from './module-spec.gen'

/**
 * THE EDITION SEAM OF THE CONSOLE.
 *
 * The Community console is what the export builds: `ci/edition-paths.tsv` places every
 * console folder, and the export withholds each path a paid line matches unless a
 * `path` line of ci/edition-export-debt.txt still carries it. So the
 * Community registry is the `./*\/views.tsx` collection, and a folder placed above
 * Community declares its views in `edition-views.tsx`, which only a tree that holds the
 * folder (this development tree, the licensed build assembled from it) registers.
 *
 * The manifest is withheld from the export itself: where it is absent (the exported
 * tree) the checks that read it say so and the rest still run.
 */
const WEB = resolve(__dirname, '../..')
const ROOT = resolve(WEB, '..')
const MANIFEST = join(ROOT, '.github/ci/edition-paths.tsv')
const HAS_MANIFEST = existsSync(MANIFEST)
/** A licensed build tree carries the commercial enterprise/ module and its own console
 * files beside this tree's: the export is made from this tree alone, so what it
 * withholds is asked of this tree only. */
const LICENSED_ASSEMBLY = existsSync(join(ROOT, 'enterprise'))

type Line = { pattern: string; edition: string; rows: string[] }
const LINES: Line[] = HAS_MANIFEST
  ? readFileSync(MANIFEST, 'utf8')
      .split('\n')
      .filter((line) => line && !line.startsWith('#'))
      .slice(1)
      .map((line) => {
        const [pattern = '', edition = '', rows = ''] = line.split('\t')
        return { pattern, edition, rows: rows.split(',') }
      })
  : []

/** Each manifest glob compiled once: the import walk below asks the manifest about every
 * file and every import it resolves. */
const GLOBS = new Map<string, RegExp>()

function globRegExp(pattern: string): RegExp {
  const known = GLOBS.get(pattern)
  if (known) return known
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
  const compiled = new RegExp(`^${body}$`)
  GLOBS.set(pattern, compiled)
  return compiled
}

function matches(path: string, pattern: string): boolean {
  if (pattern.endsWith('/')) return path.startsWith(pattern)
  if (/[*?[]/.test(pattern)) return globRegExp(pattern).test(path)
  return path === pattern
}

/** Paid when any line above Community matches (the export's own rule: paid dominates). */
function paid(path: string): boolean {
  return LINES.some(
    (line) => line.edition !== 'community' && matches(path, line.pattern),
  )
}

/** The paid paths the export still carries (ci/edition-export-debt.txt, `path` lines): a
 * debt that may only shrink, withheld by the package that removes its line. */
const DEBT_FILE = join(ROOT, '.github/ci/edition-export-debt.txt')
const DEBT = new Set(
  existsSync(DEBT_FILE)
    ? readFileSync(DEBT_FILE, 'utf8')
        .split('\n')
        .filter((line) => line.startsWith('path\t'))
        .map((line) => line.slice('path\t'.length))
    : [],
)

/** What the export withholds: a paid path that is not in the debt. Asked once per path. */
const WITHHELD = new Map<string, boolean>()
function withheld(path: string): boolean {
  let known = WITHHELD.get(path)
  if (known === undefined) {
    known = paid(path) && !DEBT.has(path)
    WITHHELD.set(path, known)
  }
  return known
}

const COMMUNITY_VIEWS = import.meta.glob<readonly { id: string }[] | undefined>(
  './*/views.tsx',
  { eager: true, import: 'VIEWS' },
)
const EDITION_VIEWS = import.meta.glob<readonly { id: string }[]>(
  './*/edition-views.tsx',
  { eager: true, import: 'VIEWS' },
)

const featurePath = (key: string) => `web/src/features/${key.slice(2)}`

/** A view of a Community folder that a placed module's console_entries name, kept
 * Community by its own row while no paid line claims that row, as the export's own edition
 * gate keeps it. V9, the proof of origin of the running binary, is read through the
 * observability module in every edition (core/api/edition_routes.go openRoutes). */
const COMMUNITY_VIEWS_OF_PAID_MODULES: Readonly<Record<string, string>> = {
  attestation: 'V9',
}
const PAID_ROWS = new Set(
  LINES.flatMap((line) => (line.edition === 'community' ? [] : line.rows)),
)
const keptCommunity = (id: string) =>
  Object.hasOwn(COMMUNITY_VIEWS_OF_PAID_MODULES, id) &&
  !PAID_ROWS.has(COMMUNITY_VIEWS_OF_PAID_MODULES[id]!)

/** Every view id a paid row owns: the edition folders' own, and the views of each module
 * the spec places above Community (the route gate's placement, module-spec.gen.ts), less
 * a view its own Community row keeps. */
const PAID_VIEW_IDS = new Set([
  ...Object.values(EDITION_VIEWS)
    .flat()
    .map((view) => view.id),
  ...Object.entries(CONSOLE_ENTRIES)
    .filter(([module]) => Object.hasOwn(PLACED_MODULES, module))
    .flatMap(([, views]) => views)
    .filter((id) => !keptCommunity(id)),
])

describe('the Community registry', () => {
  it('collects no views.tsx of a folder placed above Community', () => {
    if (!HAS_MANIFEST) return
    // The registry collects a views.tsx's `VIEWS`. The licensed build's overlay adds a
    // views.tsx to some paid folders whose `VIEWS` is empty, and registers those views
    // through extensions.ts: the registry collects nothing from such a file.
    const placed = Object.entries(COMMUNITY_VIEWS)
      .filter(([, views]) => (views?.length ?? 0) > 0)
      .map(([key]) => featurePath(key))
      .filter((path) => paid(path))
    expect(
      placed,
      'A console folder placed above Community declares its views in edition-views.tsx, ' +
        'never views.tsx: the Community registry collects every views.tsx.',
    ).toEqual([])
  })

  it('registers no view id of a paid row', () => {
    const community = Object.values(COMMUNITY_VIEWS)
      .flatMap((views) => views ?? [])
      .map((view) => view.id)
    expect(community.length).toBeGreaterThan(20)
    expect(community.filter((id) => PAID_VIEW_IDS.has(id))).toEqual([])
  })

  it('keeps each Community view of a placed module on a Community line of its own row', () => {
    for (const [id, row] of Object.entries(COMMUNITY_VIEWS_OF_PAID_MODULES)) {
      const placed = Object.entries(CONSOLE_ENTRIES).some(
        ([module, views]) =>
          Object.hasOwn(PLACED_MODULES, module) && views.includes(id),
      )
      expect(placed, `${id} is named by no placed module`).toBe(true)
      if (!HAS_MANIFEST) continue
      const folder = `web/src/features/${id}/`
      expect(paid(folder), folder).toBe(false)
      expect(
        LINES.some(
          (line) =>
            line.edition === 'community' &&
            matches(folder, line.pattern) &&
            line.rows.includes(row),
        ),
        `${folder} has no Community line naming ${row}`,
      ).toBe(true)
    }
  })

  it('keeps every edition-views.tsx on a paid line, so the export withholds it', () => {
    if (!HAS_MANIFEST) return
    expect(
      Object.keys(EDITION_VIEWS)
        .map(featurePath)
        .filter((path) => !paid(path)),
    ).toEqual([])
  })
})

describe('the tree that holds the edition folders (this tree, the licensed build)', () => {
  it('registers every edition view, with the edition the spec places it at', () => {
    if (!HAS_MANIFEST) return
    const editionViews = Object.values(EDITION_VIEWS).flat()
    expect(editionViews.length).toBeGreaterThan(20)
    for (const { id } of editionViews) {
      const view = FEATURE_VIEWS.find((v) => v.id === id)
      expect(view, id).toBeDefined()
      // Regression (A5-001): every view declared in an edition-views.tsx must resolve to a
      // non-Community minEdition so an unlicensed commercial binary never opens paid pages
      // in Community mode.
      expect(
        view?.minEdition,
        `edition-views.tsx entry "${id}" must resolve to a paid minEdition`,
      ).toMatch(/^(engineer|business|enterprise)$/)
      const module = Object.entries(CONSOLE_ENTRIES).find(([, views]) =>
        views.includes(id),
      )?.[0]
      if (module && Object.hasOwn(PLACED_MODULES, module))
        expect(view?.minEdition, id).toBe(PLACED_MODULES[module]!.edition)
    }
    // Pin exact edition matrix placements for the 10 views previously missing minEdition.
    const expectedMinEdition: Record<string, 'engineer' | 'business'> = {
      communications: 'engineer',
      communicationsInbox: 'engineer',
      communicationsNew: 'engineer',
      communicationsHandoffs: 'engineer',
      communicationsAdministration: 'engineer',
      protocolBindings: 'engineer',
      routinePolicies: 'engineer',
      sourceDiff: 'engineer',
      dashboards: 'business',
      storedBudgets: 'business',
    }
    for (const [id, edition] of Object.entries(expectedMinEdition)) {
      const view = FEATURE_VIEWS.find((v) => v.id === id)
      expect(view?.minEdition, id).toBe(edition)
    }
    expect(
      FEATURE_VIEWS.find((v) => v.id === 'storedBudgets')?.readsBelow,
    ).toBe(true)
  })
})

describe('the navigation labels', () => {
  const LOCALES = join(WEB, 'src/lib/i18n/locales')
  for (const locale of readdirSync(LOCALES)) {
    it(`keeps no label of a paid view in ${locale}/nav.json`, () => {
      const nav = JSON.parse(
        readFileSync(join(LOCALES, locale, 'nav.json'), 'utf8'),
      ) as Record<string, unknown>
      const keyed = ['items', 'descriptions'].flatMap((group) =>
        Object.keys((nav[group] as Record<string, unknown> | undefined) ?? {}),
      )
      expect(keyed.filter((key) => PAID_VIEW_IDS.has(key))).toEqual([])
    })
  }
})

// ── No file the export keeps imports a path it withholds ─────────────────────────────
const SOURCE = /\.(?:ts|tsx|mts|mjs|js)$/
const SKIP = new Set(['node_modules', 'dist', '.vite', 'coverage'])

function sources(dir: string, out: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    if (SKIP.has(name)) continue
    const path = join(dir, name)
    if (statSync(path).isDirectory()) sources(path, out)
    else if (SOURCE.test(name) && !name.endsWith('.d.ts')) out.push(path)
  }
  return out
}

/** Every module a file names: static, type-only, side-effect and dynamic imports,
 * re-exports, mocked modules and files it opens by URL. */
const SPECIFIER =
  /(?:\bfrom\s*|\bimport\s*\(\s*|\bimport\s+|\bvi\.(?:mock|doMock|importActual)\s*(?:<[^>]*>)?\s*\(\s*|\bnew\s+URL\s*\(\s*)(['"])([^'"\n]+)\1/g

const CANDIDATES = ['', '.ts', '.tsx', '.json', '/index.ts', '/index.tsx']

/** A specifier resolves the same from every file of one directory: resolved once each. */
const RESOLVED = new Map<string, string | null>()

function resolved(from: string, specifier: string): string | null {
  const key = `${dirname(from)}\0${specifier}`
  const known = RESOLVED.get(key)
  if (known !== undefined) return known
  const target = resolveFresh(from, specifier)
  RESOLVED.set(key, target)
  return target
}

function resolveFresh(from: string, specifier: string): string | null {
  const base = specifier.startsWith('@/')
    ? join(WEB, 'src', specifier.slice(2))
    : specifier.startsWith('.')
      ? resolve(dirname(from), specifier)
      : null
  if (!base) return null
  const bare = base.replace(/\?.*$/, '')
  for (const suffix of CANDIDATES) {
    const path = bare + suffix
    if (existsSync(path) && statSync(path).isFile()) return path
  }
  return bare
}

/** The reads that tolerate the path's absence, each held to say so: the edge, and the text
 * its file must still carry for the exemption to stand. */
const OPTIONAL_READS: Readonly<Record<string, string>> = {
  // Two Community tests stub the Skills client's selection read with a vi.mock factory, which
  // runs only where something imports the module: in the exported tree nothing does (the
  // SkillsSelection slot is empty there), so the factory never runs and nothing is resolved.
  // The guard is the factory's own line.
  'web/src/features/agent-tools/agent-tools-view.test.tsx -> web/src/features/skills/api.ts':
    'skillsApi: { ...real.skillsApi, selection: skillsSelection }',
  'web/src/features/first-hour/new-session-folder.test.tsx -> web/src/features/skills/api.ts':
    'skillsApi: { ...real.skillsApi, selection: skillsSelection }',
}

// A dependency is optional at a particular expression. Another import of the same
// file still has to resolve in the Community export.
function optionalRead(
  edge: string,
  source: string,
  match: RegExpMatchArray,
): boolean {
  const guard = OPTIONAL_READS[edge]
  if (!guard || match.index === undefined) return false
  if (!match[0].startsWith('vi.mock')) return false

  const tree = ts.createSourceFile(
    'caller.tsx',
    source,
    ts.ScriptTarget.Latest,
    true,
    ts.ScriptKind.TSX,
  )
  function factoryAt(node: ts.Node): boolean {
    if (
      ts.isCallExpression(node) &&
      node.getStart(tree) === match.index &&
      ts.isPropertyAccessExpression(node.expression) &&
      node.expression.expression.getText(tree) === 'vi' &&
      node.expression.name.text === 'mock'
    ) {
      const factory = node.arguments[1]
      return (
        !!factory &&
        ts.isArrowFunction(factory) &&
        factory.body.getText(tree).includes(guard)
      )
    }
    return (
      ts.forEachChild(node, (child) => factoryAt(child) || undefined) === true
    )
  }
  return factoryAt(tree)
}

describe('the console the export builds', () => {
  it('imports no path the export withholds (type-only imports count)', () => {
    if (!HAS_MANIFEST || LICENSED_ASSEMBLY) return
    const repo = (path: string) => relative(ROOT, path).split('\\').join('/')
    const roots = readdirSync(WEB)
      .filter((name) => /^(src|e2e[\w-]*|scripts)$/.test(name))
      .map((name) => join(WEB, name))
    const top = readdirSync(WEB)
      .filter((name) => SOURCE.test(name))
      .map((name) => join(WEB, name))
    const found: string[] = []
    for (const file of [...roots.flatMap((dir) => sources(dir)), ...top]) {
      if (withheld(repo(file))) continue
      const source = readFileSync(file, 'utf8')
      for (const match of source.matchAll(SPECIFIER)) {
        const target = resolved(file, match[2]!)
        if (!target || !withheld(repo(target))) continue
        const edge = `${repo(file)} -> ${repo(target)}`
        if (optionalRead(edge, source, match)) continue
        found.push(edge)
      }
    }
    expect(
      [...new Set(found)].sort(),
      'A file the export keeps cannot import a withheld path (a read that tolerates ' +
        'its absence is listed in OPTIONAL_READS): the exported console ' +
        'would not build. Reach the capability through the edition seam ' +
        '(features/edition-slots.ts) or move the file into its paid folder.',
    ).toEqual([])
    // About 2,300 files and 20,000 imports: a loaded runner needs more than the default 30 s.
  }, 120_000)

  it('refuses a static import alongside an optional skills mock of the same module', () => {
    const modulePath = '@/features/skills/api'
    const edge =
      'web/src/features/first-hour/new-session-folder.test.tsx -> web/src/features/skills/api.ts'
    const source = `
      vi.mock('${modulePath}', async (orig) => {
        const real = await orig()
        return { ...real, skillsApi: { ...real.skillsApi, selection: skillsSelection } }
      })
      import { skillsApi } from '${modulePath}'
      vi.mock('${modulePath}', () => ({}))
    `
    const imports = [...source.matchAll(SPECIFIER)]
    expect(imports.map((match) => optionalRead(edge, source, match))).toEqual([
      true,
      false,
      false,
    ])
  })

  // Each exemption is real: its file still carries the guard that tolerates the absence,
  // and the export withholds the path it reads.
  it('lists only reads that tolerate absence, as their files still do', () => {
    if (!HAS_MANIFEST) return
    for (const [edge, guard] of Object.entries(OPTIONAL_READS)) {
      const [from, to] = edge.split(' -> ') as [string, string]
      const source = readFileSync(join(ROOT, from), 'utf8')
      const matches = [...source.matchAll(SPECIFIER)].filter((match) => {
        const target = resolved(join(ROOT, from), match[2]!)
        return target === join(ROOT, to) && optionalRead(edge, source, match)
      })
      expect(matches, guard).toHaveLength(1)
      expect(withheld(to), `${to} is withheld from the export`).toBe(true)
    }
  })
})

// ── Every Community view loads a page placed at Community ─────────────────────────────
describe('the Community console views', () => {
  // The debt carries a paid file into the export only until its line burns. A Community
  // view whose page is placed above Community then has no page in the Community console:
  // /identity loaded identity-view.tsx, a Business file, so People, the invitation, roles,
  // API tokens and TOTP lived only on debt. A
  // Community feature stays in Community, so the debt does not count here.
  it('load no page from a file placed above Community, debt or not', () => {
    if (!HAS_MANIFEST || LICENSED_ASSEMBLY) return
    const repo = (path: string) => relative(ROOT, path).split('\\').join('/')
    const found: string[] = []
    const views = Object.keys(COMMUNITY_VIEWS)
    expect(views.length).toBeGreaterThan(20)
    for (const key of views) {
      const file = join(__dirname, key)
      if (paid(repo(file))) continue
      for (const match of readFileSync(file, 'utf8').matchAll(SPECIFIER)) {
        const target = resolved(file, match[2]!)
        if (target && paid(repo(target)))
          found.push(`${repo(file)} -> ${repo(target)}`)
      }
    }
    expect(
      [...new Set(found)].sort(),
      'A Community views.tsx loads its page from a file ci/edition-paths.tsv places at ' +
        'Community. Move the Community parts into such a file and reach the paid parts ' +
        'through the edition seam (features/edition-slots.ts).',
    ).toEqual([])
  })
})

// ── No Community console file imports a file placed above Community ──────────────────
/** The edges a Community console file still has to a file `ci/edition-paths.tsv` places above
 * Community (the edition sweep, rows E2 and E5 to E7, and the identity and
 * Roles pages). Each is a defect to build and none is a decision: the file ships today only
 * because the paid file is in `ci/edition-export-debt.txt`, and the exported console stops
 * building the day that line burns. The list only shrinks: a fixed edge is removed here in
 * the PR that fixes it, and the test fails on a stale line as it fails on a new edge. Test
 * files are not walked: they mock or spy on a paid module to drive the Community file, and
 * move with the debt line that burns the module. */
const COMMUNITY_TO_PAID_EDGES: readonly string[] = []

describe('the Community console files', () => {
  it('import no file placed above Community, but the edges listed (which only shrink)', () => {
    if (!HAS_MANIFEST || LICENSED_ASSEMBLY) return
    const repo = (path: string) => relative(ROOT, path).split('\\').join('/')
    const found: string[] = []
    for (const file of sources(join(WEB, 'src/features'))) {
      if (/\.test\.[jt]sx?$/.test(file) || paid(repo(file))) continue
      for (const match of readFileSync(file, 'utf8').matchAll(SPECIFIER)) {
        const target = resolved(file, match[2]!)
        if (target && paid(repo(target)))
          found.push(`${repo(file)} -> ${repo(target)}`)
      }
    }
    expect(
      [...new Set(found)].sort(),
      'A console file placed at Community cannot import a file placed above it: the export ' +
        'ships it only while the paid file is in ci/edition-export-debt.txt. Reach the paid ' +
        'part through the edition seam (features/edition-slots.ts), or move the piece a ' +
        'Community row needs into a Community folder, unchanged. A line fixed since is ' +
        'removed from COMMUNITY_TO_PAID_EDGES.',
    ).toEqual([...COMMUNITY_TO_PAID_EDGES].sort())
  }, 120_000)
})
