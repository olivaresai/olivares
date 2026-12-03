// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A CONSOLE WRITE NAMES THE TENANT IT WAS ASKED IN.
//
// The client reads the active tenant when a request STARTS (lib/api/client.ts). A mutation paused
// offline and resumed after a tenant switch therefore goes to the tenant switched to, unless the
// write carries the tenant captured when the person acted. That takes two
// things, and this census checks both on the syntax tree:
//
// 1. WRITES. Every API wrapper that writes (http.post, put, patch, delete and their WithMeta and
//    Raw forms, in any source file: a feature's api.ts, a second client file such as sso-api.ts
//    or edition-*-api.ts, a component that writes inline) takes a tenant-carrying parameter (`TenantRequestOptions`,
//    or an options type that includes `tenant`) AND passes it in the http call's request options,
//    its third argument, which is where the client sets the tenant header. A wrapper that takes
//    the tenant and drops it, or sends it only in the body, is as unbound as one that never took it.
// 2. MUTATIONS. Every `use…Mutation({ … })` takes the tenant from its own variables, given at
//    `mutate()` when the person acted. TanStack runs a resumed mutation, and its callbacks, with
//    the options of the LATEST render, so a tenant read from the render (`activeTenant`, an outer
//    `tenant`, `session.tenant`, `getTenant()`) inside `mutationFn`, `onSuccess` or
//    `invalidateKeys` is the tenant switched to, not the one asked in.
//
// 3. TRANSPORTS AND DECLARED CROSS-TENANT WRITES. The client sends a tenant-scoped write only
//    when the tenant it goes to, the tenant it was asked in and the session's tenant are one
//    (lib/api/tenant-stamp.ts). Two things step outside that, and each is recorded; a new one
//    fails. A request sent around the client (`fetch`, XMLHttpRequest, `sendBeacon`, a WebSocket
//    or EventSource opened outside lib/api/client.ts); what is recorded today is six reads or the
//    session's own route (the OpenAPI spec, the dictation model, /healthz, the SSE reader, the
//    browser session, the dictionaries) and two tenant-scoped writes: the agent launch, refused
//    by its step-up attempt's guard and aborted by its signal on any switch, and the API
//    playground, which sends what the person composed in the tenant on screen at the click. And
//    a write that says it acts in another tenant than the session's (`crossTenant: true`): the
//    person's saved choice of organization, kept in one fixed row of theirs.
//
// 4. READS ON A WRITE'S PATH. A function that sends a write with an explicit tenant (a bulk
//    action's run, a read-modify-write) reads what it writes back under that same tenant: every
//    `…Api.get…`/`list…` call in it names the tenant too. A read left to the active tenant, then
//    PUT to the tenant of the click, copies one tenant's data into another.
//
// What each finds on main when it was written is recorded in tenant-bound-writes.baseline.json,
// tenant-bound-transports.baseline.json, tenant-bound-mutations.baseline.json and
// tenant-bound-path-reads.baseline.json: auth and system routes that hold no tenant data, and code
// not bound yet. A NEW one fails here. Bind it, or, for a route with no tenant data, add it to the
// baseline in a reviewed change. An entry that is bound since must leave its baseline, so the
// lists only shrink. Regenerate: OLIVARES_UPDATE_GOLDEN=1 vitest run src/lint/tenant-bound-writes.
/// <reference types="node" />
import {
  existsSync,
  readFileSync,
  readdirSync,
  statSync,
  writeFileSync,
} from 'node:fs'
import { join, relative, resolve } from 'node:path'
import ts from 'typescript'
import { describe, expect, it } from 'vitest'

