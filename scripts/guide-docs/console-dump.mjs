// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// console-dump.mjs — STAGE 1 of the console-guide gate: enumerate the console's routes
// from the console's own sources, as JSON, so the renderer never has to read TypeScript.
//
// WHY A SEPARATE STAGE, and why TypeScript and not a scan. The roster the guide must
// cover is `web/src/features/route-census.json` — 57 paths, append-only, and pinned
// against the BUILT ROUTER by registry.route-conservation.test.ts, which is why this
// file does not re-derive the roster. What the census does NOT carry is what an operator
// needs to be told about each screen: its stable id (the i18n key), the RBAC permission
// the route demands, and the docs page the console's own help link points at. Those live
// as object-literal properties in web/src/features/registry.tsx, and the only honest way
// to read a property out of TypeScript is the TypeScript compiler. A regex over that file
// would report a permission for a view whose `permission:` line sits inside a comment,
// and would miss one written across two lines by the formatter.
//
// It parses with the SAME compiler the console is built with (web/node_modules), the
// discipline scripts/check-console-perms.mjs established: a guard that parses the console
// with a different compiler is reading a different language than the one that ships.
//
// It DUMPS; it does not judge. Every comparison — census against registry, catalog
// against roster, page against render — belongs to the Go half, which owns the verdict
// and the exit codes. This stage has exactly two outcomes: JSON on stdout, or a
// diagnosed failure on stderr with exit 2 (CANNOT LOOK). It never prints a partial
// roster: an empty or suspiciously small FEATURE_VIEWS is a failure, not a dump.
//
// Usage:
//   node scripts/guide-docs/console-dump.mjs [--root DIR]
// Exit: 0 JSON written · 2 could not enumerate (cause named). There is no exit 1: this
// stage has no opinion about whether the docs are right.

import { existsSync, readdirSync, readFileSync } from 'node:fs'
import path from 'node:path'
import process from 'node:process'
import { fileURLToPath, pathToFileURL } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const argv = process.argv.slice(2)
let ROOT = path.resolve(HERE, '..', '..')
for (let i = 0; i < argv.length; i++) {
  if (argv[i] === '--root') {
    if (!argv[i + 1]) die('--root needs a directory')
    ROOT = path.resolve(argv[i + 1])
    i++
  } else {
    die(`unknown argument ${argv[i]}`)
  }
}
const WEB = path.join(ROOT, 'web')

// A tree that mounts fewer views than this is not a console — it is a fixture, a failed
// checkout or a parse that silently matched nothing. The floor is deliberately far below
// today's 52 registry entries so ordinary product work never trips it, and far above zero
// so "I parsed nothing" can never be dumped as "the console has no screens".
const MIN_VIEWS = 20

function die(msg) {
  process.stderr.write(`console-dump: CANNOT LOOK — ${msg}\n`)
  process.exit(2)
}

// --- the compiler, from the console's own node_modules -----------------------------
async function resolveTypeScript() {
  for (const base of [path.join(WEB, 'node_modules'), path.join(ROOT, 'node_modules')]) {
    const direct = path.join(base, 'typescript', 'lib', 'typescript.js')
    if (existsSync(direct)) return direct
    const store = path.join(base, '.pnpm')
    if (!existsSync(store)) continue
    let hit
    try {
      hit = readdirSync(store)
        .filter((d) => d.startsWith('typescript@'))
        .sort()
        .pop()
    } catch {
      continue
    }
    if (hit) {
      const p = path.join(store, hit, 'node_modules', 'typescript', 'lib', 'typescript.js')
      if (existsSync(p)) return p
    }
  }
  die(
    'no TypeScript compiler under web/node_modules or node_modules; run `pnpm --dir web ' +
      'install`. Refusing to guess: without the compiler the console was never read',
  )
}

const ts = (await import(pathToFileURL(await resolveTypeScript()).href)).default

