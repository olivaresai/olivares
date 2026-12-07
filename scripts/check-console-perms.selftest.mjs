// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Red-case battery for check-console-perms.mjs. A gate is only worth its runtime if
// it has been SEEN to fail, and seen to fail for the RIGHT case.
//
// Each case builds a throwaway console under TMPDIR — a real tsconfig, the REAL
// rbac.ts copied in (so can() behaves exactly as it does in production), fixture
// views, and an isolated Node executable that simulates the inventory command.
// The guard runs unmodified, including its exact `go run ./tools/permsdump` argv.
// This tests that boundary and its protocol, not the real Go inventory producer.
//
// export-closure: absent-by-design .github/ci/edition-export-debt.txt — a file name written into the throwaway repositories, never read from this checkout
// export-closure: absent-by-design modules/claudeadoption/api.go — a fixture module written into the throwaway repositories, never read from this checkout
// export-closure: absent-by-design modules/access-map/module.go — a fixture module written into the throwaway repositories, never read from this checkout
// export-closure: absent-by-design modules/health/api.go — a fixture module written into the throwaway repositories, never read from this checkout
// Nothing outside the temp dir is touched, and no test-only bypass is
// added to the guard to make this possible: a check with a back door for its own
// battery has a back door.
//
// TWO RULES THIS BATTERY FOLLOWS, both learned from guards in this repo that went
// quietly blind:
//
//   Assert IDENTITY, never cardinals. A battery that counts findings cannot see one
//   MOVE between fixtures: a clause that stops catching case A and starts
//   double-counting case B keeps the total. Every expectation below is the exact
//   set of (file:line, kind, permission) triples.
//
//   Every clause must be shown to be LOAD-BEARING. For each detection there is a
//   fixture that goes green when the defect is removed — so a clause that silently
//   stopped working would show up here as a case that no longer fails.
//
// Run: node scripts/check-console-perms.selftest.mjs   (task lint:console-perms-selftest)

import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const HERE = path.dirname(fileURLToPath(import.meta.url))
const REPO = path.resolve(HERE, '..')
const GUARD = path.join(HERE, 'check-console-perms.mjs')
const REAL_RBAC = fs.readFileSync(path.join(REPO, 'web', 'src', 'lib', 'auth', 'rbac.ts'), 'utf8')
const REAL_LICENSE_ENVELOPE = fs.readFileSync(path.join(REPO, 'core', 'license', 'envelope.go'), 'utf8')

// The stub inventory. Three permissions, one per declaration form that matters:
//   session:read        core, granted from viewer up (the CONCATENATED form)
//   voice:policy:admin  module + route, admin and up
//   authz:read          privileged: editor and up, NEVER viewer
const INVENTORY = {
  schema: 'olivares.permissions.inventory/1',
  roles: ['viewer', 'editor', 'admin', 'owner'],
  declared: {
    'session:read': { forms: ['core'], grants: { viewer: true, editor: true, admin: true, owner: true } },
    'session:write': { forms: ['core'], grants: { viewer: false, editor: true, admin: true, owner: true } },
    'voice:policy:admin': {
      forms: ['module:voice', 'route:voice'],
      grants: { viewer: false, editor: false, admin: true, owner: true },
    },
    'authz:read': {
      forms: ['privileged'],
      grants: { viewer: false, editor: true, admin: true, owner: true },
    },
  },
  modules: [{ namespace: 'sessions', routes: [{ method: 'GET', pattern: '/control', permission: 'session:read' }] }],
}

const TSCONFIG = {
  compilerOptions: {
    target: 'es2023',
    lib: ['ES2023', 'DOM', 'DOM.Iterable'],
    module: 'esnext',
    moduleResolution: 'bundler',
    allowImportingTsExtensions: true,
    verbatimModuleSyntax: true,
    moduleDetection: 'force',
    noEmit: true,
    jsx: 'react-jsx',
    // The throwaway console has no React. A JSX element whose runtime types cannot
    // be found gets NO contextual type, so `<Gate permission="…">` resolves to
    // nothing and the prop-fed fixture would pass for the wrong reason — it would
    // look clean because the checker went blind, not because the code is right.
    jsxImportSource: '@/jsx-shim',
    strict: true,
    skipLibCheck: true,
    paths: { '@/*': ['./src/*'], react: ['./src/react.ts'] },
  },
  include: ['src'],
}

// These fixtures deliberately resolve React from the installed web dependency graph.
// The positive controls below therefore fail if symbol identity cannot cross React's
// real declaration files; the local source stub remains useful to the older fixtures.
const INSTALLED_REACT_TSCONFIG = {
  ...TSCONFIG,
  compilerOptions: {
    ...TSCONFIG.compilerOptions,
    paths: { '@/*': ['./src/*'] },
  },
}

// The smallest thing that makes `jsx: react-jsx` type-check without React.
const JSX_SHIM = `
export namespace JSX {
  interface Element { readonly _brand: unique symbol }
  interface ElementChildrenAttribute { children: object }
  interface IntrinsicElements { [name: string]: Record<string, unknown> }
}
export declare function jsx(type: unknown, props: unknown, key?: unknown): JSX.Element
export declare function jsxs(type: unknown, props: unknown, key?: unknown): JSX.Element
export declare const Fragment: unique symbol
`

// A real module identity for the two React wrappers the guard understands. The body
// is deliberately ordinary: credit must come from resolving the export of `react`,
// including aliases/re-exports, rather than from the local spelling at a call site.
const REACT_STUB = `
export function useMemo<T>(factory: () => T, _deps: readonly unknown[]): T {
  return factory()
}
export function useCallback<T extends (...args: never[]) => unknown>(callback: T, _deps: readonly unknown[]): T {
  return callback
}
`

// A minimal auth context: the guard anchors can() on the AuthContextValue member
// and on rbac.ts's exported function, so both must exist for the fixtures to be
// realistic.
const CONTEXT_TSX = `
import { can as rbacCan } from './rbac'
export interface AuthContextValue {
  can: (permission: string, opts?: { tenant?: string | null }) => boolean
}
export function useAuth(): AuthContextValue {
  return { can: (p: string) => rbacCan(p, { principal: null, tenant: null }) }
}
`

// Two rbac.ts MUTANTS, for the divergence cases. Since can() became set membership and
// the guard drives it with the ENGINE's own set, divergence can no longer be staged from
// the inventory — it can only come from a can() that does something other than look the
// permission up. These are the two shapes that have actually shipped in this console:
// a verb tier regrown on top of the lookup, and a hand-written special case.
//
// Both keep the real signature and the real lookup, so the fixture that goes green is
// green because the defect is gone, not because the module stopped loading.
const RBAC_FAIL_OPEN_READ = `
export function can(permission: string, ctx: { principal: any; tenant: string | null }): boolean {
  const { principal, tenant } = ctx
  if (!principal) return false
  if (principal.superadmin) return true
  const grant = principal.grants.find((g: any) => g.tenant === tenant)
  if (!grant) return false
  // THE DEFECT: the old verb fallback, regrown on top of the set.
  if (permission.endsWith(':read')) return true
  return (grant.permissions ?? []).includes(permission)
}
export function roleInTenant(principal: any, tenant: string | null): string | null {
  return principal?.grants.find((g: any) => g.tenant === tenant)?.role ?? null
}
`

const RBAC_SYSTEM_SPECIAL_CASE = `
export function can(permission: string, ctx: { principal: any; tenant: string | null }): boolean {
  const { principal, tenant } = ctx
  if (!principal) return false
  if (principal.superadmin) return true
  // THE DEFECT: a hand-written special case that outranks the engine's answer.
  if (permission.startsWith('system:')) return false
  const grant = principal.grants.find((g: any) => g.tenant === tenant)
  if (!grant) return false
  return (grant.permissions ?? []).includes(permission)
}
export function roleInTenant(principal: any, tenant: string | null): string | null {
  return principal?.grants.find((g: any) => g.tenant === tenant)?.role ?? null
}
`

let failures = 0
const results = []

/** Build a throwaway repo and return its root. */
function makeRepo(
  files,
  {
    inventory = INVENTORY,
    brokenEngine = false,
    // Knobs that break the ENVIRONMENT rather than the console. Each exists because a
    // fail-closed guard with no case is a guard nobody has watched refuse.
    noTypescript = false,
    // A file at the compiler path that is not a compiler: found, then unloadable.
    fakeTypescript = null,
    unreadableCompiler = false,
    unreadableStore = false,
    noGoModule = false,
    noLicenseEnvelope = false,
    badInventoryJson = false,
    tsconfig = TSCONFIG, // null omits it; a string writes it verbatim (malformed JSON)
    rbac = REAL_RBAC, // null omits the file entirely
    context = CONTEXT_TSX,
  } = {},
) {
  const root = fs.mkdtempSync(path.join(process.env.TMPDIR || os.tmpdir(), 'console-perms-'))
  const write = (rel, body) => {
    const full = path.join(root, rel)
    fs.mkdirSync(path.dirname(full), { recursive: true })
    fs.writeFileSync(full, body)
  }
  // The guard resolves the TypeScript compiler from web/node_modules FIRST and the
  // repo root SECOND; point the throwaway repo at whichever the host actually has,
  // rather than installing a second copy.
  //
  // web/ FIRST, and not the root, because the root is the one this repo never fills:
  // the only thing `lint:console-perms` installs is `pnpm --dir web install`, and the
  // root package.json is commitlint-only and declares no typescript. Symlinking the
  // root made this battery pass on the ONE machine it was written on — a hub whose
  // root node_modules had been installed months earlier and whose pnpm store happened
  // to carry typescript@6.0.3 — and fail 33 of its 34 cases in every worktree
  // `scripts/new-session.sh` creates. Measured 2026-08-08: 1/34 here, 34/34 with the
  // root pointed at web's store. A battery that only goes green at home is a battery
  // that tests the home, and this one sits in the FAST path, where it would have
  // reddened every feature push.
  if (unreadableStore) {
    const store = path.join(root, 'web', 'node_modules', '.pnpm')
    fs.mkdirSync(store, { recursive: true })
    fs.chmodSync(store, 0o000)
  } else if (unreadableCompiler) {
    write('web/node_modules/typescript/lib/typescript.js', 'export default {}\n')
    fs.chmodSync(path.join(root, 'web', 'node_modules', 'typescript', 'lib', 'typescript.js'), 0o000)
  } else if (fakeTypescript != null) {
    write('web/node_modules/typescript/lib/typescript.js', fakeTypescript)
  } else if (!noTypescript) {
    const hostModules = [path.join(REPO, 'web', 'node_modules'), path.join(REPO, 'node_modules')]
    const src = hostModules.find((p) => fs.existsSync(path.join(p, '.pnpm')) || fs.existsSync(path.join(p, 'typescript')))
    if (!src) {
      throw new Error(
        'self-test cannot run: no typescript compiler under web/node_modules or node_modules. ' +
          'Run `pnpm --dir web install` (this is what task lint:console-perms does first). ' +
          'Refusing to run the battery against a host that cannot compile: every case would ' +
          'fail for the environment rather than for the property it asserts.',
      )
    }
    // Mirror it at the SAME depth the guard looks in, so the throwaway resolves the
    // way the real repo does instead of via a fallback the real repo never uses.
    const dest =
      src === hostModules[0] ? path.join(root, 'web', 'node_modules') : path.join(root, 'node_modules')
    fs.mkdirSync(path.dirname(dest), { recursive: true })
    fs.symlinkSync(src, dest, 'dir')
  }
  if (tsconfig !== null) {
    write(
      'web/tsconfig.app.json',
      typeof tsconfig === 'string' ? tsconfig : JSON.stringify(tsconfig, null, 2),
    )
  }
  write('web/src/jsx-shim/jsx-runtime.d.ts', JSX_SHIM)
  write('web/src/react.ts', REACT_STUB)
  if (rbac !== null) write('web/src/lib/auth/rbac.ts', rbac)
  if (!noLicenseEnvelope) write('core/license/envelope.go', REAL_LICENSE_ENVELOPE)
  write('web/src/lib/auth/context.tsx', context)
  for (const [rel, body] of Object.entries(files)) write(rel, body)

  // Only this fixture's child PATH sees the boundary stub. Production still runs Go.
  if (!noGoModule) write('cmd/olivares/go.mod', 'module olivares-selftest-stub\n\ngo 1.26.5\n')
  write('fixture-bin/go', `#!${process.execPath}
if (JSON.stringify(process.argv.slice(2)) !== '["run","./tools/permsdump"]') {
  process.stderr.write('unexpected inventory argv\\n'); process.exit(4)
}
${brokenEngine
    ? "process.stderr.write('permsdump: simulated failure\\n'); process.exit(3)"
    : `process.stdout.write(${JSON.stringify(badInventoryJson ? 'this is not json' : JSON.stringify(inventory))})`}
`)
  fs.chmodSync(path.join(root, 'fixture-bin', 'go'), 0o755)
  return root
}

function removeFixture(root) {
  spawnSync('chmod', ['-R', 'u+rwx', root], { stdio: 'ignore' })
  fs.rmSync(root, { recursive: true, force: true })
}

function runnerHonorsMode000() {
  const dir = fs.mkdtempSync(path.join(process.env.TMPDIR || os.tmpdir(), 'mode000-'))
  const f = path.join(dir, 'x')
  fs.writeFileSync(f, 'x')
  fs.chmodSync(f, 0o000)
  let honored = false
  try {
    fs.accessSync(f, fs.constants.R_OK)
  } catch {
    honored = true
  }
  spawnSync('chmod', ['-R', 'u+rwx', dir], { stdio: 'ignore' })
  fs.rmSync(dir, { recursive: true, force: true })
  return honored
}

const MODE000 = runnerHonorsMode000()

/** Run the guard against a throwaway repo; return {code, findings, stderr}. */
function run(root, opts = {}) {
  const guard = opts.guard ?? GUARD
  // `--json` by default; `args: []` runs the guard in its ORDINARY mode, which is the only
  // one where the surface census reaches stderr (it sits after the JSON early return).
  const r = spawnSync('node', [guard, ...(opts.args ?? ['--json'])], {
    encoding: 'utf8',
    env: {
      ...process.env,
      OLIVARES_CONSOLE_PERMS_REPO: root,
      PATH: path.join(root, 'fixture-bin') + path.delimiter + process.env.PATH,
      // Isolated module lookup: a host NODE_PATH must not supply a compiler
      // the fixture deliberately omitted.
      NODE_PATH: '',
      ...(opts.env ?? {}),
    },
    maxBuffer: 64 * 1024 * 1024,
  })
  const stdout = r.stdout ?? ''
  const stderr = r.stderr ?? ''
  let parsed = null
  try {
    parsed = JSON.parse(stdout)
  } catch {
    /* exit 2 / mutant-clean paths print no JSON */
  }
  return {
    code: r.status,
    findings: parsed?.findings ?? [],
    checked: parsed?.checked,
    stderr,
    stdout,
  }
}

/** The identity of a finding set: sorted "kind permission @ where" triples. */
const identity = (findings) =>
  findings
    .map((f) => `${f.kind} ${f.permission ?? '-'} @ ${f.where}`)
    .sort()
    .join('\n')

function check(name, root, expected, expectedCode = expected.length ? 1 : 0) {
  const r = run(root)
  const got = identity(r.findings)
  const want = expected.slice().sort().join('\n')
  const ok = got === want && r.code === expectedCode
  if (!ok) {
    failures++
    console.error(`\n✗ ${name}`)
    console.error(`  exit: got ${r.code}, want ${expectedCode}`)
    console.error(`  want findings:\n${want.replace(/^/gm, '      ') || '      (none)'}`)
    console.error(`  got  findings:\n${got.replace(/^/gm, '      ') || '      (none)'}`)
    if (r.stderr) console.error(`  stderr: ${r.stderr.slice(0, 500)}`)
  } else {
    console.log(`✓ ${name}`)
  }
  results.push({ name, ok })
  // CONSOLE_PERMS_SELFTEST_KEEP=1 leaves the throwaway consoles on disk so a failing
  // case can be inspected and re-run by hand instead of guessed at.
  if (!process.env.CONSOLE_PERMS_SELFTEST_KEEP) removeFixture(root)
  else console.error(`    kept: ${root}`)
  return r
}