const SRC = resolve(__dirname, '..')
const WRITES_BASELINE = join(__dirname, 'tenant-bound-writes.baseline.json')
const MUTATIONS_BASELINE = join(
  __dirname,
  'tenant-bound-mutations.baseline.json',
)
const PATH_READS_BASELINE = join(
  __dirname,
  'tenant-bound-path-reads.baseline.json',
)
const TRANSPORTS_BASELINE = join(
  __dirname,
  'tenant-bound-transports.baseline.json',
)
/** The client itself, the one place a console request may reach the network. */
const CLIENT = 'lib/api/client.ts'
/** A transport a browser offers besides the client. */
const TRANSPORT =
  /\bfetch\(|XMLHttpRequest|sendBeacon|WebSocket|EventSource|crossTenant/

/** The http methods that write; each takes its request options third. */
const WRITE = /^(?:post|put|patch|delete)(?:WithMeta)?$|^putRaw$/
/** An options type that can carry the tenant the person acted in. */
const BINDS =
  /\b(?:TenantRequestOptions|RequestOptions|CallOptions|MutationOptions|ActionRequest)\b|\btenant\b/
/** A name that holds a tenant, or reads it (`getTenant()` reads it when the request starts). */
const TENANT = /^(?:get)?(?:active|current|selected)?tenant(?:id|slug)?$/i
/** A mutation hook: useMutation, usePrivilegedMutation, … */
const MUTATION_HOOK = /^use\w*Mutation$/

/** Every non-test .ts/.tsx file under `dir`, keyed by its path from src/. */
function sourceFiles(dir: string, out = new Map<string, string>()) {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) {
      if (name !== 'test' && name !== 'node_modules') sourceFiles(path, out)
    } else if (
      /\.tsx?$/.test(name) &&
      !/\.(?:test|spec)\.tsx?$/.test(name) &&
      !name.endsWith('.d.ts')
    ) {
      out.set(relative(SRC, path), readFileSync(path, 'utf8'))
    }
  }
  return out
}

function parse(rel: string, text: string) {
  return ts.createSourceFile(
    rel,
    text,
    ts.ScriptTarget.Latest,
    true,
    rel.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS,
  )
}

/** Visits `node` and everything under it, types left out. */
function walk(node: ts.Node, visit: (n: ts.Node) => void) {
  visit(node)
  ts.forEachChild(node, (child) => {
    if (!ts.isTypeNode(child)) walk(child, visit)
  })
}

/** The names a parameter, a variable or a destructuring declares. */
function bindingNames(name: ts.BindingName, out: Set<string>) {
  if (ts.isIdentifier(name)) out.add(name.text)
  else
    for (const el of name.elements)
      if (!ts.isOmittedExpression(el)) bindingNames(el.name, out)
}

/** Whether `id` reads a value (not a declaration, a property name or a label). */
function isRead(id: ts.Identifier): boolean {
  const p = id.parent
  if (ts.isPropertyAccessExpression(p)) return p.expression === id
  if (ts.isBindingElement(p)) return p.initializer === id
  if (
    ts.isPropertyAssignment(p) ||
    ts.isMethodDeclaration(p) ||
    ts.isVariableDeclaration(p) ||
    ts.isParameter(p) ||
    ts.isFunctionDeclaration(p) ||
    ts.isFunctionExpression(p)
  )
    return p.name !== id
  return !(
    ts.isJsxAttribute(p) ||
    ts.isImportSpecifier(p) ||
    ts.isImportClause(p) ||
    ts.isNamespaceImport(p) ||
    ts.isLabeledStatement(p) ||
    ts.isBreakOrContinueStatement(p)
  )
}

/** The identifiers an expression reads. */
function reads(node: ts.Node): string[] {
  const out: string[] = []
  walk(node, (n) => {
    if (ts.isIdentifier(n) && isRead(n)) out.push(n.text)
  })
  return out
}

/** `a` of `a.b.c`, `a.b()`, `a!.b`, `a[0]`. */
function root(e: ts.Expression): ts.Expression {
  while (
    ts.isPropertyAccessExpression(e) ||
    ts.isElementAccessExpression(e) ||
    ts.isCallExpression(e) ||
    ts.isNonNullExpression(e) ||
    ts.isParenthesizedExpression(e) ||
    ts.isAsExpression(e)
  )
    e = e.expression
  return e
}

