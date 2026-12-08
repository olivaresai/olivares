// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// ⛔ THE SUBJECTS ARE DERIVED FROM THE ENGINE, NOT FROM A HAND-WRITTEN LIST (H14 of the cross-check).
//
// `step-up-behind-a-stale-pregate.test.tsx` checks four files that I enumerated. That holds
// while the list is up to date and silently stops holding as soon as someone adds a caller:
// turning onboarding into a manual mutation tomorrow would turn nothing red. Here the list is
// COMPUTED: it reads which `core/api` handlers call `requireStepUp`, with which routes they are
// registered, and which console method requests each of those routes.
//
// What is pinned is the ACCOUNTING, not the implementation: every route gated by the engine has
// to have a locatable caller in the console, and none can drop off the radar without
// this cell saying so. Who answers the ceremony correctly is checked by the other cells.
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'

const AQUI = dirname(fileURLToPath(import.meta.url))
const RAIZ = join(AQUI, '..', '..', '..', '..')
const CORE_API = join(RAIZ, 'core', 'api')
const WEB_SRC = join(RAIZ, 'web', 'src')
const CLIENTE_GENERADO = join(WEB_SRC, 'lib', 'api', 'openapi.gen.ts')
const ACCESS_REVIEW_EXPORT_CALLER =
  'features/authorization/access-review-api.ts'
const HOLDS_ACCESS_REVIEW_EXPORT_CALLER = existsSync(
  join(WEB_SRC, ACCESS_REVIEW_EXPORT_CALLER),
)

const goFuentes = () =>
  readdirSync(CORE_API)
    .filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .map((f) => readFileSync(join(CORE_API, f), 'utf8'))

/** Body of each `func (s *Server) X(...)`, up to the next `func`. */
function cuerposDeHandler(src: string): Map<string, string> {
  const out = new Map<string, string>()
  const re = /func \(s \*Server\) (\w+)\(/g
  let m: RegExpExecArray | null
  while ((m = re.exec(src)) !== null) {
    const fin = src.indexOf('\nfunc ', m.index + m[0].length)
    out.set(m[1], src.slice(m.index, fin === -1 ? src.length : fin))
  }
  return out
}

/**
 * Handlers gateados por AAL3.
 *
 * ⛔ TWO LEVELS, AND BOTH CAME FROM MEASURING, not from assuming:
 *  · DIRECT — the body calls `s.requireStepUp(...)`.
 *  · INHERITED (one level) — `handleSetSuperadminActive` is NOT registered on any route: it is called by
 *    `handleEnableSuperadmin` and `handleDisableSuperadmin`, which are. Without this step, two truly
 *    gated routes stayed out of the census and nobody noticed.
 *
 * CEILING: only ONE level of inheritance. A chain of three hops would not be seen, and it is said here instead
 * of letting the number look complete.
 */
function handlersGateados(): { directos: Set<string>; todos: Set<string> } {
  const cuerpos = new Map<string, string>()
  for (const src of goFuentes())
    for (const [n, c] of cuerposDeHandler(src)) cuerpos.set(n, c)

  const directos = new Set<string>()
  for (const [n, c] of cuerpos)
    if (c.includes('.requireStepUp(')) directos.add(n)

  const todos = new Set(directos)
  for (const [n, c] of cuerpos) {
    if (todos.has(n)) continue
    for (const g of directos)
      if (c.includes(`s.${g}(`)) {
        todos.add(n)
        break
      }
  }
  return { directos, todos }
}

/**
 * Route constants: literals and concatenations of a known constant.
 * `authzenExportPath = authzenBasePath + "/access-review/export"` is the real case that forced
 * resolving concatenation; without it, the access-review export route came out as `<const>`.
 * CEILING: only `CONST + "literal"` concatenation, resolved to a fixed point.
 */
function constantesDeRuta(): Map<string, string> {
  const consts = new Map<string, string>()
  const fuentes = goFuentes()
  for (const src of fuentes)
    for (const m of src.matchAll(/(\w+)\s*=\s*"(\/[^"]*)"/g))
      if (!consts.has(m[1])) consts.set(m[1], m[2])
  for (let i = 0; i < 4; i++)
    for (const src of fuentes)
      for (const m of src.matchAll(/(\w+)\s*=\s*(\w+)\s*\+\s*"([^"]*)"/g)) {
        if (consts.has(m[1])) continue
        const base = consts.get(m[2])
        if (base !== undefined) consts.set(m[1], base + m[3])
      }
  return consts
}