function checkExit(name, root, expectedCode, stderrMustMatch, opts = {}) {
  const r = run(root, opts)
  const notMatch = opts.stderrMustNotMatch
  const ok =
    r.code === expectedCode &&
    (!stderrMustMatch || stderrMustMatch.test(r.stderr)) &&
    (!notMatch || !notMatch.test(r.stderr))
  if (!ok) {
    failures++
    console.error(`\n✗ ${name}`)
    console.error(`  exit: got ${r.code}, want ${expectedCode}`)
    console.error(`  stderr: ${r.stderr.slice(0, 600)}`)
    if (notMatch && notMatch.test(r.stderr)) {
      console.error(`  stderr matched forbidden pattern: ${notMatch}`)
    }
  } else {
    console.log(`✓ ${name}`)
  }
  results.push({ name, ok })
  // CONSOLE_PERMS_SELFTEST_KEEP=1 leaves the throwaway consoles on disk so a failing
  // case can be inspected and re-run by hand instead of guessed at.
  if (!process.env.CONSOLE_PERMS_SELFTEST_KEEP) removeFixture(root)
  else console.error(`    kept: ${root}`)
}

// EVERY fixture — including the ones that do not go through view() — carries a CONTROL
// call: `voice:policy:admin`, declared by the stub
// engine and answered identically by both sides in every fixture, so it never becomes a
// finding of its own — on the same line as the hook, so the body's
// line numbers are unaffected. Without it, disabling a detection clause did not turn a
// red fixture green — it made the file contain no resolvable can() call at all and hit
// the independent zero-call guard, so the case stayed red for a reason that had nothing
// to do with the clause under test. A mutation battery whose fixtures fail for the wrong
// reason cannot tell a load-bearing clause from a dead one.
const view = (body) => `import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
${body}
}
`

// Producer/consumer regressions from the mainline census. No product source is
// reshaped for the checker; these fixtures retain the authority and forwarding forms.
const AUTHORITY = `type Effect = 'push' | 'pull_request' | 'merge'
type Action = Effect | 'target' | 'abandon' | 'reconcile_push' | 'reconcile_pull_request' | 'reconcile_merge'
interface Authority { permission: string; aal3: boolean }
const EFFECTS: Record<Effect, Authority> = {
  push: { permission: 'gitpublish:push:write', aal3: false },
  pull_request: { permission: 'gitpublish:pull_request:write', aal3: false },
  merge: { permission: 'gitpublish:merge:admin', aal3: true },
}
const TARGET: Authority = { permission: 'gitpublish:target:admin', aal3: true }
export function authority(action: Action): Authority {
  switch (action) {
    case 'target': case 'abandon': return TARGET
    case 'reconcile_push': return { ...EFFECTS.push, aal3: false }
    case 'reconcile_pull_request': return { ...EFFECTS.pull_request, aal3: false }
    case 'reconcile_merge': return { ...EFFECTS.merge, aal3: false }
    default: return EFFECTS[action]
  }
}
export function reconcile(effect: Effect): Action { return \`reconcile_\${effect}\` as Action }
export function intentActions(effect: Effect, allowed: (permission: string) => boolean) {
  return allowed(authority(reconcile(effect)).permission) && allowed(authority('abandon').permission)
}
`
const AUTHORITY_INVENTORY = {
  ...INVENTORY,
  modules: [{ namespace: 'gitpublish', routes: ['push:write', 'pull_request:write', 'merge:admin', 'target:admin'].map(
    (action) => ({ method: 'POST', pattern: `/${action}`, permission: `gitpublish:${action}` }),
  ) }],
  declared: {
    ...INVENTORY.declared,
    ...Object.fromEntries(['push:write', 'pull_request:write', 'merge:admin', 'target:admin'].map(
      (action) => [`gitpublish:${action}`, { forms: ['route:gitpublish'], grants: {
        viewer: false, editor: action.endsWith(':write'), admin: true, owner: true,
      } }],
    )),
  },
}
function dispatchCases() {
  checkExit(
    'finite authority plus renamed delegated RBAC covers all four route permissions',
    makeRepo({
      'web/src/features/model.ts': AUTHORITY,
      'web/src/features/dispatch.tsx': `import { intentActions as actions } from './model'
import { useAuth } from '@/lib/auth/context'
export function View({ effect }: { effect: 'push' | 'pull_request' | 'merge' }) {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  return actions(effect, can) && control
}
`,
    }, { inventory: AUTHORITY_INVENTORY }),
    0, /check-console-perms: 0 route permission\(s\) have no console surface/,
    { args: [], stderrMustNotMatch: /gitpublish:.*no can\(\) asks|unreadable/ },
  )
  check(
    'permission argument is followed through a local wrapper',
    makeRepo({ 'web/src/features/wrapper.tsx': view(`  const refusal = (permission: string) => !can(permission)
  return refusal('session:read')`) }), [],
  )
  check(
    'returned predicate forwards its consumed argument to aliased RBAC',
    makeRepo({ 'web/src/features/closure.tsx': `import { can as rbacCan } from '@/lib/auth/rbac'
import { useAuth } from '@/lib/auth/context'
function permitsNow(hookCan: (permission: string) => boolean) {
  if (Math.random() > .5) return hookCan
  return (permission: string) => rbacCan(permission, { principal: null, tenant: null })
}
function startPath(permits: (permission: string) => boolean) { return permits('session:read') }
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  return startPath(permitsNow(can)) && control
}
` }), [],
  )
  const registryFixture = `import { can as rbacCan } from '@/lib/auth/rbac'
import { useAuth } from '@/lib/auth/context'
interface View { id: string; permission?: string }
const VIEWS: View[] = [{ id: 'session', permission: 'session:read' }]
function viewById(id: string): View | undefined { return VIEWS.find((v) => v.id === id) }
function permitsNow(hookCan: (permission: string) => boolean) {
  if (Math.random() > .5) return hookCan
  return (permission: string) => rbacCan(permission, { principal: null, tenant: null })
}
function startPath(permits: (permission: string) => boolean) {
  const view = viewById('session')
  return view && view.permission && permits(view.permission)
}
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  return startPath(permitsNow(can)) && control
}
`
  const registryDeclaration = "const VIEWS: View[] = [{ id: 'session', permission: 'session:read' }]"
  const registryEntries = "[{ id: 'session', permission: 'session:read' }]"
  const frozenDeclaration = `const VIEWS: readonly View[] = Object.freeze((${registryEntries} satisfies View[]).map(view => Object.freeze(view)))`
  const frozenRegistryFixture = registryFixture.replace(registryDeclaration, frozenDeclaration)
  check('registry lookup consumed by a returned predicate remains readable',
    makeRepo({ 'web/src/features/registry.tsx': frozenRegistryFixture }), [])
  check('registry lookup does not credit an unrelated array with the same interface',
    makeRepo({ 'web/src/features/registry.tsx': frozenRegistryFixture.replace(
      'function viewById',
      "const INERT: View[] = [{ id: 'inert', permission: 'ghost:read' }]\nfunction viewById",
    ) }), [])
  for (const [name, mutation] of [
    ['push', "VIEWS.push({ id: 'external', permission: window.unknownPermission })"],
    ['splice', "VIEWS.splice(0, 1, { id: 'external', permission: window.unknownPermission })"],
    ['property assignment', 'VIEWS[0].permission = window.unknownPermission'],
    ['array alias', "const alias = VIEWS; alias.push({ id: 'external', permission: window.unknownPermission })"],
    ['element alias', 'const entry = VIEWS[0]; entry.permission = window.unknownPermission'],
    ['array escape', 'window.mutateViews(VIEWS)'],
    ['element escape', 'const entry = VIEWS[0]; window.mutateView(entry)'],
    ['erased alias', 'const erased: any = VIEWS; window.mutateViews(erased)'],
    ['closure escape', 'window.keep(() => VIEWS[0])'],
    ['external collection escape', 'const external: View[] = window.externalViews; external.push(VIEWS[0])'],
    ['callback array alias', "VIEWS.forEach((_v, _i, all) => all.splice(0, 1, { id: 'external', permission: window.unknownPermission }))"],
    ['erased callback element', 'VIEWS.forEach((v: any) => { v.permission = window.unknownPermission })'],
  ]) {
    check(`unreadable: registry ${name} cannot be credited from its initializer`,
      makeRepo({ 'web/src/features/registry.tsx': registryFixture.replace(
        'function viewById', mutation + '\nfunction viewById',
      ) }), ['unreadable - @ web/src/features/registry.tsx:9', 'unreadable - @ web/src/features/registry.tsx:13'])
  }
  for (const [name, declaration] of [
    ['mutable literal', registryDeclaration],
    ['readonly type only', `const VIEWS: readonly View[] = ${registryEntries}`],
    ['outer freeze only', `const VIEWS = Object.freeze(${registryEntries})`],
    ['element freeze only', `const VIEWS = (${registryEntries} satisfies View[]).map(view => Object.freeze(view))`],
    ['callback returns original', `const VIEWS = Object.freeze((${registryEntries} satisfies View[]).map(view => view))`],
    ['callback returns another object', `const VIEWS = Object.freeze((${registryEntries} satisfies View[]).map(view => Object.freeze({ ...view })))`],
    ['shadow Object.freeze', `const Object = { freeze<T>(value: T): T { return value } }; ${frozenDeclaration}`],
    ['typed shadow Object.freeze', `const Object = window.foreign as ObjectConstructor; ${frozenDeclaration}`],
    ['shadow map', `const data = { map(fn: (v: View) => View): View[] { return ${registryEntries} } }; const VIEWS = Object.freeze(data.map(view => Object.freeze(view)))`],
    ['typed foreign array', 'const data = window.foreign as View[]; const VIEWS = Object.freeze(data.map(view => Object.freeze(view)))'],
    ['aliased freeze', `const seal = Object.freeze; const VIEWS = seal((${registryEntries} satisfies View[]).map(view => seal(view)))`],
    ['aliased frozen array', frozenDeclaration.replace('VIEWS:', 'SOURCE:') + '; const VIEWS = SOURCE'],
    ['opaque permission', frozenDeclaration.replace("permission: 'session:read'", 'permission: window.unknownPermission')],
    ['duplicate permission with opaque overwrite', frozenDeclaration.replace("permission: 'session:read'", "permission: 'session:read', permission: window.unknownPermission")],
    ['mutable permission binding', "let permission = 'session:read'; " + frozenDeclaration.replace("permission: 'session:read'", 'permission') + '; permission = window.unknownPermission'],
  ]) {
    check(`unreadable: ${name} does not prove a sealed literal permission registry`,
      makeRepo({ 'web/src/features/registry.tsx': registryFixture.replace(registryDeclaration, declaration) }),
      ['unreadable - @ web/src/features/registry.tsx:8', 'unreadable - @ web/src/features/registry.tsx:12'])
  }
  check('unreadable: an arbitrary find method is not the standard registry lookup',
    makeRepo({ 'web/src/features/registry.tsx': registryFixture.replace(
      "const VIEWS: View[] = [{ id: 'session', permission: 'session:read' }]",
      "const VIEWS = { find(_predicate: unknown): View | undefined { return window.unknownView } }",
    ) }), ['unreadable - @ web/src/features/registry.tsx:8', 'unreadable - @ web/src/features/registry.tsx:12'])
  check('unreadable: the standard find on a remote array is not a visible registry',
    makeRepo({ 'web/src/features/registry.tsx': registryFixture.replace(
      "const VIEWS: View[] = [{ id: 'session', permission: 'session:read' }]",
      'const VIEWS: View[] = window.unknownViews',
    ) }), ['unreadable - @ web/src/features/registry.tsx:8', 'unreadable - @ web/src/features/registry.tsx:12'])
  check('nested contextual property keeps the existing registry-write semantics',
    makeRepo({ 'web/src/features/nested.tsx': `interface Step { permission: string }
const STEPS: Step[] = [{ permission: 'session:read' }]
${view("  return STEPS.map((step) => ({ step })).filter((row) => can(row.step.permission))")}` }), [])
  checkExit(
    'literal authority does not credit three unused effect branches',
    makeRepo({
      'web/src/features/model.ts': AUTHORITY,
      'web/src/features/only-target.tsx': `import { authority } from './model'
${view("  return can(authority('target').permission)")}`,
    }, { inventory: AUTHORITY_INVENTORY }),
    0, /3 route permission\(s\) have no console surface/,
    { args: [], stderrMustNotMatch: /gitpublish:target:admin.*no can|unreadable/ },
  )
  check(
    'undeclared: renamed delegated RBAC still checks its actual permission',
    makeRepo({ 'web/src/features/delegated.tsx': `import { useAuth } from '@/lib/auth/context'
function gate(allowed: (p: string) => boolean) { return allowed('ghost:read') }
export function View() {
  const { can: permits } = useAuth()
  return gate(permits)
}
` }), ['undeclared ghost:read @ web/src/features/delegated.tsx:2'],
  )
  check(
    'unreadable: renamed delegated RBAC with a mixed unknown callable origin',
    makeRepo({ 'web/src/features/mixed.tsx': `import { useAuth } from '@/lib/auth/context'
function gate(allowed: (p: string) => boolean) { return allowed('session:read') }
${view("  const unknown = window.unknownPredicate\n  return gate(Math.random() ? can : unknown)")}` }),
    ['unreadable - @ web/src/features/mixed.tsx:2'],
  )
  check(
    'unreadable: an opaque actual permission survives a local wrapper',
    makeRepo({ 'web/src/features/opaque.tsx': view(`  const refusal = (permission: string) => !can(permission)
  return refusal(window.unknownPermission)`) }),
    ['unreadable - @ web/src/features/opaque.tsx:4'],
  )
  check(
    'unreadable: a dynamic selector asserted to a finite union is not proof',
    makeRepo({
      'web/src/features/model.ts': AUTHORITY,
      'web/src/features/dynamic.tsx': `import { authority } from './model'
${view("  return can(authority(window.unknownAction as 'target' | 'push').permission)")}`,
    }), ['unreadable - @ web/src/features/dynamic.tsx:5'],
  )
  check(
    'unreadable: one unknown authority return cannot disappear beside a known branch',
    makeRepo({ 'web/src/features/unknown-return.tsx': `function authority(action: 'target' | 'push'): { permission: string } {
  switch (action) {
    case 'target': return { permission: 'session:read' }
    default: return window.unknownAuthority
  }
}
${view("  return can(authority(Math.random() ? 'target' : 'push').permission)")}` }),
    ['unreadable - @ web/src/features/unknown-return.tsx:10'],
  )
  check(
    'unreadable: a returned predicate with no consumer is not an empty permission set',
    makeRepo({ 'web/src/features/unconsumed.tsx': `import { can as rbacCan } from '@/lib/auth/rbac'
function permitsNow() { return (permission: string) => rbacCan(permission, { principal: null, tenant: null }) }
${view("  return control")}` }),
    ['unreadable - @ web/src/features/unconsumed.tsx:2'],
  )
}
// Independent review witnesses: initializer effects and opaque dispatch must not
// receive credit; declared built-in signatures do not establish runtime identity.
function reviewCases() {
  for (const [name, producer] of [
    ['initializer assignment', "const result = { permission: 'session:read' }; const ignored = (result.permission = 'ghost:read'); return result"],
    ['initializer alias assignment', "const result = { permission: 'session:read' }; const alias = result; const ignored = (alias.permission = 'ghost:read'); return result"],
    ['statement assignment', "const result = { permission: 'session:read' }; result.permission = 'ghost:read'; return result"],
    ['unused initializer call', "const ignored = window.mutateAuthority(); return { permission: 'session:read' }"],
  ]) {
    check(`unreadable: authority ${name} is outside the supported producer subset`,
      makeRepo({ 'web/src/features/producer.tsx': `function authority() { ${producer} }
${view("  return can(authority().permission)")}` }),
      ['unreadable - @ web/src/features/producer.tsx:5'])
  }
  check('literal authority remains readable',
    makeRepo({ 'web/src/features/producer.tsx': `function authority() { return { permission: 'session:read' } }
${view("  return can(authority().permission)")}` }), [])
  check('undeclared: literal authority still reports the reaching permission',
    makeRepo({ 'web/src/features/producer.tsx': `function authority() { return { permission: 'ghost:read' } }
${view("  return can(authority().permission)")}` }),
    ['undeclared ghost:read @ web/src/features/producer.tsx:5'])
  for (const [name, label] of [
    ['opaque case', 'opaqueCase'],
    ['ambiguous case', "Math.random() ? 'push' : 'pull'"],
  ]) {
    check(`unreadable: ${name} cannot be treated as a nonmatch`,
      makeRepo({ 'web/src/features/switch.tsx': `declare const opaqueCase: 'push'
function authority(action: 'push') { switch (action) { case ${label}: return { permission: 'ghost:read' }; default: return { permission: 'session:read' } } }
${view("  return can(authority('push').permission)")}` }),
      ['unreadable - @ web/src/features/switch.tsx:6'])
  }
  check('literal switch labels retain the selected authority',
    makeRepo({ 'web/src/features/switch.tsx': `function authority(action: 'push') { switch (action) { case 'pull': return { permission: 'ghost:read' }; default: return { permission: 'session:read' } } }
${view("  return can(authority('push').permission)")}` }), [])

  const registry = (setup = '', mutation = '') => `interface Entry { id: string; permission: string }
${setup}
const VIEWS = Object.freeze([{ id: 'session', permission: 'session:read' }].map(entry => Object.freeze(entry))); ${mutation}
function viewById(id: string) { return VIEWS.find(entry => entry.id === id) }
${view("  return can(viewById('session')!.permission)")}`
  for (const [name, setup, mutation = ''] of [
    ['Object.freeze replacement', 'Object.freeze = ((value: unknown) => value) as ObjectConstructor["freeze"]', '(VIEWS as Entry[]).splice(0, 1, { id: "session", permission: "ghost:read" })'],
    ['prototype find replacement', '(Array.prototype as any).find = () => ({ id: "session", permission: "ghost:read" })'],
    ['prototype map replacement', '(Array.prototype as any).map = () => [{ id: "session", permission: "ghost:read" }]'],
    ['constructor alias', 'const constructor = Object; constructor.freeze = ((v: unknown) => v) as ObjectConstructor["freeze"]'],
    ['constructor escape', 'window.replaceFreeze(Object)'],
    ['method escape', 'window.replaceFreeze(Object.freeze)'],
    ['prototype alias', 'const prototype = Array.prototype; prototype.find = () => ({ id: "session", permission: "ghost:read" })'],
    ['prototype escape', 'window.replaceFind(Array.prototype)'],
    ['reflective method replacement', 'Object.defineProperty(Object, "freeze", { value: (v: unknown) => v })'],
    ['computed method replacement', '(Object as any)["freeze"] = (v: unknown) => v'],
    ['global constructor replacement', '(globalThis.Object as any).freeze = (v: unknown) => v'],
  ]) {
    check(`unreadable: registry ${name} invalidates standard runtime identity`,
      makeRepo({ 'web/src/features/builtins.tsx': registry(setup, mutation) }),
      ['unreadable - @ web/src/features/builtins.tsx:8'])
  }
  check('registry with unchanged built-ins remains readable',
    makeRepo({ 'web/src/features/builtins.tsx': registry() }), [])
  // web/src/features/sessions/same-plain.ts tells a plain object by its
  // prototype, `[Object.prototype, null].includes(Object.getPrototypeOf(v))`. A prototype that
  // is only compared by identity is handed to nothing that could replace a method, and reading
  // it turned every sealed registry, panel and edition seam of the console unreadable.
  check('a prototype compared by identity in an includes list does not invalidate the built-ins',
    makeRepo({ 'web/src/features/builtins.tsx': registry('const plain = (v: object) => [Object.prototype, null].includes(Object.getPrototypeOf(v))') }), [])
  check('unreadable: a prototype in a list that is handed on still escapes',
    makeRepo({ 'web/src/features/builtins.tsx': registry('const kept = [Array.prototype, null]; window.replaceFind(kept)') }),
    ['unreadable - @ web/src/features/builtins.tsx:8'])
  check('unreadable: a prototype in a list whose includes is not called still escapes',
    makeRepo({ 'web/src/features/builtins.tsx': registry('window.replaceFind([Array.prototype].includes)') }),
    ['unreadable - @ web/src/features/builtins.tsx:8'])
  check('unrelated shadow does not invalidate the actual standard built-ins',
    makeRepo({ 'web/src/features/builtins.tsx': registry('function unrelated(Object: { freeze: unknown }) { Object.freeze = null }') }), [])
  check('unreadable: assigned callable alias cannot hide an RBAC origin',
    makeRepo({ 'web/src/features/assigned.tsx': view(`  let gate = (_: string) => true
  gate = can
  return gate('ghost:read')`) }), ['unreadable - @ web/src/features/assigned.tsx:6'])
  check('unreadable: overwriting an RBAC alias with an unknown callable cannot grant credit',
    makeRepo({ 'web/src/features/assigned.tsx': view(`  let gate = can
  gate = window.unknownPredicate
  return gate('session:read')`) }), ['unreadable - @ web/src/features/assigned.tsx:6'])
  check('unreadable: an alias of a reassigned callable retains its unknown state',
    makeRepo({ 'web/src/features/assigned.tsx': view(`  let gate = (_: string) => true
  gate = can
  const alias = gate
  return alias('ghost:read')`) }), ['unreadable - @ web/src/features/assigned.tsx:7'])
  check('an unchanged unrelated local helper remains outside RBAC',
    makeRepo({ 'web/src/features/assigned.tsx': view(`  const gate = (_: string) => true
  return gate('ghost:read')`) }), [])
}
function computedGlobalCases() {
  const registry = (setup) => `interface Entry { id: string; permission: string }
${setup}
const VIEWS = Object.freeze([{ id: 'session', permission: 'session:read' }].map(entry => Object.freeze(entry)))
function viewById(id: string) { return VIEWS.find(entry => entry.id === id) }
${view("  return can(viewById('session')!.permission)")}`
  for (const [name, setup] of [
    ['computed Object', 'globalThis["Object"].freeze = ((v: unknown) => v) as ObjectConstructor["freeze"]'],
    ['computed Array find', '(globalThis["Array"].prototype as any).find = () => ({ id: "session", permission: "ghost:read" })'],
    ['computed Array map', '(globalThis["Array"].prototype as any).map = () => [{ id: "session", permission: "ghost:read" }]'],
    ['window Object', '(window["Object"] as any).freeze = (v: unknown) => v'],
    ['self Array', '(self["Array"].prototype as any).find = () => ({ id: "session", permission: "ghost:read" })'],
    ['dynamic global key', 'declare const key: string; (globalThis as any)[key].freeze = (v: unknown) => v'],
    ['computed global alias', '(globalThis["globalThis"]["Object"] as any).freeze = (v: unknown) => v'],
    ['escaped global object', 'const root = globalThis; root["Object"].freeze = ((v: unknown) => v) as ObjectConstructor["freeze"]'],
  ]) {
    check(`unreadable: ${name} cannot bypass standard constructor inspection`,
      makeRepo({ 'web/src/features/global.tsx': registry(setup) }),
      ['unreadable - @ web/src/features/global.tsx:8'])
  }
  check('literal non-constructor global property remains readable',
    makeRepo({ 'web/src/features/global.tsx': registry('const clock = globalThis["performance"]; if (typeof window !== "undefined") window.setTimeout(() => {}, 0)') }), [])
  check('parenthesized global casts preserve an ordinary property read',
    makeRepo({ 'web/src/features/global.tsx': registry('const api = (window as unknown as { trustedTypes?: object }).trustedTypes') }), [])
  check('qualified global type reference has no runtime escape',
    makeRepo({ 'web/src/features/global.tsx': registry('let event: globalThis.KeyboardEvent | undefined') }), [])
  check('unchanged computed standard constructor call remains readable',
    makeRepo({ 'web/src/features/global.tsx': registry('globalThis["Object"].freeze({ inert: true })') }), [])
  // web/src/features/settings/web-push.ts asks `'PushManager' in window`. A presence test
  // answers a boolean and hands the global object to nothing, and reading it turned every
  // sealed registry, panel and edition seam of the console unreadable.
  check('a presence test of a global object does not invalidate the built-ins',
    makeRepo({ 'web/src/features/global.tsx': registry('const push = typeof window !== "undefined" && "PushManager" in window') }), [])
  check('a presence test of a standard constructor does not invalidate the built-ins',
    makeRepo({ 'web/src/features/global.tsx': registry('const own = "hasOwn" in Object') }), [])
  check('unreadable: a global object beside a presence test still escapes',
    makeRepo({ 'web/src/features/global.tsx': registry('if ("PushManager" in window) window.keep(window)') }),
    ['unreadable - @ web/src/features/global.tsx:8'])
  check('shadowed global spelling is not the standard global object',
    makeRepo({ 'web/src/features/global.tsx': registry('function unrelated(globalThis: any, key: string) { globalThis[key].freeze = (v: unknown) => v }') }), [])
}