/** The wrapper a write belongs to: the nearest property, method or function above a function. */
function wrapperOf(call: ts.Node): string {
  let inFunction = false
  let fallback: string | undefined
  for (let a = call.parent; a; a = a.parent) {
    if (ts.isFunctionLike(a)) inFunction = true
    if (!inFunction) continue
    if (ts.isPropertyAssignment(a) || ts.isMethodDeclaration(a))
      return a.name.getText()
    if (
      !fallback &&
      (ts.isVariableDeclaration(a) || ts.isFunctionDeclaration(a)) &&
      a.name
    )
      fallback = a.name.getText()
  }
  return fallback ?? '(module)'
}

/** Whether `e` has a `tenant: …` property read from one of `params`. */
function namesTenantFrom(e: ts.Node, params: Set<string>): boolean {
  let found = false
  walk(e, (n) => {
    if (
      ts.isPropertyAssignment(n) &&
      TENANT.test(n.name.getText()) &&
      reads(n.initializer).some((r) => params.has(r))
    )
      found = true
  })
  return found
}

/** Whether `call`'s request options carry a tenant one of the functions around it was given. */
function forwardsTenant(call: ts.CallExpression): boolean {
  const carriers = new Set<string>()
  const params = new Set<string>()
  let outermost: ts.Node | undefined
  for (let a = call.parent; a; a = a.parent) {
    if (!ts.isFunctionLike(a)) continue
    outermost = a
    for (const p of a.parameters) {
      bindingNames(p.name, params)
      if (BINDS.test(p.type?.getText() ?? '')) bindingNames(p.name, carriers)
      else if (ts.isIdentifier(p.name)) {
        if (TENANT.test(p.name.text)) carriers.add(p.name.text)
      } else
        for (const el of p.name.elements)
          if (
            !ts.isOmittedExpression(el) &&
            TENANT.test((el.propertyName ?? el.name).getText())
          )
            bindingNames(el.name, carriers)
    }
  }
  // A local built from a carrier carries it too: `const opts = { ...request, query }`, and so
  // does one that names a tenant a parameter brought: `{ tenant: intent.tenant, query }`.
  const locals: [ts.BindingName, string[]][] = []
  if (outermost)
    walk(outermost, (n) => {
      if (!ts.isVariableDeclaration(n) || !n.initializer) return
      if (namesTenantFrom(n.initializer, params)) bindingNames(n.name, carriers)
      locals.push([n.name, reads(n.initializer)])
    })
  for (let grew = true; grew;) {
    grew = false
    for (const [name, from] of locals) {
      const before = carriers.size
      if (from.some((r) => carriers.has(r))) bindingNames(name, carriers)
      grew ||= carriers.size > before
    }
  }
  const options = call.arguments[2]
  if (!options) return false
  return (
    reads(options).some((r) => carriers.has(r)) ||
    namesTenantFrom(options, params)
  )
}

/** "<file>#<wrapper>" for each wrapper in an api.ts that writes without passing on a tenant. */
function unboundWrites(rel: string, sf: ts.SourceFile): string[] {
  const out: string[] = []
  walk(sf, (n) => {
    if (!ts.isCallExpression(n) || !ts.isPropertyAccessExpression(n.expression))
      return
    const { expression: target, name } = n.expression
    if (!ts.isIdentifier(target) || target.text !== 'http') return
    if (!WRITE.test(name.text) || forwardsTenant(n)) return
    out.push(`${rel}#${wrapperOf(n)}`)
  })
  return out
}

/** The names declared inside `node`: parameters, variables, functions. */
function declaredIn(node: ts.Node): Set<string> {
  const out = new Set<string>()
  walk(node, (n) => {
    if (
      ts.isParameter(n) ||
      ts.isVariableDeclaration(n) ||
      ts.isBindingElement(n)
    )
      bindingNames(n.name, out)
    else if (ts.isFunctionDeclaration(n) && n.name) out.add(n.name.text)
  })
  return out
}