function parseFile(rel) {
  const abs = path.join(ROOT, rel)
  if (!existsSync(abs)) die(`${rel} does not exist, so the console's routes were never read`)
  let text
  try {
    text = readFileSync(abs, 'utf8')
  } catch (e) {
    die(`${rel} is unreadable: ${e.message}`)
  }
  const source = ts.createSourceFile(abs, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  if (source.parseDiagnostics.length) die(`${rel} has invalid syntax; refusing to dump a partial roster`)
  return source
}

/** The literal value of an object-literal property, or undefined when it is not a literal. */
function literal(obj, name) {
  for (const p of obj.properties) {
    if (!ts.isPropertyAssignment(p)) continue
    const key = ts.isIdentifier(p.name) || ts.isStringLiteral(p.name) ? p.name.text : null
    if (key !== name) continue
    const v = p.initializer
    if (ts.isStringLiteral(v) || ts.isNoSubstitutionTemplateLiteral(v)) return v.text
    if (v.kind === ts.SyntaxKind.TrueKeyword) return true
    if (v.kind === ts.SyntaxKind.FalseKeyword) return false
    return undefined
  }
  return undefined
}

/** Whether the property is present at all — "absent" and "not a literal" are different. */
function hasProp(obj, name) {
  return obj.properties.some(
    (p) =>
      ts.isPropertyAssignment(p) &&
      (ts.isIdentifier(p.name) || ts.isStringLiteral(p.name)) &&
      p.name.text === name,
  )
}

function where(node, sf) {
  const { line } = sf.getLineAndCharacterOfPosition(node.getStart(sf))
  return `${path.relative(ROOT, sf.fileName)}:${line + 1}`
}

// Only erase syntax that cannot change the value. Calls are matched separately.
function unwrap(node) {
  while (node && (ts.isParenthesizedExpression(node) || ts.isSatisfiesExpression(node))) {
    node = node.expression
  }
  return node
}

function methodCall(node, name) {
  return node && ts.isCallExpression(node) && !node.questionDotToken &&
    !node.typeArguments?.length && node.arguments.length === 1 &&
    ts.isPropertyAccessExpression(node.expression) && !node.expression.questionDotToken &&
    node.expression.name.text === name
}

function freezeArgument(node) {
  if (!methodCall(node, 'freeze')) return null
  const receiver = node.expression.expression
  return ts.isIdentifier(receiver) && receiver.text === 'Object' ? node.arguments[0] : null
}

// Accept the literal roster, or its exact immutable production construction:
// Object.freeze((literal satisfies FeatureView[]).map((view) => Object.freeze(view))).
// This reads syntax; it never executes a wrapper, callback or registry initializer.
function registryArray(initializer) {
  if (initializer && ts.isArrayLiteralExpression(initializer)) return initializer
  const mapped = freezeArgument(initializer)
  if (!methodCall(mapped, 'map')) return null
  const array = unwrap(mapped.expression.expression)
  if (!array || !ts.isArrayLiteralExpression(array)) return null
  const callback = mapped.arguments[0]
  if (!ts.isArrowFunction(callback) || callback.modifiers?.length || callback.parameters.length !== 1) return null
  const parameter = callback.parameters[0]
  if (!ts.isIdentifier(parameter.name) || parameter.initializer || parameter.dotDotDotToken || parameter.questionToken) return null
  const frozen = freezeArgument(callback.body)
  if (!frozen || !ts.isIdentifier(frozen) || frozen.text !== parameter.name.text) return null
  return array
}

// --- FEATURE_VIEWS -----------------------------------------------------------------
const REGISTRY_REL = 'web/src/features/registry.tsx'
const registry = parseFile(REGISTRY_REL)

let viewsArray = null
for (const stmt of registry.statements) {
  if (!ts.isVariableStatement(stmt)) continue
  for (const d of stmt.declarationList.declarations) {
    if (!ts.isIdentifier(d.name) || d.name.text !== 'FEATURE_VIEWS') continue
    viewsArray = registryArray(d.initializer)
    if (!viewsArray) {
      die(`${REGISTRY_REL} declares FEATURE_VIEWS not as an array literal or its supported immutable wrapper, so it could not be walked`)
    }
  }
}
if (!viewsArray) die(`${REGISTRY_REL} declares no FEATURE_VIEWS, so no console route was enumerated`)

// Resolve only a named value import of an exported, module-level frozen literal.
// Never execute imported code or treat an unreadable spread as an empty extension.
function importedArray(spread) {
  const location = where(spread, registry)
  const refuse = (cause) =>
    die(
      `a FEATURE_VIEWS element at ${location} is not an object literal or a supported imported frozen array: ${cause}`,
    )
  if (!ts.isIdentifier(spread.expression))
    refuse('the spread is not a named import')
  const name = spread.expression.text
  const imports = []
  for (const stmt of registry.statements) {
    if (!ts.isImportDeclaration(stmt) || stmt.importClause?.isTypeOnly) continue
    const bindings = stmt.importClause?.namedBindings
    if (!bindings || !ts.isNamedImports(bindings)) continue
    for (const binding of bindings.elements) {
      if (binding.name.text === name && !binding.isTypeOnly)
        imports.push({ stmt, binding })
    }
  }
  if (imports.length !== 1)
    refuse(`spread "${name}" has no unique named value import`)
  const { stmt, binding } = imports[0]
  if (
    !ts.isStringLiteral(stmt.moduleSpecifier) ||
    !stmt.moduleSpecifier.text.startsWith('.')
  ) {
    refuse(`spread "${name}" does not import a relative source file`)
  }
  const importedPath = path.resolve(
    path.dirname(registry.fileName),
    stmt.moduleSpecifier.text,
  )
  if (!importedPath.startsWith(ROOT + path.sep))
    refuse(`spread "${name}" imports outside the source tree`)
  const candidates = path.extname(importedPath)
    ? [importedPath]
    : [importedPath + '.ts', importedPath + '.tsx']
  const files = candidates.filter(existsSync)
  if (files.length !== 1)
    refuse(
      `spread "${name}" has no unique source file at ${stmt.moduleSpecifier.text}`,
    )
  const source = parseFile(path.relative(ROOT, files[0]))
  const exportedName = binding.propertyName?.text ?? binding.name.text
  const declarations = []
  for (const statement of source.statements) {
    if (!ts.isVariableStatement(statement)) continue
    if (!(statement.declarationList.flags & ts.NodeFlags.Const)) continue
    if (
      !statement.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword)
    )
      continue
    for (const declaration of statement.declarationList.declarations) {
      if (
        ts.isIdentifier(declaration.name) &&
        declaration.name.text === exportedName
      )
        declarations.push(declaration)
    }
  }
  if (declarations.length !== 1)
    refuse(`"${exportedName}" is not a unique module-level exported const`)
  const array = freezeArgument(declarations[0].initializer)
  if (!array || !ts.isArrayLiteralExpression(array)) {
    refuse(
      `"${exportedName}" is not Object.freeze([...]) with an array literal`,
    )
  }
  return { array, source }
}