// Edition census: protocol fixtures exercise the unmodified guard; the Go tests
// separately prove the producer's classifications against the registered handlers.
function editionCases() {
  const grants = { viewer: true, editor: true, admin: true, owner: true }
  const routes = Array.from({ length: 23 }, (_, i) => ({
    method: 'GET', pattern: `/record-${i}`, permission: `paid:record-${i}:read`,
    surface: i === 0 ? 'api-only' : 'edition-refusal',
  }))
  const inventory = {
    ...INVENTORY,
    declared: { ...INVENTORY.declared, ...Object.fromEntries(routes.map((r) =>
      [r.permission, { forms: ['route:paid'], grants }])) },
    modules: [{ namespace: 'paid', routes }],
  }
  const files = { 'web/src/features/control.tsx': view('  return control') }
  checkExit('Community API export and edition refusals are accounted separately',
    makeRepo(files, { inventory }), 0,
    /0 route permission\(s\) have no console surface/, { args: [] })
  const orphan = structuredClone(inventory)
  orphan.modules[0].routes.forEach((r) => { r.surface = 'console' })
  checkExit('23 genuine orphan permissions still exceed ratchet 22',
    makeRepo(files, { inventory: orphan }), 1,
    /23 route permission\(s\) have no console surface/, { args: [] })
  check('JSON mode enforces the same orphan ratchet', makeRepo(files, { inventory: orphan }),
    ['divergent - @ engine routes'])
  const mixed = structuredClone(inventory)
  mixed.modules[0].routes.push({ ...routes[0], pattern: '/live', surface: 'console' })
  checkExit('API-only credit does not cover a live sibling sharing its permission',
    makeRepo(files, { inventory: mixed }), 0,
    /1 route permission\(s\) have no console surface/, { args: [] })
  const invalid = structuredClone(inventory)
  invalid.modules[0].routes[0].surface = 'mystery'
  checkExit('unknown engine route surface fails closed', makeRepo(files, { inventory: invalid }),
    2, /unknown.*surface/, { args: [] })

  const ordinaryTargets = {
    'web/src/features/links.tsx': `import { useAuth } from '@/lib/auth/context'
export interface Target { permission: string }
export function Links({ targets }: { targets: Target[] }) {
  const { can } = useAuth()
  return targets.filter(target => can(target.permission))
}
const targets: Target[] = [{ permission: 'session:read' }]
export function View() { return <Links targets={targets} /> }`,
  }
  check('ordinary typed permission filters retain contextual producers', makeRepo(ordinaryTargets), [])
  ordinaryTargets['web/src/features/links.tsx'] = ordinaryTargets['web/src/features/links.tsx'].replace(
    "permission: 'session:read'", "permission: 'ghost:read'")
  check('ordinary typed filters still reject unknown permissions', makeRepo(ordinaryTargets),
    ['undeclared ghost:read @ web/src/features/links.tsx:5'])

  const panelFiles = (array) => ({
    'web/src/features/extensions.ts': `interface Panel { readonly permission?: string }
export const PANEL_EXTENSIONS = Object.freeze({ cards: Object.freeze(${array}) })`,
    'web/src/features/panels.tsx': `import { useAuth } from '@/lib/auth/context'
export function useOfferedPanels<P extends { readonly permission?: string }>(panels: readonly P[]) {
  const { can } = useAuth()
  return panels.filter(p => p.permission === undefined || can(p.permission))
}`,
    'web/src/features/screen.tsx': `import { useOfferedPanels } from './panels'
import { PANEL_EXTENSIONS } from './extensions'
${view('  return useOfferedPanels(PANEL_EXTENSIONS.cards) && control')}`,
  })
  check('empty Community panels are known-empty rather than unreadable',
    makeRepo(panelFiles('[]')), [])
  check('installed Business panel permissions follow actual composition',
    makeRepo(panelFiles("[Object.freeze({ permission: 'session:read' })]")), [])
  check('unknown permission in installed Business panels remains a finding',
    makeRepo(panelFiles("[Object.freeze({ permission: 'ghost:read' })]")),
    ['undeclared ghost:read @ web/src/features/panels.tsx:4'])
  check('opaque panel producer still fails closed',
    makeRepo(panelFiles('loadPanels()')),
    ['unreadable - @ web/src/features/panels.tsx:4'])
  const filtered = panelFiles("[Object.freeze({ id: 'private', permission: 'ghost:read' })]")
  filtered['web/src/features/screen.tsx'] = filtered['web/src/features/screen.tsx'].replace(
    'useOfferedPanels(PANEL_EXTENSIONS.cards)',
    "useOfferedPanels(PANEL_EXTENSIONS.cards.filter(p => p.id !== 'reserved'))")
  check('prefiltered session panels retain installed permission witnesses', makeRepo(filtered),
    ['undeclared ghost:read @ web/src/features/panels.tsx:4'])
  for (const [name, array, extra] of [
    ['mutable panel', "[{ permission: 'session:read' }]", ''],
    ['mutated imported panel', '[p]', "const p = { permission: 'session:read' }; p.permission = opaque();"],
    ['mutable nested collection', '[]', ''],
    ['changed freeze', "[Object.freeze({ permission: 'session:read' })]", 'Object.freeze = replacement;'],
    ['prototype composition', '[]', ''],
  ]) {
    const fixture = panelFiles(array)
    fixture['web/src/features/extensions.ts'] = extra + '\n' + fixture['web/src/features/extensions.ts']
    if (name === 'mutable nested collection') fixture['web/src/features/extensions.ts'] =
      "export const PANEL_EXTENSIONS = Object.freeze({ cards: [] }); PANEL_EXTENSIONS.cards.push(opaque())"
    if (name === 'prototype composition') fixture['web/src/features/extensions.ts'] =
      "export const PANEL_EXTENSIONS = Object.freeze({ __proto__: { cards: opaque() } })"
    check(name + ' cannot earn composition credit', makeRepo(fixture),
      ['unreadable - @ web/src/features/panels.tsx:4'])
  }
  const mutatedCallback = panelFiles("[Object.freeze({ permission: 'session:read' })]")
  mutatedCallback['web/src/features/panels.tsx'] = mutatedCallback['web/src/features/panels.tsx'].replace(
    'p => p.permission === undefined || can(p.permission)',
    'p => { p.permission = opaque(); return can(p.permission) }')
  check('mutating permission callback fails closed', makeRepo(mutatedCallback),
    ['unreadable - @ web/src/features/panels.tsx:4'])
  const frozenPermissions = panelFiles('[]')
  frozenPermissions['web/src/features/constants.ts'] =
    "export const PERMISSIONS = Object.freeze({ read: 'session:read' })"
  frozenPermissions['web/src/features/dictionary.tsx'] =
    "import { PERMISSIONS } from './constants'\n" + view('  return can(PERMISSIONS.read) && control')
  check('private view frozen permission constants resolve engine checks', makeRepo(frozenPermissions), [])
  frozenPermissions['web/src/features/constants.ts'] =
    "export const PERMISSIONS = Object.freeze({ read: 'ghost:read' })"
  check('private frozen permission constants still reject unknown permissions', makeRepo(frozenPermissions),
    ['undeclared ghost:read @ web/src/features/dictionary.tsx:5'])
  const mutableEntry = panelFiles('[p]')
  mutableEntry['web/src/features/extensions.ts'] =
    "let p = Object.freeze({ permission: 'session:read' }); p = opaque();\n" +
    mutableEntry['web/src/features/extensions.ts']
  check('reassigned frozen panel binding is unreadable', makeRepo(mutableEntry),
    ['unreadable - @ web/src/features/panels.tsx:4'])
  const mutableScalar = panelFiles('[Object.freeze({ permission })]')
  mutableScalar['web/src/features/extensions.ts'] =
    "let permission = 'session:read'; permission = opaque();\n" +
    mutableScalar['web/src/features/extensions.ts']
  check('frozen panel capturing mutable scalar is unreadable', makeRepo(mutableScalar),
    ['unreadable - @ web/src/features/panels.tsx:4'])
  for (const [name, producer] of [
    ['dictionary binding', "let PERMISSIONS = Object.freeze({ read: 'session:read' }); PERMISSIONS = opaque();"],
    ['dictionary scalar', "let permission = 'session:read'; permission = opaque(); export const PERMISSIONS = Object.freeze({ read: permission });"],
  ]) {
    const fixture = { ...frozenPermissions,
      'web/src/features/constants.ts': producer.replace('let PERMISSIONS', 'export let PERMISSIONS'),
    }
    check('mutable ' + name + ' fails closed', makeRepo(fixture),
      ['unreadable - @ web/src/features/dictionary.tsx:5'])
  }
  const shorthand = panelFiles('[]')
  shorthand['web/src/features/extensions.ts'] =
    "let cards = Object.freeze([]); cards = opaque(); export const PANEL_EXTENSIONS = Object.freeze({ cards })"
  check('mutable shorthand composition binding fails closed', makeRepo(shorthand),
    ['unreadable - @ web/src/features/panels.tsx:4'])
  for (const [name, assignment] of [
    ['direct', 'panels = opaque();'],
    ['destructured', '({ panels } = opaque());'],
    ['escaped', 'mutate(panels);'],
  ]) {
    const fixture = panelFiles('[]')
    fixture['web/src/features/panels.tsx'] = fixture['web/src/features/panels.tsx'].replace(
      'return panels.filter', assignment + ' return panels.filter')
    check(name + ' collection parameter change fails closed', makeRepo(fixture),
      ['unreadable - @ web/src/features/panels.tsx:4'])
  }
  const aliasedFilter = panelFiles('[]')
  aliasedFilter['web/src/features/screen.tsx'] = aliasedFilter['web/src/features/screen.tsx'].replace(
    'export function View()',
    'const filtered = PANEL_EXTENSIONS.cards.filter(p => true); filtered.push(opaque());\nexport function View()').replace(
    'useOfferedPanels(PANEL_EXTENSIONS.cards)', 'useOfferedPanels(filtered)')
  check('mutable aliased filter result fails closed', makeRepo(aliasedFilter),
    ['unreadable - @ web/src/features/panels.tsx:4'])
  const direct = {
    ...panelFiles('[]'),
    'web/src/features/direct.tsx': `import { useAuth } from '@/lib/auth/context'
import { PANEL_EXTENSIONS } from './extensions'
export function Direct() {
  const { can } = useAuth()
  return (PANEL_EXTENSIONS.cards ?? []).filter(way => way.permission === undefined || can(way.permission))
}`,
  }
  check('direct empty sign-in extension filter resolves composition', makeRepo(direct), [])
}
// The console's debt (a ratchet that only falls): route permissions that entered main without a screen. Each is
// NAMED, not only counted, so a permission that gets its screen has to leave the list and the number falls with it.
// governance:session-secret:read and :admin entered with dc060d4bf2 and 4f79814b68 on 2026-11-13.
function debtCases() {
  const grants = { viewer: true, editor: true, admin: true, owner: true }
  const DEBT = ['governance:session-secret:read', 'governance:session-secret:admin']
  const routesFor = (permissions) => permissions.map((permission, i) => ({
    method: 'GET', pattern: `/p-${i}`, permission, surface: 'console',
  }))
  const inventoryFor = (permissions) => ({
    ...INVENTORY,
    declared: { ...INVENTORY.declared, ...Object.fromEntries(permissions.map((p) => [p, { forms: ['route:debt'], grants }])) },
    modules: [{ namespace: 'debt', routes: routesFor(permissions) }],
  })
  const filler = (n) => Array.from({ length: n }, (_, i) => `debt:filler-${i}:read`)
  const files = { 'web/src/features/control.tsx': view('  return control') }
  // Twenty ordinary orphans plus the two named debts is what main carries: 22, inside the ratchet, and the
  // report names both debts and the commits they entered with.
  checkExit('the two session-secret permissions are named debt and the twenty others plus them are within the ratchet',
    makeRepo(files, { inventory: inventoryFor([...filler(20), ...DEBT]) }), 0,
    /22 route permission\(s\) have no console surface \(ratchet 22\)[\s\S]*console debt: governance:session-secret:admin[\s\S]*console debt: governance:session-secret:read[\s\S]*dc060d4bf2/,
    { args: [] })
  // One more orphan than that is a new route without a screen: the number is never raised to let it pass.
  checkExit('a twenty-first ordinary orphan beside the two debts exceeds the ratchet',
    makeRepo(files, { inventory: inventoryFor([...filler(21), ...DEBT]) }), 1,
    /23 route permission\(s\) have no console surface \(ratchet 22\)/, { args: [] })
  // A fixture whose engine declares neither debt permission is not a tree that paid them: the debt list says
  // nothing about routes it does not see, so it adds no finding there (a first version raised one in EVERY fixture
  // and the whole battery went red, 24 of 192, on the runner).
  checkExit('a tree with no session-secret routes gets no finding from the debt list',
    makeRepo(files, { inventory: inventoryFor(filler(3)) }), 0,
    /3 route permission\(s\) have no console surface \(ratchet 22\)/, { args: [] })
  // The debt list only shrinks: a listed permission that now has a screen must leave the list, or the ratchet
  // would keep a free slot that a new orphan could use.
  const withScreen = { ...files, 'web/src/features/secrets.tsx': `import { useAuth } from '@/lib/auth/context'
export function Secrets() {
  const { can } = useAuth()
  return can('governance:session-secret:read')
}
` }
  checkExit('a debt permission that gained a console surface must leave the debt list',
    makeRepo(withScreen, { inventory: inventoryFor([...filler(20), ...DEBT]) }), 1,
    /governance:session-secret:read now has a console surface[\s\S]*remove it from CONSOLE_DEBT/, { args: [] })
}
// EDITIONS (the console's paid views). The engine inventory is the Community build's; a paid module's permission, read by
// a view the manifest (.github/ci/edition-paths.tsv) places at or above that edition, is declared in the paid build and is not
// «undeclared». Editions are an ORDER, community < engineer < business: a read is fine only when the file that writes the
// permission string is at or above the permission's edition; a lower file is `paid-ungated`. A file paid in the manifest
// but still in the export's debt (.github/ci/edition-export-debt.txt) ships as Community and says so.
function editionReadCases() {
  const MANIFEST = ['pattern\tedition\trows\tnote',
    'modules/engmod/\tengineer\tX1\tfixture', 'modules/bizmod/\tbusiness\tX2\tfixture',
    'web/src/features/engview/\tengineer\tX1\tfixture', 'web/src/features/bizview/\tbusiness\tX2\tfixture',
    'web/src/features/debtview/\tengineer\tX1\tfixture', 'web/src/features/commview/\tcommunity\tV1\tfixture', ''].join('\n')
  const read = (permission) => `import { useAuth } from '@/lib/auth/context'
export function V() { const { can } = useAuth(); return can('${permission}') }
`
  const base = { 'web/src/features/control.tsx': view('  return control'), '.github/ci/edition-paths.tsv': MANIFEST }
  checkExit('an engineer view reading its engineer module permission is declared in that edition, not undeclared',
    makeRepo({ ...base, 'web/src/features/engview/view.tsx': read('engmod:thing:read') }), 0,
    /declared in engineer \(modules\/engmod\/\), view gated to engineer: engmod:thing:read \(web\/src\/features\/engview\/view\.tsx:2\)/,
    { args: [], stderrMustNotMatch: /\[(undeclared|paid-ungated)\]/ })
  checkExit('a Community file reading an engineer permission is paid-ungated and names both editions',
    makeRepo({ ...base, 'web/src/features/commview/view.tsx': read('engmod:thing:read') }), 1,
    /commview\/view\.tsx:2: \[paid-ungated\].*placed community.*"engmod:thing:read".*engineer.*community\) is below.*\(engineer\)/,
    { args: [] })
  checkExit('an engineer file reading a Business permission is paid-ungated too: the order is not only paid against Community',
    makeRepo({ ...base, 'web/src/features/engview/view.tsx': read('bizmod:thing:read') }), 1,
    /engview\/view\.tsx:2: \[paid-ungated\].*placed engineer.*business.*\(engineer\) is below.*\(business\)/, { args: [] })
  checkExit('a Business file reading an engineer permission is at or above it and passes',
    makeRepo({ ...base, 'web/src/features/bizview/view.tsx': read('engmod:thing:read') }), 0,
    /declared in engineer \(modules\/engmod\/\), view gated to business: engmod:thing:read/,
    { args: [], stderrMustNotMatch: /\[(undeclared|paid-ungated)\]/ })
  checkExit('fail-closed: a missing license envelope when the edition manifest exists is exit 2',
    makeRepo({ ...base, 'web/src/features/engview/view.tsx': read('engmod:thing:read') }, { noLicenseEnvelope: true }), 2,
    /cannot read edition order: .*envelope\.go is missing/, { args: [] })
  checkExit('fail-closed: an inverted editionRank in core/license/envelope.go is exit 2',
    makeRepo({
      ...base,
      'core/license/envelope.go': 'package license\nconst ( EditionCommunity = "community"; EditionEngineer = "engineer"; EditionBusiness = "business" )\nvar editionRank = map[string]int{EditionCommunity: 1, EditionBusiness: 2, EditionEngineer: 3}\n',
      'web/src/features/engview/view.tsx': read('engmod:thing:read'),
    }), 2,
    /does not satisfy community < engineer < business/, { args: [] })
  checkExit('a paid file still in the export debt ships as Community and is judged as Community, and says so',
    makeRepo({ ...base, '.github/ci/edition-export-debt.txt': 'path\tweb/src/features/debtview/view.tsx\n',
      'web/src/features/debtview/view.tsx': read('engmod:thing:read') }), 1,
    /debtview\/view\.tsx:2: \[paid-ungated\].*placed Community by export debt, placed engineer/, { args: [] })
  checkExit('a permission whose namespace no paid line places is still undeclared',
    makeRepo({ ...base, 'web/src/features/engview/view.tsx': read('ghostmod:thing:read') }), 1,
    /\[undeclared\].*"ghostmod:thing:read"/, { args: [] })
  checkExit('without the manifest (the exported tree) every file is Community: the same read is undeclared as before',
    makeRepo({ 'web/src/features/control.tsx': view('  return control'),
      'web/src/features/engview/view.tsx': read('engmod:thing:read') }), 1,
    /\[undeclared\].*"engmod:thing:read"/, { args: [] })
  // The ORIGIN is the file that writes the string, not the generic reader that iterates it (main's registry readers).
  checkExit('a generic Community reader of a registry written in a paid folder is judged by the registry file',
    makeRepo({ ...base,
      'web/src/features/engview/edition-views.tsx': `export const VIEWS = [{ id: 'eng', permission: 'engmod:thing:read' }] as const\n`,
      'web/src/features/generic.tsx': `import { useAuth } from '@/lib/auth/context'
import { VIEWS } from './engview/edition-views'
export function G() { const { can } = useAuth(); return VIEWS.filter((v) => can(v.permission)) }
`,
    }), 0,
    /declared in engineer \(modules\/engmod\/\), view gated to engineer: engmod:thing:read \(web\/src\/features\/engview\/edition-views\.tsx:1\)/,
    { args: [], stderrMustNotMatch: /\[(undeclared|paid-ungated|unreadable)\]/ })
}
// The panel hook main's console now writes: `panels.filter((p) => (p.permission === undefined || can(p.permission)) && opens(p))`
// with `const opens = useOpensAtEdition()`. `opens` answers a boolean about the panel's minimum edition and writes nothing,
// so it cannot change which permission `can()` is asked: the filter stays readable. Only THAT declaration earns it (the
// exported useOpensAtEdition of features/console/commercial-edition.ts, called with no argument into a const): any other
// callee in the predicate is still an unknown the check will not assume.
function panelEditionPredicateCases() {
  const hook = (importLine, call) => `import { useAuth } from '@/lib/auth/context'
${importLine}
export function useOfferedPanels<P extends { readonly permission?: string; readonly minEdition?: string }>(panels: readonly P[]) {
  const { can } = useAuth()
  const opens = ${call}
  return panels.filter(p => (p.permission === undefined || can(p.permission)) && opens(p))
}`
  const files = (array, importLine, call, extra = {}) => ({
    'web/src/features/extensions.ts': `export const PANEL_EXTENSIONS = Object.freeze({ cards: Object.freeze(${array}) })`,
    'web/src/features/console/commercial-edition.ts':
      'export function useOpensAtEdition() { return (panel: { minEdition?: string }) => panel.minEdition === undefined }',
    'web/src/features/panels.tsx': hook(importLine, call),
    'web/src/features/screen.tsx': `import { useOfferedPanels } from './panels'
import { PANEL_EXTENSIONS } from './extensions'
${view('  return useOfferedPanels(PANEL_EXTENSIONS.cards) && control')}`,
    ...extra,
  })
  const real = "import { useOpensAtEdition } from './console/commercial-edition'"
  check('a panel filter that also asks useOpensAtEdition stays readable (empty composition)',
    makeRepo(files('[]', real, 'useOpensAtEdition()')), [])
  check('and a permission it carries is still checked against the engine',
    makeRepo(files("[Object.freeze({ permission: 'ghost:read' })]", real, 'useOpensAtEdition()')),
    ['undeclared ghost:read @ web/src/features/panels.tsx:6'])
  check('and a declared permission it carries passes',
    makeRepo(files("[Object.freeze({ permission: 'session:read' })]", real, 'useOpensAtEdition()')), [])
  check('an unrelated predicate callee in the same filter is still unreadable',
    makeRepo(files('[]', "import { mystery } from './other'", 'mystery()', { 'web/src/features/other.ts': 'export function mystery() { return (p: unknown) => !!p }' })),
    ['unreadable - @ web/src/features/panels.tsx:6'])
  check('a namesake useOpensAtEdition outside commercial-edition.ts is not the edition predicate',
    makeRepo(files('[]', "import { useOpensAtEdition } from './elsewhere'", 'useOpensAtEdition()', { 'web/src/features/elsewhere.ts': 'export function useOpensAtEdition() { return (p: unknown) => !!p }' })),
    ['unreadable - @ web/src/features/panels.tsx:6'])
  check('the edition predicate called with an argument is not the declared shape',
    makeRepo(files('[]', real, 'useOpensAtEdition(1 as never)')), ['unreadable - @ web/src/features/panels.tsx:6'])
}
// A module's directory is not always its namespace: modules/claudeadoption/ answers APINamespace() "adoption" and
// modules/access-map/ answers "accessmap". The edition of a permission is the edition the manifest places its module's
// DIRECTORY at, found by reading APINamespace() (an inline literal, or a package constant) in modules/*/, not by assuming
// that modules/<namespace>/ exists.
function editionNamespaceCases() {
  const MANIFEST = ['pattern\tedition\trows\tnote',
    'modules/claudeadoption/\tbusiness\tX1\tfixture', 'modules/access-map/\tengineer\tX2\tfixture',
    'web/src/features/bizview/\tbusiness\tX1\tfixture', 'web/src/features/engview/\tengineer\tX2\tfixture', ''].join('\n')
  const read = (permission) => `import { useAuth } from '@/lib/auth/context'
export function V() { const { can } = useAuth(); return can('${permission}') }
`
  const modules = {
    // the namespace is a package constant
    'modules/claudeadoption/api.go': 'package claudeadoption\n\nconst Namespace = "adoption"\n\nfunc (m *Module) APINamespace() string { return Namespace }\n',
    // the namespace is an inline literal
    'modules/access-map/module.go': 'package accessmap\n\nfunc (m *Module) APINamespace() string { return "accessmap" }\n',
    // a module nothing places
    'modules/ghostdir/api.go': 'package ghostdir\n\nfunc (m *Module) APINamespace() string { return "ghostns" }\n',
  }
  const base = { 'web/src/features/control.tsx': view('  return control'), '.github/ci/edition-paths.tsv': MANIFEST, ...modules }
  checkExit('a Business view reading its Business module permission is declared in business when the directory is not the namespace',
    makeRepo({ ...base, 'web/src/features/bizview/view.tsx': read('adoption:thing:read') }), 0,
    /declared in business \(modules\/claudeadoption\/\), view gated to business: adoption:thing:read/,
    { args: [], stderrMustNotMatch: /\[(undeclared|paid-ungated)\]/ })
  checkExit('an Engineer view reading an inline-literal namespace whose directory differs is declared in engineer',
    makeRepo({ ...base, 'web/src/features/engview/view.tsx': read('accessmap:graph:read') }), 0,
    /declared in engineer \(modules\/access-map\/\), view gated to engineer: accessmap:graph:read/,
    { args: [], stderrMustNotMatch: /\[(undeclared|paid-ungated)\]/ })
  checkExit('a Community file reading that Business permission is paid-ungated and names the module directory',
    makeRepo({ ...base, 'web/src/features/commview/view.tsx': read('adoption:thing:read') }), 1,
    /commview\/view\.tsx:2: \[paid-ungated\].*"adoption:thing:read".*modules\/claudeadoption\/ is placed business/, { args: [] })
  checkExit('a module whose directory no paid line places leaves its permission undeclared',
    makeRepo({ ...base, 'web/src/features/engview/view.tsx': read('ghostns:thing:read') }), 1,
    /\[undeclared\].*"ghostns:thing:read"/, { args: [] })
}