/** Whether `name`, read at `at`, is declared by a function between `at` and `top`. */
function boundAt(at: ts.Node, name: string, top: ts.Node): boolean {
  for (let a = at.parent; a && a !== top; a = a.parent)
    if (ts.isFunctionLike(a) && declaredIn(a).has(name)) return true
  return false
}

/** Whether a mutation's options read a tenant that is not in its own variables. */
function readsRenderTenant(options: ts.ObjectLiteralExpression): boolean {
  const local = (at: ts.Node, name: string) => boundAt(at, name, options)
  let found = false
  walk(options, (n) => {
    if (ts.isIdentifier(n) && TENANT.test(n.text) && isRead(n)) {
      if (!local(n, n.text)) found = true
    } else if (ts.isPropertyAccessExpression(n) && TENANT.test(n.name.text)) {
      // `session.tenant`, `auth.getTenant()`; a key factory's `keys.tenant(…)` is a call, not a read.
      const called = ts.isCallExpression(n.parent) && n.parent.expression === n
      if (called && !/^get/i.test(n.name.text)) return
      const r = root(n.expression)
      if (!ts.isIdentifier(r) || !local(r, r.text)) found = true
    } else if (
      ts.isPropertyAssignment(n) &&
      TENANT.test(n.name.getText()) &&
      !reads(n.initializer).some((r) => local(n, r))
    ) {
      // `{ tenant: t }` with a `t` from outside the mutation.
      found = true
    }
  })
  return found
}

/** The function a mutation is declared in, and the variable it is assigned to. */
function mutationName(call: ts.CallExpression): string {
  const v =
    ts.isVariableDeclaration(call.parent) && ts.isIdentifier(call.parent.name)
      ? call.parent.name.text
      : 'mutation'
  for (let a = call.parent; a; a = a.parent) {
    if (
      (ts.isFunctionDeclaration(a) ||
        ts.isFunctionExpression(a) ||
        ts.isMethodDeclaration(a)) &&
      a.name
    )
      return `${a.name.getText()}.${v}`
    if (
      (ts.isArrowFunction(a) || ts.isFunctionExpression(a)) &&
      (ts.isVariableDeclaration(a.parent) ||
        ts.isPropertyAssignment(a.parent)) &&
      a.parent.initializer === a
    )
      return `${a.parent.name.getText()}.${v}`
  }
  return `(module).${v}`
}

/** "<file>#<function>.<variable>" for each mutation that reads the tenant from the render. */
function renderTenantMutations(rel: string, sf: ts.SourceFile): string[] {
  const out: string[] = []
  walk(sf, (n) => {
    if (!ts.isCallExpression(n)) return
    const callee = ts.isPropertyAccessExpression(n.expression)
      ? n.expression.name
      : n.expression
    if (!ts.isIdentifier(callee) || !MUTATION_HOOK.test(callee.text)) return
    const options = n.arguments[0]
    if (!options || !ts.isObjectLiteralExpression(options)) return
    if (readsRenderTenant(options)) out.push(`${rel}#${mutationName(n)}`)
  })
  return out
}

/** A read of an api object: `notifyApi.getRoute(…)`, `catalogApi.listInstances(…)`. */
const API_READ = /^(?:get|list|read|fetch)[A-Z]?/

/** Whether a call's arguments name a tenant: `{ tenant }`, `{ tenant: t }`, `request`. */
function callNamesTenant(call: ts.CallExpression): boolean {
  return call.arguments.some((arg) => {
    let found = false
    walk(arg, (n) => {
      if (
        (ts.isPropertyAssignment(n) || ts.isShorthandPropertyAssignment(n)) &&
        TENANT.test(n.name.getText())
      )
        found = true
      if (ts.isIdentifier(n) && /^(?:request|tenant)$/.test(n.text))
        found = true
    })
    return found
  })
}

/** The calls whose nearest enclosing function is `fn`. */
function ownCalls(fn: ts.Node): ts.CallExpression[] {
  const out: ts.CallExpression[] = []
  const visit = (n: ts.Node) => {
    if (n !== fn && ts.isFunctionLike(n)) return
    if (ts.isCallExpression(n)) out.push(n)
    ts.forEachChild(n, visit)
  }
  visit(fn)
  return out
}