// Resolve a spread of a module-level const collected by `import.meta.glob('./*/<file>',
// { eager: true, import: '<NAME>' })`: the built-in views, one `features/<dir>/views.tsx`
// per directory. Each matching file must export NAME as an array literal. The glob is
// expanded from the file system here, the way Vite expands it; nothing is executed.
function globbedArrays(spread) {
  const location = where(spread, registry)
  const refuse = (cause) =>
    die(`a FEATURE_VIEWS element at ${location} is not a supported directory collection: ${cause}`)
  if (!ts.isIdentifier(spread.expression)) return null
  const name = spread.expression.text
  let initializer = null
  for (const stmt of registry.statements) {
    if (!ts.isVariableStatement(stmt) || !(stmt.declarationList.flags & ts.NodeFlags.Const)) continue
    for (const d of stmt.declarationList.declarations) {
      if (ts.isIdentifier(d.name) && d.name.text === name) initializer = d.initializer
    }
  }
  if (!initializer) return null
  const globs = []
  ;(function walk(node) {
    if (
      ts.isCallExpression(node) &&
      ts.isPropertyAccessExpression(node.expression) &&
      node.expression.name.text === 'glob' &&
      ts.isMetaProperty(node.expression.expression)
    ) {
      globs.push(node)
    }
    ts.forEachChild(node, walk)
  })(initializer)
  // The Community registry (`./*/views.tsx`) and, in a tree that holds them, the edition
  // folders' (`./*/edition-views.tsx`): one glob each, read in that order.
  if (globs.length === 0) refuse(`"${name}" holds no import.meta.glob call`)
  const dir = path.dirname(registry.fileName)
  const out = []
  for (const glob of globs) {
    const [pattern, options] = glob.arguments
    const match = pattern && ts.isStringLiteral(pattern) && /^\.\/\*\/([\w.-]+\.tsx?)$/.exec(pattern.text)
    if (!match) refuse(`"${name}" globs something other than './*/<file>'`)
    const exportedName = options && ts.isObjectLiteralExpression(options) && literal(options, 'import')
    if (typeof exportedName !== 'string' || literal(options, 'eager') !== true) {
      refuse(`"${name}" is not an eager glob of one named export`)
    }
    for (const sub of readdirSync(dir).sort()) {
      const abs = path.join(dir, sub, match[1])
      if (!existsSync(abs)) continue
      const source = parseFile(path.relative(ROOT, abs))
      const declarations = []
      for (const statement of source.statements) {
        if (!ts.isVariableStatement(statement)) continue
        if (!(statement.declarationList.flags & ts.NodeFlags.Const)) continue
        if (!statement.modifiers?.some((m) => m.kind === ts.SyntaxKind.ExportKeyword)) continue
        for (const declaration of statement.declarationList.declarations) {
          if (ts.isIdentifier(declaration.name) && declaration.name.text === exportedName)
            declarations.push(declaration)
        }
      }
      if (declarations.length !== 1) {
        refuse(`${path.relative(ROOT, abs)} has no unique exported const "${exportedName}"`)
      }
      const array = unwrap(declarations[0].initializer)
      if (!array || !ts.isArrayLiteralExpression(array)) {
        refuse(`${path.relative(ROOT, abs)} "${exportedName}" is not an array literal`)
      }
      out.push({ array, source })
    }
  }
  if (out.length === 0) refuse(`"${name}" matched no file of its globs`)
  return out
}