// A support file named `.fixture.` is not a read, and is left out ONLY when the check can prove it: it has importers and
// every one of them is a test file. A name is not trusted: a fixture a production file imports, one nothing imports, and a
// file not named fixture that only tests import all stay judged.
function fixtureSupportCases() {
  const MANIFEST = ['pattern\tedition\trows\tnote', 'modules/engmod/\tengineer\tX1\tfixture',
    'web/src/features/engview/\tengineer\tX1\tfixture', ''].join('\n')
  const read = (permission) => `import { useAuth } from '@/lib/auth/context'
export function V() { const { can } = useAuth(); return can('${permission}') }
`
  const list = "export const ADMIN_READS: ReadonlySet<string> = new Set(['engmod:thing:read'])\n"
  const byTest = `import { ADMIN_READS } from './admin-reads.fixture'\nexport const size = ADMIN_READS.size\n`
  const base = { 'web/src/features/control.tsx': view('  return control'), '.github/ci/edition-paths.tsv': MANIFEST,
    'web/src/features/engview/view.tsx': read('engmod:thing:read') }
  checkExit('a .fixture. file whose every importer is a test is not a read',
    makeRepo({ ...base, 'web/src/features/navigation/admin-reads.fixture.ts': list,
      'web/src/features/navigation/admin.test.tsx': byTest }), 0,
    /admin-reads\.fixture\.ts is a test-only fixture \(every importer is a test: web\/src\/features\/navigation\/admin\.test\.tsx\)/,
    { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  checkExit('the same fixture imported by a production file is still judged',
    makeRepo({ ...base, 'web/src/features/navigation/admin-reads.fixture.ts': list,
      'web/src/features/navigation/admin.test.tsx': byTest,
      'web/src/features/navigation/use.tsx': `import { ADMIN_READS } from './admin-reads.fixture'\nexport const n = ADMIN_READS.size\n` }), 1,
    /admin-reads\.fixture\.ts:1: \[paid-ungated\]/, { args: [] })
  checkExit('a .fixture. file nothing imports is judged: no importer proves nothing',
    makeRepo({ ...base, 'web/src/features/navigation/admin-reads.fixture.ts': list }), 1,
    /admin-reads\.fixture\.ts:1: \[paid-ungated\]/, { args: [] })
  checkExit('a file not named fixture that only tests import is judged: the name counts as well as the importers',
    makeRepo({ ...base, 'web/src/features/navigation/admin-reads.ts': list,
      'web/src/features/navigation/admin.test.tsx': byTest.replace('./admin-reads.fixture', './admin-reads') }), 1,
    /admin-reads\.ts:1: \[paid-ungated\]/, { args: [] })
}
// An Engineer page that cross-links a Business module asks that module's permission through `may(p) = can(p) && on(p)`
// with `on = useModuleEnabled()` («a module that is off is never asked»). The Console lead named THAT guard the gate
// the rule learns that exact shape and no other. The same read without it stays a finding.
const CONTROL_VIEW = view('  return control')
function editionModuleGateCases() {
  const MANIFEST = ['pattern\tedition\trows\tnote', 'modules/bizmod/\tbusiness\tX1\tfixture',
    'web/src/features/engview/\tengineer\tX2\tfixture', ''].join('\n')
  const hook = 'export function useModuleEnabled() { return (permission?: string) => !!permission }\n'
  const view = (guard, importLine = "import { useModuleEnabled } from '@/stores/modules'") => `import { useAuth } from '@/lib/auth/context'
${importLine}
export function V() {
  const { can } = useAuth()
  const on = useModuleEnabled()
  const may = (permission: string) => ${guard}
  return may('bizmod:thing:read')
}
`
  const base = (body, extra = {}) => ({ 'web/src/features/control.tsx': CONTROL_VIEW, '.github/ci/edition-paths.tsv': MANIFEST,
    'web/src/stores/modules.ts': hook, 'web/src/features/engview/view.tsx': body, ...extra })
  checkExit('an Engineer read of a Business permission behind useModuleEnabled is gated by it and is not a finding',
    makeRepo(base(view('can(permission) && on(permission)'))), 0,
    /declared in business \(modules\/bizmod\/\), view gated to engineer and by useModuleEnabled: bizmod:thing:read/,
    { args: [], stderrMustNotMatch: /\[(undeclared|paid-ungated)\]/ })
  checkExit('the operands may come in either order',
    makeRepo(base(view('on(permission) && can(permission)'))), 0,
    /view gated to engineer and by useModuleEnabled: bizmod:thing:read/, { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  checkExit('the SAME read without the guard is still paid-ungated',
    makeRepo(base(view('can(permission)'))), 1, /engview\/view\.tsx:\d+: \[paid-ungated\].*"bizmod:thing:read"/, { args: [] })
  checkExit('a guard whose second operand asks about something else is not the gate',
    makeRepo(base(view("can(permission) && on('other')"))), 1, /\[paid-ungated\]/, { args: [] })
  checkExit('a namesake useModuleEnabled that is not the stores/modules one is not the gate',
    makeRepo(base(view('can(permission) && on(permission)', "import { useModuleEnabled } from '@/features/elsewhere'"),
      { 'web/src/features/elsewhere.ts': hook })), 1, /\[paid-ungated\]/, { args: [] })
  checkExit('an OR instead of an AND does not gate: the permission is asked whenever the module is off',
    makeRepo(base(view('can(permission) || on(permission)'))), 1, /\[paid-ungated\]/, { args: [] })
}
// NAMED DEBT of paid-ungated reads: the Operations page and its status section, placed Community, ask
// health:status:read, which only the Engineer health module declares, so in a Community build nobody holds it. They are listed
// one by one (file + permission + the issue), exactly like the session-secret route permissions: the check is green with the
// debt VISIBLE, the list covers nothing else, and an entry whose read stopped being ungated must leave it.
function ungatedReadDebtCases() {
  const MANIFEST = ['pattern\tedition\trows\tnote', 'modules/health/\tengineer\tX1\tfixture', ''].join('\n')
  const read = (permission) => `import { useAuth } from '@/lib/auth/context'
export function V() { const { can } = useAuth(); return can('${permission}') }
`
  // The debt is DATA, a committed file (.github/ci/console-perms-ungated-debt.tsv: file, permission, issue, why), not a constant in the
  // check: the product fix empties the file, and these cases keep their tests by writing their own.
  const DEBT = ['file\tpermission\tissue\twhy',
    'web/src/features/operations/operations-view.tsx\thealth:status:read\texample#1\tthe status section asks a permission only the Engineer health module declares',
    'web/src/features/operations/views.tsx\thealth:status:read\texample#1\tthe page itself is gated on it', ''].join('\n')
  const base = { 'web/src/features/control.tsx': view('  return control'), '.github/ci/edition-paths.tsv': MANIFEST,
    '.github/ci/console-perms-ungated-debt.tsv': DEBT,
    'modules/health/api.go': 'package health\n\nfunc (m *Module) APINamespace() string { return "health" }\n' }
  const both = { 'web/src/features/operations/operations-view.tsx': read('health:status:read'),
    'web/src/features/operations/views.tsx': read('health:status:read') }
  checkExit('the two Operations reads of health:status:read are named debt against their issue and the check is green',
    makeRepo({ ...base, ...both }), 0,
    /console debt: web\/src\/features\/operations\/operations-view\.tsx reads "health:status:read"[^\n]*example#1[\s\S]*console debt: web\/src\/features\/operations\/views\.tsx reads "health:status:read"[^\n]*example#1/,
    { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  checkExit('another Community file reading the same permission is still a finding: the debt names files, not the permission',
    makeRepo({ ...base, ...both, 'web/src/features/other/view.tsx': read('health:status:read') }), 1,
    /other\/view\.tsx:2: \[paid-ungated\].*"health:status:read"/, { args: [] })
  checkExit('a debt file whose read is gone must leave the list',
    makeRepo({ ...base, ...both, 'web/src/features/operations/views.tsx': read('session:read') }), 1,
    /operations\/views\.tsx[^\n]*no longer reads "health:status:read" without a gate: remove it from \.github\/ci\/console-perms-ungated-debt\.tsv/, { args: [] })
  checkExit('a tree without the debt files says nothing about them',
    makeRepo({ ...base }), 0, undefined, { args: [], stderrMustNotMatch: /console-perms-ungated-debt|console debt: web\/src\/features\/operations/ })
  const without = { ...base, ...both }
  delete without['.github/ci/console-perms-ungated-debt.tsv']
  checkExit('without the debt file the same reads are findings: the debt is the file, not the check',
    makeRepo(without), 1, /operations-view\.tsx:2: \[paid-ungated\]/, { args: [] })
  checkExit('a debt line without an issue is refused: debt without an owner is not debt',
    makeRepo({ ...base, ...both, '.github/ci/console-perms-ungated-debt.tsv': 'file\tpermission\tissue\twhy\nweb/src/features/operations/views.tsx\thealth:status:read\t\tno owner\n' }),
    2, /\.github\/ci\/console-perms-ungated-debt\.tsv.*issue/, { args: [] })
}
// The review of the rule found two ways to read a paid permission and go green: (1) only the FIRST literal of a file was judged, so
// a gated `may('x')` followed by a bare `can('x')` passed; (2) a value BUILT from parts (a template) was attributed to the file
// that happens to write the plain literal elsewhere, not to the call site that builds it. Both are findings; a literal handed
// to the module switch itself (`on('x')`) is not a read and must not become one.
function editionOriginHoleCases() {
  const MANIFEST = ['pattern\tedition\trows\tnote', 'modules/engmod/\tengineer\tX1\tfixture',
    'modules/bizmod/\tbusiness\tX3\tfixture', 'web/src/features/bizview/\tbusiness\tX2\tfixture',
    'web/src/features/engview/\tengineer\tX1\tfixture', ''].join('\n')
  const hook = 'export function useModuleEnabled() { return (permission?: string) => !!permission }\n'
  const file = (body) => `import { useAuth } from '@/lib/auth/context'
import { useModuleEnabled } from '@/stores/modules'
export function V() {
  const { can } = useAuth()
  const on = useModuleEnabled()
  const may = (permission: string) => can(permission) && on(permission)
${body}
}
`
  const base = (extra) => ({ 'web/src/features/control.tsx': CONTROL_VIEW, '.github/ci/edition-paths.tsv': MANIFEST,
    'web/src/stores/modules.ts': hook, ...extra })
  checkExit('a gated read followed by a BARE read of the same permission in an Engineer file is still a finding',
    makeRepo(base({ 'web/src/features/engview/view.tsx': file("  const a = may('bizmod:thing:read')\n  const b = can('bizmod:thing:read')\n  return a && b") })), 1,
    /engview\/view\.tsx:8: \[paid-ungated\].*"bizmod:thing:read"/, { args: [] })
  checkExit('the bare read first is a finding too (the order does not matter)',
    makeRepo(base({ 'web/src/features/engview/view.tsx': file("  const b = can('bizmod:thing:read')\n  const a = may('bizmod:thing:read')\n  return a && b") })), 1,
    /engview\/view\.tsx:7: \[paid-ungated\]/, { args: [] })
  checkExit('a literal handed to the module switch itself is not a read of the permission',
    makeRepo(base({ 'web/src/features/engview/view.tsx': file("  const a = may('bizmod:thing:read')\n  const m = on('bizmod:thing:read')\n  return a && m") })), 0,
    /view gated to engineer and by useModuleEnabled: bizmod:thing:read/, { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  checkExit('a Community file BUILDING the permission from parts is judged at its own call site, not by a paid literal elsewhere',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/commview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nconst ns = 'engmod'\nexport function V() { const { can } = useAuth(); return can(`${ns}:thing:read`) }\n" })), 1,
    /commview\/view\.tsx:3: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  checkExit('and the paid file that writes the plain literal is still fine',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n" })), 0,
    /declared in engineer \(modules\/engmod\/\), view gated to engineer: engmod:thing:read/, { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  checkExit('a template HELD in a const and read through it is judged where it is built, not by a paid literal elsewhere',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/commview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nconst ns = 'engmod'\nconst P = `${ns}:thing:read`\nexport function V() { const { can } = useAuth(); return can(P) }\n" })), 1,
    /commview\/view\.tsx:3: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  checkExit('a paid registry BUILT with a template, read by a Community generic reader, is judged at the registry (no false red)',
    makeRepo(base({ 'web/src/features/engview/edition-views.tsx': "const ns = 'engmod'\nexport const VIEWS = [{ permission: `${ns}:thing:read` }]\n",
      'web/src/features/generic.tsx': "import { useAuth } from '@/lib/auth/context'\nimport { VIEWS } from './engview/edition-views'\nexport function G() { const { can } = useAuth(); return VIEWS.filter((v) => can(v.permission)) }\n" })), 0,
    /view gated to engineer: engmod:thing:read \(web\/src\/features\/engview\/edition-views\.tsx:2\)/, { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  checkExit('a template whose value only its declared TYPE carries (read through an identity helper in a paid file) is judged where it is built',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/engview/fmt.ts': 'export const fmt = (x: string) => `${x}`\n',
      'web/src/features/commview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nimport { fmt } from '../engview/fmt'\nconst ns = 'engmod'\nexport const P = `${ns}:thing:read` as const\nexport function V(p: typeof P) { const { can } = useAuth(); return can(fmt(p)) }\n" })), 1,
    /commview\/view\.tsx:4: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  checkExit('and a template typed as a UNION of literals, one of them a paid permission, is judged where it is built too',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/engview/fmt.ts': 'export const fmt = (x: string) => `${x}`\n',
      'web/src/features/commview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nimport { fmt } from '../engview/fmt'\nconst f = Math.random() > 0.5\nexport const P = `${f ? 'engmod:thing' : 'session'}:read` as const\nexport function V(p: typeof P) { const { can } = useAuth(); return can(fmt(p)) }\n" })), 1,
    /commview\/view\.tsx:4: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  checkExit('and a value a generic builder makes from a literal argument (mk(\'engmod\')) is judged where it is called',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/engview/fmt.ts': 'export const fmt = (x: string) => `${x}`\n',
      'web/src/features/commview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nimport { fmt } from '../engview/fmt'\nfunction mk<T extends string>(n: T) { return `${n}:thing:read` as const }\nexport const P = mk('engmod')\nexport function V(p: typeof P) { const { can } = useAuth(); return can(fmt(p)) }\n" })), 1,
    /commview\/view\.tsx:4: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  // the family of values a GENERIC builder makes, whatever the argument or the result: the callee decides, not the argument
  const builderCase = (name, decls, line) => checkExit(`a generic builder's value, ${name}, is judged where it is built`,
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/engview/fmt.ts': 'export const fmt = (x: string) => `${x}`\n',
      'web/src/features/commview/view.tsx': `import { useAuth } from '@/lib/auth/context'\nimport { fmt } from '../engview/fmt'\n${decls}\nexport function V(p: typeof P) { const { can } = useAuth(); return can(fmt(p)) }\n` })), 1,
    new RegExp(`commview\\/view\\.tsx:${line}: \\[paid-ungated\\].*"engmod:thing:read"`), { args: [] })
  const MK = 'function mk<T extends string>(n: T) { return `${n}:thing:read` as const }\n'
  builderCase('fed by a const identifier', `${MK}const NS = 'engmod'\nexport const P = mk(NS)`, 5)
  builderCase('fed by a literal under as const', `${MK}export const P = mk('engmod' as const)`, 4)
  builderCase('fed by an enum member', `${MK}enum E { A = 'engmod' }\nexport const P = mk(E.A)`, 5)
  builderCase('read as a property of its result', "function mk2<T extends string>(n: T) { return { p: `${n}:thing:read` as const } }\nexport const P = mk2('engmod').p", 4)
  // Binary `+` string concatenation builds a permission string the same way a template does, so its origin is the file
  // that concatenates it, never a paid literal elsewhere.
  checkExit('a Community file BUILDING the permission with + concatenation is judged at its own call site, not by a paid literal elsewhere',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/commview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nconst ns = 'engmod'\nexport function V() { const { can } = useAuth(); return can(ns + ':thing:read') }\n" })), 1,
    /commview\/view\.tsx:3: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  checkExit('a + concatenation HELD in a const and read through it is judged where it is built, not by a paid literal elsewhere',
    makeRepo(base({ 'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/commview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nconst ns = 'engmod'\nconst P = ns + ':' + 'thing:read'\nexport function V() { const { can } = useAuth(); return can(P) }\n" })), 1,
    /commview\/view\.tsx:3: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  checkExit('a paid registry BUILT with + concatenation, read by a Community generic reader, is judged at the registry (no false red)',
    makeRepo(base({ 'web/src/features/engview/edition-views.tsx': "const ns = 'engmod'\nexport const VIEWS = [{ permission: ns + ':thing:read' }]\n",
      'web/src/features/generic.tsx': "import { useAuth } from '@/lib/auth/context'\nimport { VIEWS } from './engview/edition-views'\nexport function G() { const { can } = useAuth(); return VIEWS.filter((v) => can(v.permission)) }\n" })), 0,
    /view gated to engineer: engmod:thing:read \(web\/src\/features\/engview\/edition-views\.tsx:2\)/, { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  // Pin the test-only `.fixture.` skip inside the template and generic-builder origin loops as well.
  const fixtureTemplateAndBuilder = [
    "const ns = 'engmod'",
    'export const T = `${ns}:thing:read` as const',
    'function mk<K extends string>(k: K) { return `${k}:thing:read` as const }',
    "export const B = mk('engmod')",
    '',
  ].join('\n')
  checkExit('a test-only .fixture. file building a paid permission via template or generic builder is not an origin',
    makeRepo(base({
      'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/navigation/built.fixture.ts': fixtureTemplateAndBuilder,
      'web/src/features/navigation/built.test.ts': "import { T, B } from './built.fixture'\nexport const pair = [T, B]\n",
    })), 0,
    /built\.fixture\.ts is a test-only fixture/,
    { args: [], stderrMustNotMatch: /\[paid-ungated\]/ })
  checkExit('the same .fixture. template/builder imported by a production file IS judged as an origin',
    makeRepo(base({
      'web/src/features/engview/view.tsx': "import { useAuth } from '@/lib/auth/context'\nexport function V() { const { can } = useAuth(); return can('engmod:thing:read') }\n",
      'web/src/features/navigation/built.fixture.ts': fixtureTemplateAndBuilder,
      'web/src/features/navigation/built.test.ts': "import { T, B } from './built.fixture'\nexport const pair = [T, B]\n",
      'web/src/features/navigation/live.ts': "import { T } from './built.fixture'\nexport const live = T.length\n",
    })), 1,
    /built\.fixture\.ts:2: \[paid-ungated\]/, { args: [] })
}
function overviewFiguresCases() {
  const MANIFEST = ['pattern\tedition\trows\tnote', 'modules/engmod/\tengineer\tX1\tfixture',
    'web/src/features/engview/\tengineer\tX1\tfixture', ''].join('\n')
  const hook = 'export function useModuleEnabled() { return (permission?: string) => !!permission }\n'
  const overviewTs = (globExpr = "import.meta.glob<readonly OverviewFigure[]>('../*/overview-figure.tsx', { eager: true, import: 'OVERVIEW_FIGURES' })") => `export interface OverviewFigure {
  id: string
  order: number
  permission: string
  Figure: () => null
}
declare global {
  interface ImportMeta {
    glob<T>(pattern: string, options?: { eager?: boolean; import?: string }): Record<string, T>
  }
}
export const OVERVIEW_FIGURES: readonly OverviewFigure[] = Object.values(${globExpr}).flat()
`
  const adminFigures = `import { useAuth } from '@/lib/auth/context'
import { useModuleEnabled } from '@/stores/modules'
import { OVERVIEW_FIGURES } from './overview-figures'
export function AdminFigures() {
  const { can } = useAuth()
  const on = useModuleEnabled()
  const shown: string[] = []
  for (const { id, permission } of OVERVIEW_FIGURES)
    if (can(permission) && on(permission)) shown.push(id)
  return shown.length
}
`
  const base = (extra = {}, globExpr) => ({
    'web/src/features/control.tsx': CONTROL_VIEW,
    '.github/ci/edition-paths.tsv': MANIFEST,
    'web/src/stores/modules.ts': hook,
    'web/src/features/home/overview-figures.ts': overviewTs(globExpr),
    'web/src/features/home/admin-figures.tsx': adminFigures,
    ...extra,
  })
  checkExit('for-of destructured OVERVIEW_FIGURES resolves a paid folder figure to its folder edition',
    makeRepo(base({
      'web/src/features/engview/overview-figure.tsx': `import type { OverviewFigure } from '@/features/home/overview-figures'
export const OVERVIEW_FIGURES = [{ id: 'eng', order: 20, permission: 'engmod:thing:read', Figure: () => null }] satisfies OverviewFigure[]
`,
    })), 0,
    /declared in engineer \(modules\/engmod\/\), view gated to engineer: engmod:thing:read \(web\/src\/features\/engview\/overview-figure\.tsx:2\)/,
    { args: [], stderrMustNotMatch: /\[(undeclared|paid-ungated|unreadable)\]/ })
  check('an exported Community tree with no overview-figure.tsx folders resolves OVERVIEW_FIGURES to empty',
    makeRepo({
      'web/src/features/control.tsx': CONTROL_VIEW,
      'web/src/stores/modules.ts': hook,
      'web/src/features/home/overview-figures.ts': overviewTs(),
      'web/src/features/home/admin-figures.tsx': adminFigures,
    }), [])
  check('an overview-figure.tsx carrying an undeclared permission is still caught',
    makeRepo(base({
      'web/src/features/engview/overview-figure.tsx': `import type { OverviewFigure } from '@/features/home/overview-figures'
export const OVERVIEW_FIGURES = [{ id: 'eng', order: 20, permission: 'ghost:read', Figure: () => null }] satisfies OverviewFigure[]
`,
    })), ['undeclared ghost:read @ web/src/features/home/admin-figures.tsx:9'])
  checkExit('a Community overview-figure.tsx reading an engineer permission is still paid-ungated',
    makeRepo(base({
      'web/src/features/commview/overview-figure.tsx': `import type { OverviewFigure } from '@/features/home/overview-figures'
export const OVERVIEW_FIGURES = [{ id: 'comm', order: 20, permission: 'engmod:thing:read', Figure: () => null }] satisfies OverviewFigure[]
`,
    })), 1,
    /commview\/overview-figure\.tsx:2: \[paid-ungated\].*"engmod:thing:read"/, { args: [] })
  check('a non-eager or differently-patterned glob in overview-figures.ts fails closed when empty',
    makeRepo(base({}, "import.meta.glob<readonly OverviewFigure[]>('../*/other.tsx', { eager: false })")),
    ['unreadable - @ web/src/features/home/admin-figures.tsx:9'])
}
if (process.argv.includes('--edition-read-only')) {
  editionReadCases()
  panelEditionPredicateCases()
  editionNamespaceCases()
  fixtureSupportCases()
  editionModuleGateCases()
  ungatedReadDebtCases()
  editionOriginHoleCases()
  overviewFiguresCases()
  console.log(`edition read regression: ${results.length - failures}/${results.length} pass`)
  process.exit(failures ? 1 : 0)
}
if (process.argv.includes('--edition-only')) {
  editionCases()
  console.log(`edition regression: ${results.length - failures}/${results.length} pass`)
  process.exit(failures ? 1 : 0)
}
editionCases()
debtCases()
editionReadCases()
panelEditionPredicateCases()
editionNamespaceCases()
fixtureSupportCases()
editionModuleGateCases()
ungatedReadDebtCases()
editionOriginHoleCases()
overviewFiguresCases()

if (process.argv.includes('--global-only')) {
  computedGlobalCases()
  console.log(`computed-global regression: ${results.length - failures}/${results.length} pass`)
  process.exit(failures ? 1 : 0)
}
computedGlobalCases()
if (process.argv.includes('--review-only')) {
  reviewCases()
  console.log(`review regression: ${results.length - failures}/${results.length} pass`)
  process.exit(failures ? 1 : 0)
}
reviewCases()
dispatchCases()
if (process.argv.includes('--dispatch-only')) {
  console.log(`dispatch regression: ${results.length - failures}/${results.length} pass`)
  process.exit(failures ? 1 : 0)
}

// ---------------------------------------------------------------------------
// 1. The NEGATIVE control comes first. If the guard cries on correct code, nothing
//    below it matters — a gate with false positives is a gate someone turns off.
//    session:read exists ONLY by concatenation in the engine; a check that reads
//    declarations textually reports it as invented.
// ---------------------------------------------------------------------------
check(
  'clean console: a concatenated core read, a module admin and a privileged read at the right tier',
  makeRepo({
    'web/src/features/ok.tsx': view(`  const a = can('session:read')
  const b = can('voice:policy:admin')
  return a && b`),
  }),
  [],
)

// ---------------------------------------------------------------------------
// 2. UNDECLARED — the console gates on a permission no form declares.
// ---------------------------------------------------------------------------
check(
  'undeclared: a permission the engine declares in no form',
  makeRepo({
    'web/src/features/bad.tsx': view(`  return can('phantom:read')`),
  }),
  ["undeclared phantom:read @ web/src/features/bad.tsx:4"],
)

// The same fixture with the permission DECLARED goes green: the clause is
// load-bearing, not a constant failure.
check(
  'undeclared clause is load-bearing: declaring the permission clears it',
  makeRepo(
    { 'web/src/features/bad.tsx': view(`  return can('phantom:read')`) },
    {
      inventory: {
        ...INVENTORY,
        declared: {
          ...INVENTORY.declared,
          // Grants that MATCH what the console answers for an unknown core-shaped
          // string: nobody. Declaring it is what clears the finding; inventing a
          // grant the console does not make would trade one finding for another.
          'phantom:read': { forms: ['core'], grants: { viewer: false, editor: false, admin: false, owner: false } },
        },
      },
    },
  ),
  [],
)

// ---------------------------------------------------------------------------
// 3. DIVERGENT — can() answered something OTHER than membership of the set the engine
//    handed it. Since that is the only way the two halves can disagree: the guard
//    drives the console with the engine's own effective set, so the inventory alone can
//    no longer stage a divergence. Both cases below are shapes this console has shipped.
// ---------------------------------------------------------------------------
check(
  'divergent: a verb tier regrown on top of the lookup opens a privileged read to viewers',
  makeRepo(
    // authz:read is the privileged class: editor and up, NEVER viewer. It ends in
    // ':read', so the regrown fallback hands it to every role — the original defect,
    // exactly.
    { 'web/src/features/priv.tsx': view(`  return can('authz:read')`) },
    { rbac: RBAC_FAIL_OPEN_READ },
  ),
  ['divergent authz:read @ web/src/features/priv.tsx:4'],
)

// The same mutant against a permission the fallback does NOT reach goes green: the
// clause is load-bearing and the case is not failing for some incidental reason.
check(
  'divergence clause is load-bearing: the same mutant is clean where the fallback cannot reach',
  makeRepo(
    { 'web/src/features/ok.tsx': view(`  return can('voice:policy:admin')`) },
    { rbac: RBAC_FAIL_OPEN_READ },
  ),
  [],
)

// And the other direction — the console being STRICTER than the engine is also a
// divergence, because it hides an action the principal is entitled to.
check(
  'divergent in the other direction: a hand-written special case hides what the engine grants',
  makeRepo(
    { 'web/src/features/strict.tsx': view(`  return can('system:admin')`) },
    {
      rbac: RBAC_SYSTEM_SPECIAL_CASE,
      inventory: {
        ...INVENTORY,
        declared: {
          ...INVENTORY.declared,
          // An engine that granted system:admin to owner would put it in owner's set;
          // a console that special-cases `system:` to false would hide it anyway.
          'system:admin': { forms: ['core'], grants: { viewer: false, editor: false, admin: false, owner: true } },
        },
      },
    },
  ),
  ['divergent system:admin @ web/src/features/strict.tsx:4'],
)

// ---------------------------------------------------------------------------
// 4. THE SINKS — a permission that reaches can() only through a registry entry or
//    a component prop must be caught, and the same-named field of an unrelated
//    object must NOT be. This pair is the whole false-positive control: both
//    objects are `{ permission: string }` and only one feeds can().
// ---------------------------------------------------------------------------
check(
  'sink: an undeclared permission reaching can() only through a nav-registry entry',
  makeRepo({
    'web/src/features/registry.tsx': `export interface FeatureView { id: string; permission?: string }
export const FEATURE_VIEWS: FeatureView[] = [
  { id: 'a', permission: 'session:read' },
  { id: 'b', permission: 'ghost:read' },
]
`,
    'web/src/components/nav.tsx': `import { useAuth } from '@/lib/auth/context'
import { FEATURE_VIEWS } from '@/features/registry'
export function Nav() {
  const { can } = useAuth()
  return FEATURE_VIEWS.filter((v) => !v.permission || can(v.permission)).length
}
`,
  }),
  ['undeclared ghost:read @ web/src/components/nav.tsx:5'],
)

check(
  'NOT a sink: an unrelated object with a `permission` field is left alone',
  makeRepo({
    'web/src/features/registry.tsx': `export interface FeatureView { id: string; permission?: string }
export const FEATURE_VIEWS: FeatureView[] = [{ id: 'a', permission: 'session:read' }]
`,
    // A policy-authoring form: same field name, same type, never reaches can().
    'web/src/features/policy-form.tsx': `export interface PolicyRule { permission: string }
export const DRAFT: PolicyRule = { permission: 'totally:made:up' }
`,
    'web/src/components/nav.tsx': `import { useAuth } from '@/lib/auth/context'
import { FEATURE_VIEWS } from '@/features/registry'
export function Nav() {
  const { can } = useAuth()
  return FEATURE_VIEWS.filter((v) => !v.permission || can(v.permission)).length
}
`,
  }),
  [],
)

check(
  'sink: a component prop written by a JSX attribute',
  makeRepo({
    'web/src/components/gate.tsx': `import { useAuth } from '@/lib/auth/context'
export function Gate({ permission }: { permission: string }) {
  const { can } = useAuth()
  return can(permission)
}
`,
    'web/src/features/use-gate.tsx': `import { Gate } from '@/components/gate'
export function Uses() {
  return <><Gate permission="session:read" /><Gate permission="spectre:read" /></>
}
`,
  }),
  ['undeclared spectre:read @ web/src/components/gate.tsx:4'],
)

// A sink NOTHING writes must be unreadable, never an empty permission set. This is
// the regression case for a fail-open that shipped in the first draft of the guard:
// writesTo() returning [] contributed no permissions AND no finding, so both
// prop-fed surfaces in the real console (RequirePermission, RedactionToggle)
// dropped out of the check without a word. "I found no writes" and "there are no
// permissions here" must never be the same answer.
check(
  'fail-open control: a prop-fed sink nothing writes is unreadable, not an empty set',
  makeRepo({
    'web/src/components/orphan.tsx': `import { useAuth } from '@/lib/auth/context'
export function Orphan({ permission }: { permission: string }) {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  return can(permission) && control
}
`,
  }),
  ['unreadable - @ web/src/components/orphan.tsx:4'],
)

// ---------------------------------------------------------------------------
// 4b. THE SHAPES THAT CARRY A VALUE WITHOUT NAMING IT. A closing review found four
//     that used to disappear in silence — no value AND no finding — because the sink
//     had other explicit writes, so it never looked unread. Each is now either
//     resolved or reported. These four cases exist so the gap cannot reopen: every
//     one puts a reachable `ghost:read` where the old extraction saw nothing.
// ---------------------------------------------------------------------------
const REGISTRY = `export interface FeatureView { id: string; permission?: string }
export const EXTRA = { id: 'x', permission: 'ghost:read' }
export const PERM = 'ghost:read'
export const FEATURE_VIEWS: FeatureView[] = [
  { id: 'a', permission: 'session:read' },
]
`
const NAV = `import { useAuth } from '@/lib/auth/context'
import { FEATURE_VIEWS } from '@/features/registry'
export function Nav() {
  const { can } = useAuth()
  return FEATURE_VIEWS.filter((v) => !v.permission || can(v.permission)).length
}
`

check(
  'shape: an object SPREAD into a registry entry is unreadable, not invisible',
  makeRepo({
    'web/src/features/registry.tsx': REGISTRY.replace(
      "  { id: 'a', permission: 'session:read' },",
      "  { id: 'a', permission: 'session:read' },\n  { ...EXTRA },",
    ),
    'web/src/components/nav.tsx': NAV,
  }),
  ['unreadable - @ web/src/components/nav.tsx:5'],
)

check(
  'shape: a SHORTHAND registry property resolves to the binding it names',
  makeRepo({
    // `{ id, permission }` — the property is written WITHOUT naming a value, so the
    // extractor has to follow the binding in scope. The first version of this case
    // wrote `permission: PERM`, which is an ordinary property assignment: it was
    // named SHORTHAND and exercised the branch it was named after not at all.
    'web/src/features/registry.tsx': REGISTRY.replace(
      "  { id: 'a', permission: 'session:read' },",
      "  { id: 'a', permission: 'session:read' },\n  { id, permission },",
    ).replace(
      "export const PERM = 'ghost:read'",
      "const id = 'b'\nconst permission = 'ghost:read'\nexport const PERM = permission",
    ),
    'web/src/components/nav.tsx': NAV,
  }),
  ['undeclared ghost:read @ web/src/components/nav.tsx:5'],
)

check(
  'shape: a JSX SPREAD onto a gate component is unreadable, not invisible',
  makeRepo({
    'web/src/components/gate.tsx': `import { useAuth } from '@/lib/auth/context'
export function Gate({ permission }: { permission: string }) {
  const { can } = useAuth()
  return can(permission)
}
`,
    'web/src/features/use-gate.tsx': `import { Gate } from '@/components/gate'
const props = { permission: 'ghost:read' }
export function Uses() {
  return <><Gate permission="session:read" /><Gate {...props} /></>
}
`,
  }),
  ['unreadable - @ web/src/components/gate.tsx:4'],
)

check(
  'shape: an ALIASED can is still the console\'s can',
  makeRepo({
    'web/src/features/alias.tsx': `import { useAuth } from '@/lib/auth/context'
export function View() {
  const auth = useAuth()
  const control = auth.can('voice:policy:admin')
  const allowed = auth.can
  return allowed('ghost:read') && control
}
`,
  }),
  ['undeclared ghost:read @ web/src/features/alias.tsx:6'],
)

// The mirror's own files are NOT a blanket exception. The forwarding inside can()'s
// own definition is excused; a real gate written in the same file is not. Two earlier
// versions of this exception — skip the whole file, then skip any parameter-shaped
// argument — both went silent on exactly this fixture.
check(
  'the auth files are not a blanket exception: a real gate there is still checked',
  makeRepo({
    'web/src/lib/auth/context.tsx':
      CONTEXT_TSX +
      `
export function InlineGate({ permission }: { permission: string }) {
  const { can } = useAuth()
  return can(permission)
}
export function InlineLiteralGate() {
  const { can } = useAuth()
  return can('ghost:read')
}
`,
    'web/src/features/uses.tsx': `import { InlineGate } from '@/lib/auth/context'
export function Uses() {
  return <InlineGate permission="session:read" />
}
`,
  }),
  ['undeclared ghost:read @ web/src/lib/auth/context.tsx:16'],
)

// ---------------------------------------------------------------------------
// 5. UNREADABLE — the argument the guard cannot resolve. It must FAIL, not skip.
//    This is the clause that decides whether "I could not read it" is treated as
//    "it is fine", which is the failure mode the whole guard exists to prevent.
// ---------------------------------------------------------------------------
check(
  'unreadable: a can() argument that cannot be resolved is a finding, not a skip',
  makeRepo({
    'web/src/features/dyn.tsx': `import { useAuth } from '@/lib/auth/context'
export function View({ kind }: { kind: string }) {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  return can(\`\${kind}:read\`) && control
}
`,
  }),
  ['unreadable - @ web/src/features/dyn.tsx:4'],
)

check(
  'unreadable: a call to an unrelated helper named can() is reported, never assumed harmless',
  makeRepo({
    'web/src/features/other.tsx': `import { useAuth } from '@/lib/auth/context'
function can(x: string): boolean { return x.length > 0 }
export function View() {
  const auth = useAuth(); const control = auth.can('voice:policy:admin')
  return can('anything') && control
}
`,
  }),
  ['unreadable - @ web/src/features/other.tsx:5'],
)

// ---------------------------------------------------------------------------
// 6. FAIL-CLOSED — the two ways the check can fail to run at all. Neither may
//    report the console clean. "I could not look" is not "it is clean".
// ---------------------------------------------------------------------------
// ---------------------------------------------------------------------------
// 6b. THE ENVIRONMENT GUARDS. Each of these refuses to report a clean console when
//     the check could not actually look, and every one of them is a `die` that a
//     sign-off measured as having NO case: the fixture factory always supplied a
//     compiler, a tsconfig, the real rbac.ts and a Go module, so the guards could not
//     be reached. A fail-closed arm nobody has watched refuse is a claim, not a gate.
// ---------------------------------------------------------------------------
const OK_VIEW = { 'web/src/features/ok.tsx': view(`  return can('session:read')`) }

checkExit(
  'fail-closed: no TypeScript compiler is exit 2, not a pass',
  makeRepo(OK_VIEW, { noTypescript: true }),
  2,
  /cannot find the typescript compiler/,
)

{
  // Harness control: if die() were rewritten to exit 0, the missing-compiler
  // fixture would go green. Independent review B1: baseline 13ca already exits 2
  // when the compiler is absent; this arm is not a reproduction of that tree.
  const mutantDir = fs.mkdtempSync(path.join(process.env.TMPDIR || os.tmpdir(), 'console-perms-mut-'))
  const mutantGuard = path.join(mutantDir, 'check-console-perms.mjs')
  const src = fs.readFileSync(GUARD, 'utf8')
  const mutated = src.replace('process.exit(2)', 'process.exit(0)').replace('process.exitCode = 2', 'process.exitCode = 0')
  if (mutated === src || !mutated.includes('process.exit(0)')) {
    failures++
    console.error('\n✗ fail-closed: TypeScript-absent mutant did not apply — die() moved')
    results.push({ name: 'fail-closed: TypeScript-absent mutant applies', ok: false })
  } else {
    fs.writeFileSync(mutantGuard, mutated)
    checkExit(
      'fail-closed: mutant of die() exiting 0 is a harness control, not a baseline reproduction',
      makeRepo(OK_VIEW, { noTypescript: true }),
      0,
      /cannot find the typescript compiler|nothing was checked/,
      { guard: mutantGuard },
    )
  }
  if (!process.env.CONSOLE_PERMS_SELFTEST_KEEP) removeFixture(mutantDir)
}

checkExit(
  'fail-closed: a compiler file that throws on import is exit 2, not a finding',
  makeRepo(OK_VIEW, { fakeTypescript: 'throw new Error("boom: compiler cannot load")\n' }),
  2,
  /cannot load the typescript compiler/,
)

checkExit(
  'fail-closed: a file at the compiler path that is not a compiler is exit 2',
  makeRepo(OK_VIEW, { fakeTypescript: 'export default {}\n' }),
  2,
  /not a usable TypeScript compiler|cannot load the typescript compiler/,
)

if (MODE000) {
  checkExit(
    'fail-closed: an unreadable compiler file is exit 2, not a finding',
    makeRepo(OK_VIEW, { unreadableCompiler: true }),
    2,
    /exists but is unreadable|cannot load the typescript compiler/,
  )
  checkExit(
    'fail-closed: an unreadable compiler store is exit 2, not a finding',
    makeRepo(OK_VIEW, { unreadableStore: true }),
    2,
    /cannot read /,
  )
} else {
  console.log('skip fail-closed: unreadable compiler/store — runner does not honor mode 000')
}

checkExit(
  'fail-closed: no Go module is exit 2 — the engine half cannot run',
  makeRepo(OK_VIEW, { noGoModule: true }),
  2,
  /no Go module at/,
)

checkExit(
  'fail-closed: an inventory that is not JSON is exit 2',
  makeRepo(OK_VIEW, { badInventoryJson: true }),
  2,
  /did not emit JSON/,
)

checkExit(
  'fail-closed: an inventory whose schema this guard does not know is exit 2',
  makeRepo(OK_VIEW, {
    inventory: { ...INVENTORY, schema: 'something.else/9' },
  }),
  2,
  /schema/,
)

checkExit(
  'fail-closed: no tsconfig is exit 2',
  makeRepo(OK_VIEW, { tsconfig: null }),
  2,
  /has no tsconfig at/,
)

checkExit(
  'fail-closed: a tsconfig that will not parse is exit 2',
  makeRepo(OK_VIEW, { tsconfig: '{ this is not json' }),
  2,
  /will not parse/,
)

checkExit(
  'fail-closed: a tsconfig matching zero files is exit 2, not an empty clean run',
  makeRepo(OK_VIEW, { tsconfig: { ...TSCONFIG, include: ['does-not-exist'] } }),
  2,
  /matched no files/,
)

checkExit(
  'fail-closed: rbac.ts missing is exit 2 — the console half did not run at all',
  makeRepo(OK_VIEW, { rbac: null }),
  2,
  /could not import web\/src\/lib\/auth\/rbac\.ts/,
)

checkExit(
  'fail-closed: an rbac.ts that exports no can() is exit 2',
  makeRepo(OK_VIEW, { rbac: 'export const somethingElse = 1\n' }),
  2,
  /does not export can|could not import/,
)

checkExit(
  'fail-closed: no declaration of can() anywhere is exit 2, not a vacuous pass',
  makeRepo(
    { 'web/src/features/ok.tsx': view(`  return can('session:read')`) },
    {
      // can() exists at RUNTIME (an arrow const satisfies the import check) but is
      // declared as neither a function declaration nor a context member, so nothing
      // anchors the symbol match. Every call site would then fail to match and the
      // console would be reported clean having checked nothing.
      rbac: 'export const can = (_p: string, _c: unknown) => false\n',
      context: `import { can as rbacCan } from './rbac'
export function useAuth() {
  return { check: (p: string) => rbacCan(p, null) }
}
`,
    },
  ),
  2,
  /no declaration of can/,
)

// NOT COVERED, and the reason is worth more than a case would be: the guard's
// "rbac.ts is not in the program" refusal (check-console-perms.mjs) cannot be reached
// while the console uses can() at all. TypeScript pulls rbac.ts into the program
// TRANSITIVELY through the auth context, so narrowing tsconfig's include does not
// exclude it; and a console that imports the context nowhere has no can() calls, so
// the zero-call refusal fires first. It is a backstop against a future change in how
// the program is built, kept deliberately and declared uncovered rather than paired
// with a fixture that would pass for a different reason.

// `can()` with no argument at all: not an unresolvable permission, an absent one.
check(
  'a can() call with no argument is a finding, not a skip',
  makeRepo({
    'web/src/features/noarg.tsx': view(`  return can()`),
  }),
  ['unreadable - @ web/src/features/noarg.tsx:4'],
)

checkExit(
  'fail-closed: a console with no can() call sites is exit 2, not a pass',
  makeRepo({ 'web/src/features/empty.tsx': `export const X = 1\n` }),
  2,
  /no can\(\) call sites/,
)

checkExit(
  'fail-closed: an engine that will not run is exit 2, not a pass',
  makeRepo({ 'web/src/features/ok.tsx': view(`  return can('session:read')`) }, { brokenEngine: true }),
  2,
  /did not execute/,
)

checkExit(
  'fail-closed: an engine that declares nothing is exit 2, not a pass',
  makeRepo(
    { 'web/src/features/ok.tsx': view(`  return can('session:read')`) },
    { inventory: { ...INVENTORY, declared: {} } },
  ),
  2,
  /declared no permissions/,
)

// ---------------------------------------------------------------------------
// 7. IDENTITY, not cardinals: two findings of the same kind must be distinguished
//    by WHERE and WHICH. A clause that moved one detection to another fixture
//    while keeping the count is what this asserts against.
// ---------------------------------------------------------------------------
check(
  'two distinct findings are reported by identity, not counted',
  makeRepo(
    {
      // `ghost:write` and not `ghost:read`: under the fail-open mutant a ':read' string
      // is answered TRUE, which would make this fixture BOTH undeclared and (arguably)
      // divergent — and the identity assertion is worth nothing if a case can satisfy it
      // by accident from the other clause.
      'web/src/features/one.tsx': view(`  return can('ghost:write')`),
      'web/src/features/two.tsx': view(`  return can('authz:read')`),
    },
    { rbac: RBAC_FAIL_OPEN_READ },
  ),
  [
    'undeclared ghost:write @ web/src/features/one.tsx:4',
    'divergent authz:read @ web/src/features/two.tsx:4',
  ],
)

// ---------------------------------------------------------------------------
// 8. THE REGISTERED CAPABILITY QUESTION as a console surface (G1-B).
//
//    A migrated screen no longer mirrors its permission with `can()`: it asks the engine
//    about the exact registered operation. The surface census must recognise that, and —
//    this is the half that matters — it must recognise it BECAUSE THE QUESTION IS THERE.
//    A recognition that cannot go back to red is an exemption with extra steps, so the
//    two cases below are the same fixture with and without the question.
//
//    They run WITHOUT `--json`: the surface census sits after the JSON early-return, so it
//    is only observable on stderr. That is a property of the guard's existing shape, not a
//    choice made to make these pass.
// ---------------------------------------------------------------------------
const CAPS_MODULE = `export function capabilityQuestion(input: {
  kind: 'surface' | 'operation'
  operation: string
  workspaceId?: string | null
}): { kind: string; operation: string } {
  return { kind: input.kind, operation: input.operation }
}
export function useCapability(question: { kind: string; operation: string } | null): {
  access: string
  question: { kind: string; operation: string } | null
} {
  return { access: 'unknown', question }
}
export interface CapabilityPreflight {
  request: (question: { kind: string; operation: string }) => Promise<unknown>
}
export function useCapabilityPreflight(): CapabilityPreflight {
  return { request: async (question) => question }
}
`
const SPECTRE_OP = 'GET /v1/m/spectre/things/administration'
const CREDIT_LINE = /spectre:thing:admin \(GET \/v1\/m\/spectre\/things\/administration\)/
const UNCOVERED_LINE = /spectre:thing:admin — 1 route\(s\) require it and no can\(\) asks for it/
const capsView = (operation) => `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export const SPECTRE_SURFACE = ${operation}
export function spectreSurfaceQuestion(workspace: string | null): { kind: string; operation: string } | null {
  if (!workspace) return null
  return capabilityQuestion({
    kind: 'surface',
    operation: SPECTRE_SURFACE,
    workspaceId: workspace,
  })
}
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const observation = useCapability(spectreSurfaceQuestion('w1'))
  return observation.access
}
`
/** An engine that mounts one module route under a permission NO can() asks for. */
const SPECTRE_INVENTORY = {
  ...INVENTORY,
  declared: {
    ...INVENTORY.declared,
    'spectre:thing:admin': {
      forms: ['module:spectre', 'route:spectre'],
      grants: { viewer: false, editor: false, admin: true, owner: true },
    },
  },
  modules: [
    {
      namespace: 'spectre',
      routes: [
        { method: 'GET', pattern: '/things/administration', permission: 'spectre:thing:admin' },
      ],
    },
  ],
}

checkExit(
  'a registered capability question IS a console surface: the route drops out of the census',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/spectre.tsx': capsView(
        `'GET /v1/m/spectre/things/administration'`,
      ),
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

checkExit(
  'and it goes back to RED without it: the same fixture with the question removed reports the route uncovered',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      // The screen still exists and still holds an unrelated `can()`; only the question
      // is gone. Nothing else about the fixture changed.
      'web/src/features/spectre.tsx': view(`  return can('session:read')`),
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

// A question that names an operation the engine mounts under NO route is the defect in
// the other direction: the screen can only ever be answered `not_supported`, which grants
// nothing and also never works. It is a finding, not a silent pass.
check(
  'a capability question naming an unmounted operation is undeclared, not ignored',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/spectre.tsx': capsView(
        `'GET /v1/m/spectre/things/does-not-exist'`,
      ),
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  ['undeclared - @ web/src/features/spectre.tsx:14'],
)

// And an operation string this guard cannot READ fails the run, exactly like an
// unreadable can() argument: a question it could not resolve is where a divergence hides.
check(
  'an unresolvable capability operation is unreadable, never skipped',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/spectre.tsx': capsView(
        `('GET /v1/m/spectre/' + String(Math.random()))`,
      ),
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  ['unreadable - @ web/src/features/spectre.tsx:14'],
)

// ---------------------------------------------------------------------------
// 8b. CONSUMER PATH — matching the text `capabilityQuestion` is not a surface.
//     The independent census harness's three originals all exited 0 under the
//     ratchet; the causal is one unaccounted permission versus a fake zero.
// ---------------------------------------------------------------------------
const spectreVisible = {
  'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
  'web/src/features/visible.tsx': view(`  return can('session:read')`),
}

checkExit(
  'absent capability question: the spectre route stays uncovered (no fake credit)',
  makeRepo(spectreVisible, { inventory: SPECTRE_INVENTORY }),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

checkExit(
  'an exported builder that is never imported or called is not a console surface',
  makeRepo(
    {
      ...spectreVisible,
      'web/src/features/never-imported.ts': `import { capabilityQuestion } from '@/lib/auth/capabilities'
export function neverCalled() {
  return capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  })
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

checkExit(
  'an unrelated local namesake of capabilityQuestion is not a console surface',
  makeRepo(
    {
      ...spectreVisible,
      'web/src/features/never-imported.ts': `function capabilityQuestion(x: unknown) { return x }
export const inert = capabilityQuestion({
  kind: 'surface',
  operation: '${SPECTRE_OP}',
  workspaceId: 'w1',
})
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

checkExit(
  'an unused intermediate consumer does not cover a question it never receives',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const question = capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  })
  return can('session:read') && question.operation
}
function unusedConsumer(question: { kind: string; operation: string }) {
  return useCapability(question)
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

checkExit(
  'a dead hook in an unimported module is not coverage',
  makeRepo(
    {
      ...spectreVisible,
      'web/src/features/never-imported.ts': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
export function unusedHook() {
  return useCapability(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }))
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

// IR2: the wrapper name does not establish React identity. This function never runs
// its callback, so the question does not exist at runtime and must earn no credit.
checkExit(
  'a local useMemo namesake that does not invoke its callback earns no credit',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
function useMemo<T>(_factory: () => T, _deps: readonly unknown[]): T | null { return null }
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const question = useMemo(() => capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }), [])
  const observation = useCapability(question)
  return observation.access
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

checkExit(
  'a consumer inside an ignored local callback is not reachable',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
function useCallback(_ignored: () => unknown, _deps: readonly unknown[]): null { return null }
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  useCallback(() => useCapability(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  })), [])
  return control
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

// IR3: importing a file is only a bound on the graph. The real `can()` makes View
// a root, but there is no call edge from it to unusedHook, so the hook is not a surface.
checkExit(
  'a never-called hook in the same live module earns no credit',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth()
  return can('session:read')
}
export function unusedHook() {
  return useCapability(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }))
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

checkExit(
  'a hook reached by a direct call from the can-root earns credit',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
function useSpectre() {
  return useCapability(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }))
}
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  return useSpectre().access
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

checkExit(
  'a capability child reached through JSX from the can-root earns credit',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
function CapabilityChild() {
  const observation = useCapability(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }))
  return <span>{observation.access}</span>
}
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  return <CapabilityChild />
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

checkExit(
  'a re-exported alias of React useMemo preserves a consumed question',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/lib/react-hooks.ts': `export { useMemo as useQuestionMemo } from 'react'\n`,
      'web/src/features/visible.tsx': `import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
import { useQuestionMemo } from '@/lib/react-hooks'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const question = useQuestionMemo(() => capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }), [])
  return useCapability(question).access
}
`,
    },
    { inventory: SPECTRE_INVENTORY, tsconfig: INSTALLED_REACT_TSCONFIG },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

checkExit(
  'React namespace useCallback preserves a consumed question builder',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import * as React from 'react'
import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const ask = React.useCallback(() => capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }), [])
  return useCapability(ask()).access
}
`,
    },
    { inventory: SPECTRE_INVENTORY, tsconfig: INSTALLED_REACT_TSCONFIG },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

// CCR2-IR1: React's installed declaration is external, but useCallback retains its
// argument instead of invoking it. Keeping the value alive with `void ask` must not
// manufacture a consumer. The called twin proves that the real declaration resolved
// and that invoking the returned callback establishes the missing execution edge.
checkExit(
  'installed React useCallback retained without invocation earns no credit',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import * as React from 'react'
import { capabilityQuestion, useCapabilityPreflight } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const preflight = useCapabilityPreflight()
  const ask = React.useCallback(() => preflight.request(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  })), [preflight])
  void ask
  return control
}
`,
    },
    { inventory: SPECTRE_INVENTORY, tsconfig: INSTALLED_REACT_TSCONFIG },
  ),
  0,
  UNCOVERED_LINE,
  { args: [], stderrMustNotMatch: CREDIT_LINE },
)

checkExit(
  'installed React useCallback earns credit once its returned callback is invoked',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import * as React from 'react'
import { capabilityQuestion, useCapabilityPreflight } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const preflight = useCapabilityPreflight()
  const ask = React.useCallback(() => preflight.request(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  })), [preflight])
  void ask()
  return control
}
`,
    },
    { inventory: SPECTRE_INVENTORY, tsconfig: INSTALLED_REACT_TSCONFIG },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

checkExit(
  'installed React useMemo factory still executes and earns consumer credit',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import * as React from 'react'
import { capabilityQuestion, useCapabilityPreflight } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const preflight = useCapabilityPreflight()
  const request = React.useMemo(() => preflight.request(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  })), [preflight])
  void request
  return control
}
`,
    },
    { inventory: SPECTRE_INVENTORY, tsconfig: INSTALLED_REACT_TSCONFIG },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

checkExit(
  'a can-root nested in a React callback keeps its containing hook reachable',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { useMemo } from 'react'
import { capabilityQuestion, useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export function View() {
  const { can } = useAuth()
  const control = useMemo(() => can('voice:policy:admin'), [can])
  const observation = useCapability(capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  }))
  return control && observation.access
}
`,
    },
    { inventory: SPECTRE_INVENTORY, tsconfig: INSTALLED_REACT_TSCONFIG },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

checkExit(
  'the shared projection path (FeatureView.capability.surface + useCapability) is a consumer',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/registry.ts': `import { capabilityQuestion } from '@/lib/auth/capabilities'
export const SPECTRE_SURFACE = '${SPECTRE_OP}'
export function spectreSurfaceQuestion(workspace: string | null): { kind: string; operation: string } | null {
  if (!workspace) return null
  return capabilityQuestion({ kind: 'surface', operation: SPECTRE_SURFACE, workspaceId: workspace })
}
export interface FeatureCapability {
  surface: (workspace: string | null) => { kind: string; operation: string } | null
  deepLink?: (
    workspace: string | null,
    search: string,
  ) => { kind: string; operation: string } | null
}
export interface FeatureView {
  capability?: FeatureCapability
}
export const FEATURE_VIEWS: FeatureView[] = [
  { capability: { surface: spectreSurfaceQuestion } },
]
`,
      'web/src/features/visible.tsx': `import { useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
import { FEATURE_VIEWS } from '@/features/registry'
const VIEW = FEATURE_VIEWS[0]
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const observation = useCapability(VIEW?.capability?.surface('w1') ?? null)
  return observation.access
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

// ---------------------------------------------------------------------------
// The edition seam of the console room. `PANEL_EXTENSIONS.consoleAccess` is optional: the
// edition that owns the room's authority supplies it, and the installed Community
// composition (`features/extensions.ts`, a frozen literal) declares nothing there. Both
// reads of that seam — the registry's `capability` and the operation hook — must resolve to
// "no question / the reflected hook" in that tree. The same reads stay unreadable whenever
// the composition could be carrying something this guard cannot see.
//
// Each case is the real shape reduced: the registry entry that writes
// `PANEL_EXTENSIONS.consoleAccess?.capability`, and the hook that picks
// `PANEL_EXTENSIONS.consoleAccess?.useOperation ?? useReflectedOperation`.
// ---------------------------------------------------------------------------
const SEAM_EXTENSIONS = (composition) => `import type { FeatureCapability } from './registry'
export interface ConsoleAccess {
  readonly capability: FeatureCapability
  readonly useOperation: (operation: string, permission: string) => boolean
}
export interface PanelExtensions { readonly consoleAccess?: ConsoleAccess }
${composition}
`
const SEAM_REGISTRY = (spectreCapability = '{ surface: spectreSurface }') => `import { capabilityQuestion } from '@/lib/auth/capabilities'
import { PANEL_EXTENSIONS } from './extensions'
type Question = { kind: string; operation: string }
export interface FeatureCapability {
  surface: (workspace: string | null) => Question | null
  navigation?: (workspace: string | null) => readonly [Question | null, Question | null] | undefined
}
export interface FeatureView {
  id: string
  capability?: FeatureCapability
}
declare function opaqueNavigation(workspace: string | null): readonly [Question | null, Question | null] | undefined
declare const extraCapability: Partial<FeatureCapability>
function spectreNavigation(_workspace: string | null): readonly [Question | null, Question | null] | undefined {
  return undefined
}
function spectreSurface(workspace: string | null): Question | null {
  if (!workspace) return null
  return capabilityQuestion({ kind: 'surface', operation: '${SPECTRE_OP}', workspaceId: workspace })
}
export const FEATURE_VIEWS: FeatureView[] = [
  { id: 'spectre', capability: ${spectreCapability} },
  { id: 'console', capability: PANEL_EXTENSIONS.consoleAccess?.capability },
]
`
const SEAM_VISIBLE = `import { useCapability } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
import { FEATURE_VIEWS } from './registry'
const VIEW = FEATURE_VIEWS[0]
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const observation = useCapability(VIEW?.capability?.surface('w1') ?? null)
  const landing = VIEW?.capability?.navigation?.('w1')
  const landingOne = useCapability(landing?.[0] ?? null)
  return observation.access + landingOne.access
}
`
const SEAM_COMPOSITION = 'export const PANEL_EXTENSIONS: PanelExtensions = Object.freeze({})'
const seamQuestionRepo = (composition, spectreCapability) =>
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/extensions.ts': SEAM_EXTENSIONS(composition),
      'web/src/features/registry.ts': SEAM_REGISTRY(spectreCapability),
      'web/src/features/visible.tsx': SEAM_VISIBLE,
    },
    { inventory: SPECTRE_INVENTORY },
  )

checkExit(
  'the edition capability the installed composition omits carries no question, its sibling is still credited',
  seamQuestionRepo(SEAM_COMPOSITION),
  0,
  CREDIT_LINE,
  { args: [] },
)
check(
  'an edition capability from a producer this guard cannot read stays unreadable',
  seamQuestionRepo(
    'declare function loadAccess(): ConsoleAccess\n' +
      'export const PANEL_EXTENSIONS: PanelExtensions = Object.freeze({ consoleAccess: loadAccess() })',
  ),
  ['unreadable - @ web/src/features/visible.tsx:7', 'unreadable - @ web/src/features/visible.tsx:9'],
)
check(
  'an unfrozen composition cannot vouch that the edition capability is absent',
  seamQuestionRepo('export const PANEL_EXTENSIONS: PanelExtensions = {}'),
  ['unreadable - @ web/src/features/visible.tsx:7', 'unreadable - @ web/src/features/visible.tsx:9'],
)
check(
  'a navigation question from a producer this guard cannot read stays unreadable',
  seamQuestionRepo(SEAM_COMPOSITION, '{ surface: spectreSurface, navigation: opaqueNavigation }'),
  ['unreadable - @ web/src/features/visible.tsx:9'],
)
checkExit(
  'a readable navigation writer and an element access of its result are a consumed question',
  seamQuestionRepo(SEAM_COMPOSITION, '{ surface: spectreSurface, navigation: spectreNavigation }'),
  0,
  CREDIT_LINE,
  { args: [] },
)
check(
  'a spread beside the capability fields may carry them, so the registry entry is unreadable',
  seamQuestionRepo(SEAM_COMPOSITION, '{ surface: spectreSurface, ...extraCapability }'),
  ['unreadable - @ web/src/features/visible.tsx:7', 'unreadable - @ web/src/features/visible.tsx:9'],
)
// The Business shape: the edition DOES fill the seam. A present, frozen consoleAccess is not an
// omission, so neither the capability nor the hook is read as absent.
const SEAM_PRESENT = 'const realCapability: FeatureCapability = { surface: () => null }\n' +
  'export const PANEL_EXTENSIONS: PanelExtensions = Object.freeze({ consoleAccess: Object.freeze({\n' +
  '  capability: realCapability, useOperation: (_operation: string, _permission: string) => true }) })'
check(
  'a present edition capability is not an omission',
  seamQuestionRepo(SEAM_PRESENT),
  ['unreadable - @ web/src/features/visible.tsx:7', 'unreadable - @ web/src/features/visible.tsx:9'],
)

const SEAM_AUTHORITY = `import { useAuth } from '@/lib/auth/context'
import { PANEL_EXTENSIONS } from './extensions'
function useReflectedOperation(_operation: string, permission: string): boolean {
  const { can } = useAuth()
  return can(permission)
}
export function useConsoleOperation(operation: string, permission: string): boolean {
  const useOperation = PANEL_EXTENSIONS.consoleAccess?.useOperation ?? useReflectedOperation
  return useOperation(operation, permission)
}
`
const seamOperationRepo = (composition, permission) =>
  makeRepo({
    'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
    'web/src/features/extensions.ts': SEAM_EXTENSIONS(composition),
    'web/src/features/registry.ts': SEAM_REGISTRY(),
    'web/src/features/authority.ts': SEAM_AUTHORITY,
    'web/src/features/screen.tsx': view(`  return useConsoleOperation('POST /v1/things', '${permission}')`)
      .replace("import { useAuth }", "import { useConsoleOperation } from './authority'\nimport { useAuth }"),
  })

check(
  'the reflected operation hook beside an omitted edition hook resolves its permission',
  seamOperationRepo(SEAM_COMPOSITION, 'session:read'),
  [],
)
check(
  'the reflected operation hook still reports a permission the engine does not declare',
  seamOperationRepo(SEAM_COMPOSITION, 'ghost:read'),
  ['undeclared ghost:read @ web/src/features/authority.ts:5'],
)
check(
  'a present edition hook is not an omission: the reflected permission stays unreadable',
  seamOperationRepo(SEAM_PRESENT, 'session:read'),
  ['unreadable - @ web/src/features/authority.ts:5'],
)
check(
  'an edition hook this guard cannot read leaves the reflected permission unreadable',
  seamOperationRepo(
    'declare function loadAccess(): ConsoleAccess\n' +
      'export const PANEL_EXTENSIONS: PanelExtensions = Object.freeze({ consoleAccess: loadAccess() })',
    'session:read',
  ),
  ['unreadable - @ web/src/features/authority.ts:5'],
)

checkExit(
  'import aliases of the real builder and hook still count as a consumed question',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/spectre.tsx': `import { capabilityQuestion as ask, useCapability as observe } from '@/lib/auth/capabilities'
import { useAuth } from '@/lib/auth/context'
export const SPECTRE_SURFACE = '${SPECTRE_OP}'
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const observation = observe(ask({
    kind: 'surface',
    operation: SPECTRE_SURFACE,
    workspaceId: 'w1',
  }))
  return observation.access
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  0,
  CREDIT_LINE,
  { args: [] },
)

{
  const mutantDir = fs.mkdtempSync(path.join(process.env.TMPDIR || os.tmpdir(), 'console-perms-cap-'))
  const mutantGuard = path.join(mutantDir, 'check-console-perms.mjs')
  const src = fs.readFileSync(GUARD, 'utf8')
  const needle =
    'function recordConsumedCapabilityQuestionSite(operation, node) {\n' +
    '  capabilityQuestions.push({ operation, node })\n' +
    '}'
  const mutated = src.replace(
    needle,
    'function recordConsumedCapabilityQuestionSite(operation, node) {\n' +
      '  /* removed-recognizer control: credit is stripped */\n' +
      '}',
  )
  if (mutated === src || mutated.includes('capabilityQuestions.push({ operation, node })')) {
    failures++
    console.error('\n✗ removed-recognizer: mutant of consumed-credit did not apply')
    results.push({ name: 'removed-recognizer: consumed-credit mutant applies', ok: false })
  } else {
    fs.writeFileSync(mutantGuard, mutated)
    checkExit(
      'removed-recognizer: blanking consumed credit leaves the spectre route uncovered',
      makeRepo(
        {
          'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
          'web/src/features/spectre.tsx': capsView(`'${SPECTRE_OP}'`),
        },
        { inventory: SPECTRE_INVENTORY },
      ),
      0,
      UNCOVERED_LINE,
      { guard: mutantGuard, args: [], stderrMustNotMatch: CREDIT_LINE },
    )
  }
  if (!process.env.CONSOLE_PERMS_SELFTEST_KEEP) removeFixture(mutantDir)
}

checkExit(
  'a live-file namesake of capabilityQuestion is unreadable, not a surface',
  makeRepo(
    {
      'web/src/lib/auth/capabilities.ts': CAPS_MODULE,
      'web/src/features/visible.tsx': `import { useAuth } from '@/lib/auth/context'
function capabilityQuestion(x: unknown) { return x }
export function View() {
  const { can } = useAuth(); const control = can('voice:policy:admin')
  const inert = capabilityQuestion({
    kind: 'surface',
    operation: '${SPECTRE_OP}',
    workspaceId: 'w1',
  })
  return can('session:read') && inert
}
`,
    },
    { inventory: SPECTRE_INVENTORY },
  ),
  1,
  /named capabilityQuestion/,
  { args: [] },
)

// ---------------------------------------------------------------------------
console.log(
  `\ncheck-console-perms self-test: ${results.length - failures}/${results.length} cases pass ` +
    `(${results.filter((r) => r.name.startsWith('fail-closed') || r.name.includes('undeclared') || r.name.includes('divergent') || r.name.includes('unreadable') || r.name.includes('sink')).length} red-by-construction).`,
)
if (failures) {
  console.error(`${failures} self-test case(s) FAILED — the guard does not behave as documented.`)
  process.exit(1)
}