interface RutaGateada {
  verbo: string
  ruta: string
  handler: string
}

/** Routes in `server.go` whose handler is gated, with the prefix of the nested `Route(...)`s. */
function rutasGateadas(gated: Set<string>): RutaGateada[] {
  const consts = constantesDeRuta()
  const server = readFileSync(join(CORE_API, 'server.go'), 'utf8')
  const pila: Array<[number, string]> = []
  const out: RutaGateada[] = []
  for (const linea of server.split('\n')) {
    const ind = linea.length - linea.trimStart().length
    while (pila.length && pila[pila.length - 1][0] >= ind) pila.pop()
    const ruta = /\w+\.Route\("([^"]+)"/.exec(linea)
    if (ruta) {
      pila.push([ind, ruta[1]])
      continue
    }
    // Two registration forms: `r.Post(path, s.h)` and
    // `coreRoute(r, "POST", path, <admission>, s.h)` (core_routes.go). Groups 1-4 are router,
    // verb, literal path and path const in both; coreRoute adds the admission as group 5; the
    // handler is the last group.
    // A coreRoute admission can carry the gate itself: `s.mcpManagementRoute(true)` reaches
    // `requireStepUp` through `mcpGatewayAdmission`, so the route counts when the handler OR an
    // `s.X(` call in its admission is gated.
    const verbo =
      /(\w+)\.(Get|Put|Post|Delete|Patch)\((?:"([^"]*)"|(\w+)),\s*s\.(\w+)\)/.exec(
        linea,
      ) ??
      /coreRoute\((\w+),\s*"(GET|PUT|POST|DELETE|PATCH)",\s*(?:"([^"]*)"|(\w+)),\s*(.*),\s*s\.(\w+)\)/.exec(
        linea,
      )
    if (!verbo) continue
    const handler = verbo[verbo.length - 1]
    const admision = verbo.length > 6 ? verbo[5] : ''
    const porAdmision = [...admision.matchAll(/\bs\.(\w+)\(/g)].some((m) =>
      gated.has(m[1]),
    )
    if (!gated.has(handler) && !porAdmision) continue
    const p = verbo[3] ?? consts.get(verbo[4] ?? '') ?? `<${verbo[4]}>`
    const prefijo = pila.map(([, x]) => x).join('')
    // ⛔ `/v1` IS NOT UNIVERSAL. `authzenExportPath` is registered on the ROOT router
    // (`r.Post(authzenExportPath, …)`, server.go:586) and is already absolute: `/access/v1/...`.
    // Prefixing it gave `/v1/access/v1/...`, a route that does not exist — and the census counted it as
    // an orphan, that is, it invented a finding. Only what hangs from `v1` is prefixed.
    const enV1 = verbo[1] === 'v1' || pila.length > 0
    const base = enV1 && !p.startsWith('/access/') ? `/v1${prefijo}${p}` : p
    out.push({
      verbo: verbo[2].toUpperCase(),
      ruta: base.replace(/\/\//g, '/').replace(/\/$/, ''),
      handler,
    })
  }
  return out
}

const RUTA = String.raw`\/(?:v1|access)\/[^'"\x60\s]*`

/**
 * Paths a file COMPOSES from a base of its own: `${BASE}/schedule` with
 * `const BASE = '/v1/console/dr'`, or `${ssoConfigPath(scope)}/test` with a function of the
 * same file that returns the base as a literal. That is how the console clients write paths.
 * LIMIT: the base is resolved only within the same file, from a literal; an imported or
 * computed base is not seen.
 */