// NAV_AREAS is the console's one navigation structure, read here once. Its order is the
// guide's section order, carried through rather than restated in the renderer: an order
// written twice is an order that will disagree with itself the first time an area is added,
// and the guide's headings would stop matching All areas, which an operator is reading.
// Each area's path is also a mounted route, an area directory (see the standalone routes).
let areaOrder = null
const areaRoutes = []
for (const stmt of registry.statements) {
  if (!ts.isVariableStatement(stmt)) continue
  for (const d of stmt.declarationList.declarations) {
    if (!ts.isIdentifier(d.name) || d.name.text !== 'NAV_AREAS') continue
    const array = unwrap(d.initializer)
    if (!array || !ts.isArrayLiteralExpression(array)) {
      die(`${REGISTRY_REL} declares NAV_AREAS but not as an array literal`)
    }
    areaOrder = array.elements.map((e) => {
      const id = ts.isObjectLiteralExpression(e) ? literal(e, 'id') : undefined
      if (typeof id !== 'string' || id === '') die(`${REGISTRY_REL} NAV_AREAS holds an area without a literal id at ${where(e, registry)}`)
      const p = literal(e, 'path')
      if (typeof p !== 'string' || p === '') die(`a NAV_AREAS entry at ${where(e, registry)} has no literal path`)
      areaRoutes.push({ path: p, parent: 'appRoute', authenticated: true, where: where(e, registry) })
      return id
    })
  }
}
if (!areaOrder || areaOrder.length === 0) {
  die(`${REGISTRY_REL} declares no NAV_AREAS, so the guide has no section order and no area directories`)
}

/** A view's area from its literal `navigation`: '' for the root of the structure. */
function areaOf(el, id, source) {
  const prop = el.properties.find(
    (p) =>
      ts.isPropertyAssignment(p) &&
      (ts.isIdentifier(p.name) || ts.isStringLiteral(p.name)) &&
      p.name.text === 'navigation',
  )
  const init = prop && unwrap(prop.initializer)
  const obj = init && (unwrap(freezeArgument(init)) ?? init)
  if (!obj || !ts.isObjectLiteralExpression(obj)) {
    die(`FEATURE_VIEWS entry "${id}" at ${where(el, source)} declares no literal navigation, so its place is unknown`)
  }
  const kind = literal(obj, 'kind')
  if (kind === 'root') return ''
  const area = literal(obj, 'areaId')
  if ((kind !== 'feature' && kind !== 'detail') || typeof area !== 'string' || area === '') {
    die(`FEATURE_VIEWS entry "${id}" at ${where(el, source)} writes its navigation place in a form this dump cannot read`)
  }
  return area
}