/** "<outer>.<inner>" names of a function: the declarations around it, outermost first. */
function pathName(fn: ts.Node): string {
  const names: string[] = []
  for (let a: ts.Node | undefined = fn; a; a = a.parent) {
    if ((ts.isFunctionDeclaration(a) || ts.isMethodDeclaration(a)) && a.name)
      names.unshift(a.name.getText())
    else if (
      (ts.isVariableDeclaration(a) || ts.isPropertyAssignment(a)) &&
      ts.isIdentifier(a.name)
    )
      names.unshift(a.name.text)
  }
  return names.slice(-2).join('.') || '(module)'
}

/** "<file>#<outer>.<inner>" for each function that writes with a tenant and reads without it. */
function unboundPathReads(rel: string, sf: ts.SourceFile): string[] {
  const out: string[] = []
  walk(sf, (fn) => {
    if (!ts.isFunctionLike(fn)) return
    const calls = ownCalls(fn)
    const api = (c: ts.CallExpression) =>
      ts.isPropertyAccessExpression(c.expression) &&
      ts.isIdentifier(c.expression.expression) &&
      /Api$/.test(c.expression.expression.text)
        ? c.expression.name.text
        : null
    const writesWithTenant = calls.some((c) => {
      const m = api(c)
      return m !== null && !API_READ.test(m) && callNamesTenant(c)
    })
    if (!writesWithTenant) return
    const unbound = calls.some((c) => {
      const m = api(c)
      return m !== null && API_READ.test(m) && !callNamesTenant(c)
    })
    if (unbound) out.push(`${rel}#${pathName(fn)}`)
  })
  return out
}

/** What the census finds in a set of files keyed by their path from src/. */
/** "<file>#<transport>" for each request this file sends around the client. */
function rawTransports(rel: string, sf: ts.SourceFile): string[] {
  const out = new Set<string>()
  walk(sf, (n) => {
    if (
      ts.isPropertyAssignment(n) &&
      n.name.getText() === 'crossTenant' &&
      n.initializer.kind === ts.SyntaxKind.TrueKeyword
    ) {
      out.add(`${rel}#crossTenant`)
    } else if (ts.isNewExpression(n) && ts.isIdentifier(n.expression)) {
      const name = n.expression.text
      if (/^(?:XMLHttpRequest|WebSocket|EventSource)$/.test(name))
        out.add(`${rel}#${name}`)
    } else if (ts.isCallExpression(n)) {
      const callee = n.expression
      const name = ts.isIdentifier(callee)
        ? callee.text
        : ts.isPropertyAccessExpression(callee)
          ? callee.name.text
          : ''
      if (name === 'sendBeacon') out.add(`${rel}#sendBeacon`)
      // `fetch(…)`, `window.fetch(…)`, `globalThis.fetch(…)`: not a method of something else.
      else if (
        name === 'fetch' &&
        (ts.isIdentifier(callee) ||
          (ts.isPropertyAccessExpression(callee) &&
            ts.isIdentifier(callee.expression) &&
            /^(?:window|globalThis|self)$/.test(callee.expression.text)))
      )
        out.add(`${rel}#fetch`)
    }
  })
  return [...out]
}