function rutasCompuestas(src: string): string[] {
  const bases = new Map<string, string[]>()
  for (const m of src.matchAll(
    new RegExp(String.raw`\bconst\s+(\w+)\s*=\s*['"](${RUTA})['"]`, 'g'),
  ))
    bases.set(m[1], [m[2]])
  for (const m of src.matchAll(/\bfunction\s+(\w+)\s*\([^)]*\)[^{]*\{/g)) {
    const fin = src.indexOf('\n}', m.index)
    const cuerpo = src.slice(m.index, fin === -1 ? src.length : fin)
    const literales = [
      ...cuerpo.matchAll(new RegExp(String.raw`['"](${RUTA})['"]`, 'g')),
    ].map((x) => x[1])
    if (literales.length) bases.set(m[1], literales)
  }
  const out: string[] = []
  for (const m of src.matchAll(/`\$\{(\w+)(?:\([^`}]*\))?\}(\/[^`]*)`/g))
    for (const b of bases.get(m[1]) ?? []) out.push(b + m[2])
  return out
}

/**
 * Paths the console requests, literal or composed, with the files that request them.
 *
 * ⛔ THE GENERATED CLIENT IS NOT A CALLER. `lib/api/openapi.gen.ts` names every path of the
 *    documents as a TYPE; counting it located routes that no console file requests as text (DR,
 *    secrets, SSO and the MCP gateway, which their clients compose). Since the Community
 *    documents describe only what Community serves, a paid route left it, and the census called
 *    the route an orphan although its caller was still there.
 */