const views = []
const entries = []
for (const el of viewsArray.elements) {
  if (ts.isSpreadElement(el)) {
    const arrays = globbedArrays(el) ?? [importedArray(el)]
    for (const { array, source } of arrays)
      for (const entry of array.elements) entries.push({ el: entry, source })
  } else {
    entries.push({ el, source: registry })
  }
}
for (const { el, source } of entries) {
  if (!ts.isObjectLiteralExpression(el)) {
    die(`a FEATURE_VIEWS element at ${where(el, source)} is not an object literal; refusing to dump a partial roster`)
  }
  const id = literal(el, 'id')
  const routePath = literal(el, 'path')
  if (typeof id !== 'string' || id === '') die(`a FEATURE_VIEWS entry at ${where(el, source)} has no literal id`)
  if (typeof routePath !== 'string' || routePath === '') {
    die(`FEATURE_VIEWS entry "${id}" at ${where(el, source)} has no literal path`)
  }
  // A property that EXISTS but is not a literal is a finding, never a silent absence:
  // "this view needs no permission" and "this view's permission was computed and I
  // could not read it" are opposite facts and must not collapse into the same dump.
  for (const field of ['permission', 'helpHref', 'yieldsTo']) {
    if (hasProp(el, field) && literal(el, field) === undefined) {
      die(`FEATURE_VIEWS entry "${id}" at ${where(el, source)} writes ${field} as a non-literal expression, which this dump cannot read`)
    }
  }
  views.push({
    id,
    path: routePath,
    area: areaOf(el, id, source),
    permission: literal(el, 'permission') ?? '',
    helpHref: literal(el, 'helpHref') ?? '',
    hideInNav: literal(el, 'hideInNav') === true,
    yieldsTo: literal(el, 'yieldsTo') ?? '',
    where: where(el, source),
  })
}
// A view that yields its path to a view of a higher edition (`yieldsTo`, features/registry.tsx)
// is not mounted where the tree holds that view: the registry drops it, and so does this dump.
// A view that yields from a path of its own stays mounted there.
// A view that stays keeps its yieldsTo: in a tree without the edition folders the view it
// yields to is a row of scripts/console-guide-editions.tsv, which stage 2 reads (fromTable).
{
  const held = new Map(views.map((v) => [v.id, v.path]))
  for (let i = views.length - 1; i >= 0; i--) {
    if (views[i].yieldsTo && held.get(views[i].yieldsTo) === views[i].path) views.splice(i, 1)
  }
  for (const v of views) if (!v.yieldsTo) delete v.yieldsTo
}
if (views.length < MIN_VIEWS) {
  die(`FEATURE_VIEWS yielded only ${views.length} entries (floor ${MIN_VIEWS}); that is a parse that matched almost nothing, not a console`)
}

// --- the routes mounted OUTSIDE the registry ---------------------------------------
// The public legs (/login, /setup, /accept-invite, /status-page) and /settings are
// literal createRoute() calls in app/routes.tsx; the area directory paths come from the one
// NAV_AREAS read above. They are routes the operator can reach and the census records them,
// so a guide that covered only FEATURE_VIEWS would be short by those screens and would not
// know it; one that ROUTE_ALIASES redirects (0.5 retired the directories) is not a screen
// and is dropped from the output below.
// `getParentRoute: () => rootRoute` is what makes a leg public: rootRoute has no auth
// guard, appRoute is the guarded shell.
const ROUTES_REL = 'web/src/app/routes.tsx'
const routes = parseFile(ROUTES_REL)
const standalone = []
;(function walk(node) {
  if (
    ts.isCallExpression(node) &&
    ts.isIdentifier(node.expression) &&
    node.expression.text === 'createRoute' &&
    node.arguments.length === 1 &&
    ts.isObjectLiteralExpression(node.arguments[0])
  ) {
    const obj = node.arguments[0]
    const p = literal(obj, 'path')
    // The not-found catch-all '$' answers no address; the route conservation test excludes it too.
    if (typeof p === 'string' && p !== '' && p !== '$') {
      let parent = ''
      for (const prop of obj.properties) {
        if (!ts.isPropertyAssignment(prop)) continue
        const key = ts.isIdentifier(prop.name) ? prop.name.text : null
        if (key !== 'getParentRoute') continue
        const body = ts.isArrowFunction(prop.initializer) ? prop.initializer.body : null
        if (body && ts.isIdentifier(body)) parent = body.text
      }
      if (parent === '') {
        die(`a createRoute at ${where(node, routes)} mounts "${p}" with a parent this dump could not read`)
      }
      standalone.push({ path: p, parent, authenticated: parent !== 'rootRoute', where: where(node, routes) })
    }
  }
  ts.forEachChild(node, walk)
})(routes)

standalone.push(...areaRoutes)