function censusOf(files: Map<string, string>): {
  writes: string[]
  mutations: string[]
  pathReads: string[]
  transports: string[]
} {
  const writes = new Set<string>()
  const mutations: string[] = []
  const pathReads = new Set<string>()
  const transports = new Set<string>()
  for (const [rel, text] of files) {
    if (rel !== CLIENT && TRANSPORT.test(text))
      for (const t of rawTransports(rel, parse(rel, text))) transports.add(t)
    // Writes are wherever `http` is called, not only in a feature's api.ts: a client split into
    // sso-api.ts or edition-*-api.ts, or a component that writes inline, sends the same request.
    const hasWrite = text.includes('http.')
    const hasMutation = text.includes('Mutation')
    const hasApiCall = /Api\.\w+\(/.test(text) && text.includes('tenant')
    if (!hasWrite && !hasMutation && !hasApiCall) continue
    const sf = parse(rel, text)
    if (hasWrite) for (const w of unboundWrites(rel, sf)) writes.add(w)
    if (hasApiCall) for (const r of unboundPathReads(rel, sf)) pathReads.add(r)
    if (hasMutation) {
      // Two mutations of one name in one function are told apart by their order.
      for (const m of renderTenantMutations(rel, sf)) {
        let key = m
        for (let i = 2; mutations.includes(key); i++) key = `${m}~${i}`
        mutations.push(key)
      }
    }
  }
  return {
    writes: [...writes].sort(),
    mutations: mutations.sort(),
    transports: [...transports].sort(),
    pathReads: [...pathReads].sort(),
  }
}

function judge(found: string[], baseline: string, unbound: string) {
  const recorded: string[] = JSON.parse(readFileSync(baseline, 'utf8'))
  expect(
    found.filter((w) => !recorded.includes(w)),
    unbound,
  ).toEqual([])
  // A recorded entry that is bound now leaves the list. One whose file is not in this tree (a
  // feature the Community export withholds) is not judged here.
  expect(
    recorded.filter(
      (w) => !found.includes(w) && existsSync(join(SRC, w.split('#')[0])),
    ),
    'bound since it was recorded: remove it from the baseline',
  ).toEqual([])
}

describe('tenant-bound console writes', () => {
  const tree = censusOf(sourceFiles(SRC))

  it('names the tenant on every new write and mutation, and the baselines only shrink', () => {
    if (process.env.OLIVARES_UPDATE_GOLDEN === '1') {
      for (const [path, list] of [
        [WRITES_BASELINE, tree.writes],
        [MUTATIONS_BASELINE, tree.mutations],
        [PATH_READS_BASELINE, tree.pathReads],
        [TRANSPORTS_BASELINE, tree.transports],
      ] as const)
        writeFileSync(path, JSON.stringify(list, null, 2) + '\n')
      return
    }
    judge(
      tree.writes,
      WRITES_BASELINE,
      'a console write that does not pass on a tenant: take `request: TenantRequestOptions` and pass it to the http call',
    )
    judge(
      tree.mutations,
      MUTATIONS_BASELINE,
      'a mutation that reads the tenant from the render: pass it in the variables at `mutate()` and read it from them',
    )
    judge(
      tree.pathReads,
      PATH_READS_BASELINE,
      'a read on the path of a tenant-bound write that leaves its tenant to the active one: pass the same tenant to the read',
    )
    judge(
      tree.transports,
      TRANSPORTS_BASELINE,
      'a request sent around the API client: send it through `http` or `apiFetchRaw` (lib/api/client.ts), which stamp a tenant-scoped write and refuse it after a switch of tenant',
    )
  })

  it('sees the writes and mutations it is about', () => {
    // A census that matches nothing proves nothing: what the Community source bound is seen as
    // bound, and something recorded unbound is still seen as unbound.
    for (const bound of [
      'features/security/api.ts#setEnforcement',
      'features/security/api.ts#createCase',
      'features/workspace-templates/api.ts#remove',
    ])
      expect(tree.writes).not.toContain(bound)
    expect(tree.writes.length).toBeGreaterThan(0)
    for (const bound of [
      'features/voice/voice-view.tsx#VoicePolicyDialog.save',
      'features/shared/admission/policy.tsx#PolicyForm.mutation',
      'features/alerting/alerting-view.tsx#RoutesTab.del',
      'features/alerting/alerting-view.tsx#RouteDialog.save',
      'features/agent-tools/profile-runtime.tsx#ClaudeRuntime.save',
    ])
      expect(tree.mutations).not.toContain(bound)
    // The bulk enable/disable reads each route under the tenant it writes it to.
    expect(tree.pathReads).not.toContain(
      'features/alerting/alerting-view.tsx#RoutesTab.setEnabled',
    )
    // A mutation recorded unbound is still seen as unbound.
    expect(tree.mutations).toContain(
      'features/agent-tools/tool-versions.tsx#VersionSelection.save',
    )
    // Writes outside a feature's api.ts are seen too: the sign-in route in lib/api (no tenant
    // data, recorded), and an inline component write bound since.
    expect(tree.writes).toContain('lib/api/endpoints.ts#login')
    expect(tree.writes).not.toContain(
      'features/home/your-accounts.tsx#mutationFn',
    )
    // A request around the client is seen (the browser session's own route, recorded), and the
    // client itself is not one.
    expect(tree.transports).toContain('lib/auth/browser-session.ts#fetch')
    expect(tree.transports).not.toContain(`${CLIENT}#fetch`)
    // What the census found reading the tenant from the render, bound since.
    for (const bound of [
      'features/agent-groups/forms.tsx#AgentGroupForm.mutation',
      'features/home/your-accounts.tsx#AccountRow.signOut',
      'features/sourcescope/posture-decider.ts#usePostureDecider.decideMutation',
    ])
      expect(tree.mutations).not.toContain(bound)
  })
})

describe('the census catches', () => {
  const api = (wrapper: string) =>
    new Map([
      [
        'features/probe/api.ts',
        `import { http, type TenantRequestOptions } from '@/lib/api/client'
export const probeApi = {
${wrapper}
}
`,
      ],
    ])
  const view = (options: string) =>
    new Map([
      [
        'features/probe/probe-view.tsx',
        `export function ProbeView({ body, session }: Props) {
  const { activeTenant } = useAuth()
  const tenant = activeTenant
  const save = useMutation({
${options}
  })
  return <button onClick={() => save.mutate({ body, tenant: activeTenant })} />
}
`,
      ],
    ])

  it('(a) a wrapper that takes the tenant and drops it', () => {
    for (const wrapper of [
      `  probeWrite: (body: Body, request: TenantRequestOptions) =>
    http.post<Body>('/v1/m/probe', body),`,
      `  probeWrite: (body: Body, tenantId: string) =>
    http.postWithMeta<Body>('/v1/m/probe', { ...body, tenant_id: tenantId }),`,
    ])
      expect(censusOf(api(wrapper)).writes, wrapper).toEqual([
        'features/probe/api.ts#probeWrite',
      ])
  })

  it('(c) a request sent around the client, and not one through it', () => {
    const files = new Map([
      [
        'features/probe/probe-view.tsx',
        `export async function probe(body: string) {
  await fetch('/v1/m/probe', { method: 'POST', body })
  navigator.sendBeacon('/v1/m/probe/beacon', body)
  const socket = new WebSocket('/v1/m/probe/live')
  await http.post('/v1/m/probe', body, askedIn(tenant))
  await http.put('/v1/m/probe/choice', body, { tenant: home, crossTenant: true })
  await queryClient.fetchQuery(probeQuery)
  return socket
}
`,
      ],
      [CLIENT, `export async function send() { return fetch('/v1/x') }\n`],
    ])
    expect(censusOf(files).transports).toEqual([
      'features/probe/probe-view.tsx#WebSocket',
      'features/probe/probe-view.tsx#crossTenant',
      'features/probe/probe-view.tsx#fetch',
      'features/probe/probe-view.tsx#sendBeacon',
    ])
  })

  it('(a) a write outside api.ts, in the component that sends it', () => {
    const files = new Map([
      [
        'features/probe/probe-view.tsx',
        `export function ProbeView({ id }: Props) {
  const save = useMutation({
    mutationFn: () => http.post(\`/v1/m/probe/\${id}/sign-out\`, {}),
  })
  return <button onClick={() => save.mutate()} />
}
`,
      ],
    ])
    expect(censusOf(files).writes).toEqual([
      'features/probe/probe-view.tsx#mutationFn',
    ])
  })

  it('(a) and not a wrapper that passes it on', () => {
    for (const wrapper of [
      `  probeWrite: (body: Body, request: TenantRequestOptions) =>
    http.post<Body>('/v1/m/probe', body, request),`,
      `  probeWrite: (body: Body, request: TenantRequestOptions) => {
    const opts = { ...request, query: { dry: true } }
    return http.put<Body>('/v1/m/probe', body, opts)
  },`,
      `  probeWrite: (intent: Intent) => {
    const opts = { tenant: intent.tenant, query: { mode: 'plan' } }
    return http.postWithMeta<Body>(intent.path, intent.body, opts)
  },`,
      `  probeWrite: (id: string, { tenant }: TenantRequestOptions) =>
    http.delete(\`/v1/m/probe/\${id}\`, undefined, { tenant }),`,
    ])
      expect(censusOf(api(wrapper)).writes, wrapper).toEqual([])
  })

  it('(b) a mutation that takes the tenant from the render', () => {
    for (const options of [
      `    mutationFn: ({ body }: Vars) =>
      probeApi.probeWrite(body, { tenant: activeTenant }),`,
      `    mutationFn: (body: Body) => probeApi.probeWrite(body, { tenant }),`,
      `    mutationFn: (body: Body) =>
      probeApi.probeWrite(body, { tenant: session.tenant }),`,
      `    mutationFn: (body: Body) =>
      probeApi.probeWrite(body, { tenant: getTenant() }),`,
      `    mutationFn: ({ body, tenant }: Vars) => probeApi.probeWrite(body, { tenant }),
    onSuccess: () => qc.invalidateQueries({ queryKey: probeKeys.all(activeTenant) }),`,
      `    mutationFn: ({ body, tenant }: Vars) => probeApi.probeWrite(body, { tenant }),
    invalidateKeys: [probeKeys.all(activeTenant)],`,
      `    mutationFn: ({ body, tenant }: Vars) => probeApi.probeWrite(body, { tenant }),
    onSuccess: () => qc.invalidateQueries({ queryKey: probeKeys.all(tenant) }),`,
    ])
      expect(censusOf(view(options)).mutations, options).toEqual([
        'features/probe/probe-view.tsx#ProbeView.save',
      ])
  })

  it('(b) and not a mutation that takes it from its variables', () => {
    for (const options of [
      `    mutationFn: ({ body, tenant }: Vars) => probeApi.probeWrite(body, { tenant }),
    onSuccess: (_data, { tenant }) =>
      qc.invalidateQueries({ queryKey: probeKeys.all(tenant) }),`,
      `    mutationFn: (vars: Vars) =>
      probeApi.probeWrite(vars.body, { tenant: vars.tenant }),
    onSettled: (_d, _e, vars) => probeKeys.tenant(vars.tenant),`,
    ])
      expect(censusOf(view(options)).mutations, options).toEqual([])
  })

  const bulk = (body: string) =>
    new Map([
      [
        'features/probe/probe-view.tsx',
        `export function ProbeView({ activeTenant }: Props) {
  const setEnabled = async (id: string, enabled: boolean, tenant: string | null) => {
${body}
  }
  return <BulkBar run={(id) => setEnabled(id, true, activeTenant)} />
}
`,
      ],
    ])

  it('(d) a read on a tenant-bound write path that leaves the tenant to the active one', () => {
    expect(
      censusOf(
        bulk(`    const current = await probeApi.getProbe(id)
    await probeApi.updateProbe(id, { ...current, enabled }, { tenant })`),
      ).pathReads,
    ).toEqual(['features/probe/probe-view.tsx#ProbeView.setEnabled'])
  })

  it('(d) and not one that reads under the same tenant, nor a write without a tenant', () => {
    for (const body of [
      `    const current = await probeApi.getProbe(id, { tenant })
    await probeApi.updateProbe(id, { ...current, enabled }, { tenant })`,
      `    const current = await probeApi.getProbe(id)
    await probeApi.updateProbe(id, { ...current, enabled })`,
    ])
      expect(censusOf(bulk(body)).pathReads, body).toEqual([])
  })
})