function consoleRoutes(): Map<string, string[]> {
  const out = new Map<string, string[]>()
  const norm = (r: string) =>
    r
      .replace(/\$\{[^}]*\}/g, '')
      .replace(/\/$/, '')
      .replace(/\?.*$/, '')
  const anda = (dir: string) => {
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = join(dir, e.name)
      if (e.isDirectory()) {
        anda(p)
        continue
      }
      if (!e.name.endsWith('.ts') && !e.name.endsWith('.tsx')) continue
      if (e.name.includes('.test.')) continue
      if (p === CLIENTE_GENERADO) continue
      const src = readFileSync(p, 'utf8')
      const rutas = [
        ...[...src.matchAll(/['"`](\/(?:v1|access)\/[^'"`\s]*)['"`]/g)].map(
          (m) => m[1],
        ),
        ...rutasCompuestas(src),
      ]
      for (const r of rutas) {
        const k = norm(r)
        if (!k) continue
        out.set(k, [...(out.get(k) ?? []), p])
      }
    }
  }
  anda(WEB_SRC)
  return out
}

describe('the census of AAL3-gated writes is DERIVED from the engine', () => {
  const { directos, todos } = handlersGateados()
  const rutas = rutasGateadas(todos)
  const consolePaths = consoleRoutes()

  it('the engine gates handlers, and the derivation finds them', () => {
    // ⛔ Anti-vacuity: if `requireStepUp` were renamed or the `core/api` path changed, everything
    //    else would come out green over ZERO handlers. The exact number is not pinned (it will grow) but a
    //    census that falls to zero is not a census.
    expect(directos.size).toBeGreaterThanOrEqual(20)
    // And inheritance contributes something real: the two superadmin wrappers.
    expect(todos.size).toBeGreaterThan(directos.size)
  })

  it('every derived route resolves to a real route, not to an unresolved constant', () => {
    // ⛔ The silent failure this cuts: `authzenExportPath` came out as `<authzenExportPath>`
    //    and that "route" matches nothing in the console, so the census would have taken it as
    //    nonexistent instead of unresolved.
    const sinResolver = rutas.filter((r) => r.ruta.includes('<'))
    expect(sinResolver.map((r) => `${r.handler} → ${r.ruta}`)).toEqual([])
    expect(rutas.length).toBeGreaterThanOrEqual(20)
  })

  it('⛔ and every gated route has a locatable caller in the console', () => {
    // This is H14: the list of subjects stops being mine. If tomorrow a gated endpoint appears
    // that the console requests from a new file, it comes in by itself; if the caller of one disappears,
    // this cell says so instead of going on checking four files that I wrote one day.
    // ⛔ DECLARED CEILING: routes with a parameter (`/idps/{alias}`) NEVER appear as a literal
    //    in the console, because a helper COMPOSES them (`ssoConfigPath(scope)` + `/idps/${alias}`), so
    //    a sweep of literals cannot see them whole. They are compared by the STABLE prefix
    //    (what comes before the first `{`), which is the most that this method can assert. A
    //    parameterized route whose prefix is in the console counts as located.
    const prefijoEstable = (r: string) => r.split('/{')[0].replace(/\/$/, '')
    const literales = [...consolePaths.keys()]
    const localizada = (r: string) =>
      consolePaths.has(r) ||
      literales.some((l) => l.startsWith(prefijoEstable(r)))
    const huerfanas = rutas
      .filter((r) => !localizada(r.ruta))
      .map((r) => `${r.verbo} ${r.ruta} (${r.handler})`)

    // ⚠ TWO MEASURED EXCEPTIONS, each with its reason. Neither is a blank skip.
    //
    // 1. `/v1/console/sources` (PUT/DELETE) has no dedicated flow in the console: only
    //    `runtime/reload` is consumed. It is in the engine and not in the interface, a product fact,
    //    not a failure of the sweep. If someday the console requests it, the exception is superfluous.
    //
    // 2. `/v1/console/sso/idps/{alias}` (and its `/test`) APPEAR NOWHERE as a literal: the
    //    console COMPOSES them, `${ssoConfigPath(scope)}/idps/${encodeURIComponent(alias)}`
    //    (`ssoConfigPath` in features/console/api.ts, and its copy in sso-api.ts for the
    //    configure and test writes), so neither the whole route nor its prefix is searchable
    //    text. That is the ceiling of the method, not a missing caller: `sso-form.tsx` does
    //    know the ceremony, and `step-up-behind-a-stale-pregate.test.tsx` pins it. What this
    //    census CANNOT claim about those three routes is that it located them itself.
    //
    // 3. Where the tree withholds a paid caller, its gated route is an expected orphan that must
    //    still be an orphan there so the exception cannot outlive its cause:
    //    - In the Community tree (`!HOLDS_EDITION_FOLDERS`), paid console callers (SSO config,
    //      notification destinations, and MCP gateway management) are omitted while the engine
    //      still registers those routes to answer 403; each route stays asserted as an orphan
    //      below so the entry fails immediately once its route leaves the Community engine.
    //    - Outside an assembled licensed tree (`!HOLDS_ACCESS_REVIEW_EXPORT_CALLER`), the sealed
    //      access-review export caller is omitted.
    const COMPUESTAS_NO_LITERALES = ['/v1/console/sso/idps']
    const SIN_INTERFAZ = ['/v1/console/sources']
    const CALLER_WITHHELD = [
      ...(HOLDS_EDITION_FOLDERS
        ? []
        : [
            'DELETE /v1/console/sso (',
            'DELETE /v1/console/sso/require-sso (',
            'PUT /v1/console/notify-destinations (',
            'DELETE /v1/console/notify-destinations (',
            'POST /v1/console/notify-destinations/test (',
            'GET /v1/console/mcp-gateway (',
            'POST /v1/console/mcp-gateway/servers (',
            'PUT /v1/console/mcp-gateway/servers/{id} (',
            'DELETE /v1/console/mcp-gateway/servers/{id} (',
            'POST /v1/console/mcp-gateway/servers/{id}/test (',
            '/v1/console/mcp-gateway/session-tools',
          ]),
      ...(HOLDS_ACCESS_REVIEW_EXPORT_CALLER
        ? []
        : ['/access/v1/access-review/export']),
    ]
    const reales = huerfanas.filter(
      (h) =>
        !SIN_INTERFAZ.some((s) => h.includes(s)) &&
        !COMPUESTAS_NO_LITERALES.some((s) => h.includes(s)) &&
        !CALLER_WITHHELD.some((s) => h.includes(s)),
    )
    expect(reales).toEqual([])
    for (const s of CALLER_WITHHELD)
      expect(
        huerfanas.some((h) => h.includes(s)),
        s,
      ).toBe(true)

    // ⛔ AND EXCEPTION 2 IS JUSTIFIED BY ITS CAUSE, not by word: if someday the route comes to be
    //    written as a literal, the composer disappears and this check turns red so that
    //    the exception is withdrawn instead of staying fossilized.
    //    The composer lives with the provider reads and writes: in the licensed console's
    //    sso-api.ts (Business, EDITIONS I4), which the Community export withholds with the
    //    routes themselves. The exception is held to it wherever it is used.
    if (
      HOLDS_EDITION_FOLDERS &&
      huerfanas.some((h) => COMPUESTAS_NO_LITERALES.some((s) => h.includes(s)))
    ) {
      const compositores = ['api.ts', 'sso-api.ts']
        .map((f) => join(AQUI, f))
        .filter((f) => existsSync(f))
        .map((f) => readFileSync(f, 'utf8'))
      expect(
        compositores.some((c) =>
          c.includes('/idps/${encodeURIComponent(alias)}'),
        ),
      ).toBe(true)
    }
  })

  it('⛔ the gated paid routes keep their caller in the console, not in the generated client', () => {
    // The console is ONE for every edition: the licensed one requests these paid writes
    // (Business: testing an SSO configuration and exporting a sealed access review; Engineer: the
    // session MCP tools switch), and the Community engine refuses them with 403 edition_required.
    // The Community documents no longer describe them, so their caller must be found in the
    // console client that composes them. If one lost it, the licensed console would have lost the
    // call.
    const llamantes = (r: string) =>
      (consolePaths.get(r) ?? []).map((p) => p.slice(WEB_SRC.length + 1))
    if (!HOLDS_EDITION_FOLDERS) {
      // The Community export withholds these callers (sso-api.ts and access-review-api.ts are
      // Business, edition-mcp-gateway-api.ts Engineer) and the SSO save and test handlers: the
      // console it ships requests none of these paid writes, and its engine still gates the
      // session MCP tools switch and the access-review export, whose handlers every build holds.
      expect(llamantes('/v1/console/sso/test')).toEqual([])
      expect(llamantes('/v1/console/mcp-gateway/session-tools')).toEqual([])
      expect(llamantes('/access/v1/access-review/export')).toEqual([])
      expect(rutas.map((x) => x.ruta)).toContain(
        '/v1/console/mcp-gateway/session-tools',
      )
      expect(rutas.map((x) => x.ruta)).toContain(
        '/access/v1/access-review/export',
      )
      return
    }
    expect(llamantes('/v1/console/sso/test')).toContain(
      'features/console/sso-api.ts',
    )
    expect(llamantes('/v1/console/mcp-gateway/session-tools')).toContain(
      'features/console/edition-mcp-gateway-api.ts',
    )
    if (HOLDS_ACCESS_REVIEW_EXPORT_CALLER) {
      expect(llamantes('/access/v1/access-review/export')).toContain(
        ACCESS_REVIEW_EXPORT_CALLER,
      )
    } else {
      expect(llamantes('/access/v1/access-review/export')).toEqual([])
    }
    for (const r of [
      '/v1/console/sso/test',
      '/v1/console/mcp-gateway/session-tools',
      '/access/v1/access-review/export',
    ])
      expect(rutas.map((x) => x.ruta)).toContain(r)
  })
})