// --- the census, carried through so the renderer reads ONE input --------------------
const CENSUS_REL = 'web/src/features/route-census.json'
const censusAbs = path.join(ROOT, CENSUS_REL)
if (!existsSync(censusAbs)) die(`${CENSUS_REL} does not exist, so there is no route roster to cover`)
let census
try {
  census = JSON.parse(readFileSync(censusAbs, 'utf8'))
} catch (e) {
  die(`${CENSUS_REL} is not valid JSON: ${e.message}`)
}
if (!Array.isArray(census?.paths) || census.paths.length === 0) {
  die(`${CENSUS_REL} carries no "paths" array, so the console roster is unknown`)
}
for (const p of census.paths) {
  if (typeof p !== 'string' || !p.startsWith('/')) die(`${CENSUS_REL} lists a path that is not a route: ${JSON.stringify(p)}`)
}

// --- redirects and the approved Business placement ---------------------------------
// The census keeps published history. A ROUTE_ALIASES source is mounted only as a
// redirect to its target, and census.business_paths are not mounted by Community
// (registry.route-conservation.test.ts excludes them the same way). Neither is a page
// the Community guide can describe, so neither is carried into the guide's census.
const business = new Set(census.business_paths ?? [])
for (const p of business) {
  if (typeof p !== 'string' || !census.paths.includes(p)) die(`${CENSUS_REL} lists a business path that is not in "paths": ${JSON.stringify(p)}`)
}
const aliasSources = new Set()
for (const stmt of registry.statements) {
  if (!ts.isVariableStatement(stmt)) continue
  for (const d of stmt.declarationList.declarations) {
    if (!ts.isIdentifier(d.name) || d.name.text !== 'ROUTE_ALIASES') continue
    let init = d.initializer
    // registry.tsx drops an alias whose source a FEATURE_VIEW mounts: `[...].filter(...)`.
    if (init && ts.isCallExpression(init) && ts.isPropertyAccessExpression(init.expression) && init.expression.name.text === 'filter') {
      init = init.expression.expression
    }
    if (!init || !ts.isArrayLiteralExpression(init)) {
      die(`${REGISTRY_REL} declares ROUTE_ALIASES not as an array literal (optionally filtered), so its redirects could not be read`)
    }
    for (const el of init.elements) {
      if (!ts.isObjectLiteralExpression(el)) die(`a ROUTE_ALIASES element at ${where(el, registry)} is not an object literal`)
      const from = literal(el, 'from')
      if (typeof from !== 'string' || !from.startsWith('/')) die(`a ROUTE_ALIASES element at ${where(el, registry)} has no literal "from" path`)
      if (!views.some((v) => v.path === from)) aliasSources.add(from)
    }
  }
}
// census.edition_paths are mounted only in a tree that holds their folder, and
// they stay in the guide's census in every tree: the Community export withholds the folders,
// and its guide takes those rows from scripts/console-guide-editions.tsv, which the tree that
// holds them writes. The dump carries each path's edition so stage 2 can tell the two apart;
// a lost edition view is reported there, never left out here.
const editions = census.edition_paths ?? {}
if (typeof editions !== 'object' || Array.isArray(editions)) die(`${CENSUS_REL} carries "edition_paths" that is not an object`)
for (const [p, edition] of Object.entries(editions)) {
  if (!census.paths.includes(p)) die(`${CENSUS_REL} lists an edition path that is not in "paths": ${JSON.stringify(p)}`)
  if (edition !== 'engineer' && edition !== 'business') die(`${CENSUS_REL} gives ${p} the edition ${JSON.stringify(edition)}, not engineer or business`)
}
const guideCensus = census.paths.filter((p) => !business.has(p) && !aliasSources.has(p))
const guideEditions = Object.fromEntries(
  guideCensus.filter((p) => Object.hasOwn(editions, p)).sort().map((p) => [p, editions[p]]),
)

process.stdout.write(
  JSON.stringify(
    {
      schema: 'olivares.console.routes/3',
      areaOrder,
      census: [...guideCensus].sort(),
      views: views.sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0)),
      // A retired area directory is an alias now (it redirects to its place), not a screen.
      standalone: standalone
        .filter((r) => !aliasSources.has(r.path))
        .sort((a, b) => (a.path < b.path ? -1 : a.path > b.path ? 1 : 0)),
      editions: guideEditions,
    },
    null,
    2,
  ) + '\n',
)
