// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A cache key that does not name the tenant attributes one tenant's data to another.
//
// ⛔ THE CONTRACT IS WRITTEN, and it was the code that did not honor it. `lib/api/query.ts`, verbatim:
// «Tenant-scoped data MUST include the active tenant id in its key (via `tenantScope`), so
// switching tenant cache-isolates and refetches cleanly».
//
// ⛔ WHY IT MATTERS, with the three pieces measured:
//   1 · the authenticated request is marked — the client sets `X-Olivares-Tenant`
//       (`lib/api/client.ts:213`) except on anonymous ones, so the SAME route is evaluated under
//       different scopes and MAY return different content (it may coincide by chance;
//       what cannot be done is to count on it);
//   2 · the cache is NOT cleared when the tenant changes — `app/providers.tsx` only clears the
//       workspace, and `queryClient.clear()` lives in `logout` (`lib/auth/context.tsx:217`);
//   3 · without the tenant slot, switching tenant does NOT change the key, so **while the
//       entry is still fresh react-query does not fire another request**: the screen keeps rendering what
//       the previous one had, with the new tenant's name on top. Once the `staleTime: 30_000` has passed the entry
//       becomes stale, but react-query schedules nothing on its own: a trigger is needed
//       —window focus or a remount— to correct it.
//
// 18 such keys came out in six features —model access rules, cost centers, allocation
// statements, rates, seats, knowledge scans, DLP rules, calibration items and
// report runs—, and in those same six the right factory ALREADY EXISTED. The behavior
// witness is in `models/access-view.test.tsx`; this guard closes the CLASS.
//
// THE RULE: a `queryKey` written as an ARRAY LITERAL is valid only if it carries a tenant
// identifier, or if the route it reads is a deployment one and not a tenant one (explicit list below).
// Everything else goes through the feature's factory, which already reserves the slot.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { floorFor } from '@/test/edition-folders'

const RAIZ = resolve(__dirname, '..')

/**
 * DEPLOYMENT keys, not tenant keys. Each one with the reason why its data is the same
 * for all tenants — not «I do not know how to fix it».
 */
const GLOBALES: Record<string, string> = {
  // The OpenAPI document the engine serves: identical for every tenant.
  'openapi-spec': 'el contrato del motor no depende del inquilino',
  // `/v1/server-info` es NO autenticado (`lib/hooks/use-server-info.ts`).
  'server-info': 'ruta sin autenticar, previa a cualquier inquilino',
  // `POST /v1/invites/preview` goes `anonymous: true`: the client strips the
  // session and `X-Olivares-Tenant` (`lib/api/client.ts`, `opts.anonymous`), so
  // only the invitation token, never in the key, decides the answer.
  'invite-preview': 'anonymous route, read before sign-in, before any tenant',
  // `/v1/console/activation*` — «global, superadmin-gated» (`console/api.ts`).
  'console|activation-preview':
    'activation belongs to the deployment, not to the tenant',
  // `/v1/m/agenttools/*` are registered with HandleSystem: the tools installed on the
  // host, their versions, their jobs and this server's Ollama belong to the deployment, are
  // read by a system administrator and the route ignores the tenant selection.
  'agent-tools':
    'herramientas del host: rutas de sistema que ignoran el inquilino (HandleSystem)',
}

/** An identifier that names the tenant inside the key. */
const LLEVA_INQUILINO = /\b(activeTenant|tenantId|tenant)\b/

function files(dir: string, out: string[] = []): string[] {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) files(p, out)
    else if (/\.tsx?$/.test(n) && !n.includes('.test.')) out.push(p)
  }
  return out
}

/** The `queryKey:`s written as a literal array that do not name the tenant. */
export function clavesSinInquilino(
  src: string,
): { clave: string; motivo: string }[] {
  const fuera: { clave: string; motivo: string }[] = []
  for (const m of src.matchAll(/queryKey:\s*\[/g)) {
    // Closes the bracket counting nesting; a key may carry objects and arrays.
    let prof = 0
    let j = m.index + m[0].length - 1
    for (; j < src.length; j++) {
      if (src[j] === '[') prof++
      else if (src[j] === ']') {
        prof--
        if (prof === 0) break
      }
    }
    const clave = src.slice(m.index + m[0].length - 1, j + 1)
    // ⛔ THE DECOY: `['knowledge', 'tenant', 'scans']` satisfied the expression without segregating
    // anything, because the word was INSIDE a string. Strings are emptied before
    // asking, so only a real identifier counts.
    const sinCadenas = clave.replace(/'[^']*'/g, "''").replace(/"[^"]*"/g, '""')
    if (LLEVA_INQUILINO.test(sinCadenas)) continue
    const segmentos = [...clave.matchAll(/'([^']*)'/g)].map((s) => s[1])
    const uno = segmentos[0] ?? ''
    const dos = segmentos.slice(0, 2).join('|')
    if (uno in GLOBALES || dos in GLOBALES) continue
    fuera.push({
      clave: clave.replace(/\s+/g, ' '),
      motivo: uno || '(sin literal)',
    })
  }
  return fuera
}

describe('cache keys name the tenant', () => {
  it('no screen writes a literal key without the tenant slot', () => {
    const infractores: string[] = []
    let visitados = 0
    let clavesVistas = 0
    for (const f of files(RAIZ)) {
      visitados++
      const src = readFileSync(f, 'utf8')
      clavesVistas += [...src.matchAll(/queryKey:/g)].length
      for (const c of clavesSinInquilino(src)) {
        infractores.push(`${f.slice(RAIZ.length + 1)}  ${c.clave}`)
      }
    }
    // ⛔ THESE TWO BOUNDS GO BEFORE THE VERDICT, and a mutant put them there: neutralizing the walk
    // —a badly resolved root, a filter that excludes everything, an extra `slice`— left the list of
    // offenders empty and the cell GREEN over a full tree. A guard that has not proven
    // that it LOOKED does not fail: it certifies. It is checked that it walked files AND that it saw keys in them.
    expect(visitados).toBeGreaterThan(300)
    expect(clavesVistas).toBeGreaterThan(30)

    expect(infractores).toEqual([])
  })

  /**
   * Positive sweep control: the Audit screen must be visited, its tenant-scoped literal
   * must be present, and the detector must accept it. An empty or misdirected sweep cannot
   * pass silently. If this read moves to a factory, update the anchor to another real read.
   */
  it('the sweep reaches the real tree', () => {
    const fs = files(RAIZ)
    expect(fs.length).toBeGreaterThan(300)

    const ancla = fs.find((f) => f.endsWith('audit/audit-view.tsx'))
    expect(ancla).toBeDefined()
    const src = readFileSync(ancla as string, 'utf8')
    expect(src).toContain("queryKey: ['audit', activeTenant, scope, 'head']")
    expect(clavesSinInquilino(src)).toEqual([])
  })

  /**
   * ⛔ THE GUARD'S SELF-TEST. A watchman that has not been tested against the BAD case certifies instead of
   * watching: if the bracket closed wrongly, or the expression did not match, this guard would come out
   * green over a tree full of violations and nobody would notice. It is tested in both
   * directions, with the good case included.
   */
  it('la guarda caza el caso malo y deja pasar el bueno', () => {
    // MALO: literal sin inquilino.
    expect(
      clavesSinInquilino(`useQuery({ queryKey: ['finops', 'statements'] })`),
    ).toHaveLength(1)
    // GOOD 1: the literal carries the tenant.
    expect(
      clavesSinInquilino(
        `useQuery({ queryKey: ['finops', activeTenant, 'statements'] })`,
      ),
    ).toEqual([])
    // BUENO 2: clave de despliegue declarada.
    expect(
      clavesSinInquilino(`useQuery({ queryKey: ['openapi-spec', 'beta'] })`),
    ).toEqual([])
    // GOOD 3: the factory is not a literal and is not looked at.
    expect(
      clavesSinInquilino(`useQuery({ queryKey: finopsKeys.statements(x) })`),
    ).toEqual([])
    // BAD with nesting: the bracket closes properly and it is still caught.
    expect(
      clavesSinInquilino(
        `useQuery({ queryKey: ['knowledge', 'scans', { limit: 25 }] })`,
      ),
    ).toHaveLength(1)
    // BAD with DECOY: the word inside a string segregates nothing and is no excuse.
    expect(
      clavesSinInquilino(
        `useQuery({ queryKey: ['knowledge', 'tenant', 'scans'] })`,
      ),
    ).toHaveLength(1)
    // Invalid spread: spreading a base key does not visibly prove tenant scope;
    // the base may or may not contain it. `[...queryKey, 'used-by']` violates the rule just
    // like a flat literal.
    expect(
      clavesSinInquilino(`useQuery({ queryKey: [...queryKey, 'used-by'] })`),
    ).toHaveLength(1)
    // Invalid spread with a decoy: a tenant name inside a string does not scope a spread
    // key. A special case for spreads must not inspect raw strings.
    expect(
      clavesSinInquilino(
        `useQuery({ queryKey: [...queryKey, 'used-by', 'tenant'] })`,
      ),
    ).toHaveLength(1)
    // BUENO 4: the DERIVED key names the tenant with a real identifier, even when
    // the base already carried it — the key declares its own scope.
    expect(
      clavesSinInquilino(
        `useQuery({ queryKey: [...queryKey, 'used-by', roster, tenant] })`,
      ),
    ).toEqual([])
  })
})

/**
 * ⛔ AND THE HALF THAT WAS MISSING, which the external cross-check pointed out: the guard above looks at
 * LITERAL arrays, and today **474 of 523** key registrations go through a FACTORY. A mutant that
 * removed the tenant INSIDE `knowledgeKeys.scans` touches no caller, the textual guard does not see it,
 * Models' behavior witness does not see it — and it reintroduces the whole leak.
 *
 * It is checked in two halves, because neither alone is enough:
 *
 *   1 · STATIC — which entries do not DECLARE the tenant as their first parameter. Each one has
 *       to be below with its MEASURED reason, not an assumed one.
 *   2 · AT RUNTIME — for the ones that do declare it, they are called with a sentinel and the sentinel
 *       has to APPEAR in the key. Declaring it and discarding it is the mutant that the static half
 *       does not see.
 *
 * The rule that decides, and can be checked from the client: an entry whose route is
 * `/v1/m/<ns>/…` is a tenant one; `/v1/console/…` and `/v1/system/…` belong to the deployment.
 */
const FABRICAS = import.meta.glob('./*/api.ts', { eager: true }) as Record<
  string,
  Record<string, unknown>
>

/** Entries without a tenant, with the reason why their data is NOT a tenant's. */
const NO_SON_DE_INQUILINO: Record<string, string> = {
  'identity.authSessions':
    '`/v1/auth/sessions` uses humanSessionRoute; handleAuthSessions calls ListOwnSessions ' +
    "(core/auth/session_inventory.go), which filters by the calling person and the credential's " +
    'fixed SessionScope, not the active tenant selection',
  // The three in `lib/api/query.ts` that really belong to the DEPLOYMENT, now that the ratchet
  // finally looks at that directory. Each one with its reason, which is what the exemption costs.
  'lib-api.serverInfo':
    '`/v1/server-info` es NO autenticado: se lee antes de que haya inquilino',
  'lib-api.whoami':
    '`/v1/whoami` describe al PRINCIPAL, no a un inquilino: es el mismo dato mire donde mire',
  'lib-api.orgs':
    '`/v1/system/orgs` es la lista de inquilinos — no puede vivir dentro de uno',
  'agent-tools.*':
    '`/v1/m/agenttools/*` uses HandleSystem: host tools belong to the ' +
    'deployment and the route ignores tenant selection (the same reason as GLOBALES)',
  'backups.*': 'BASE `/v1/console/dr` — the backup belongs to the deployment',
  'logs.*': 'BASE `/v1/console/logs` — the log buffer belongs to the process',
  'tenants.*':
    '`/v1/system/orgs` — the list of tenants does not live inside one',
  'residency.*':
    '`/v1/system/residency` and `/v1/system/orgs` — system registry',
  'console.*':
    '`/v1/console/…`, labeled «global, superadmin-gated» in the client itself. The two with ' +
    '`scope` ARE tenant ones: `scope` is the tenant id, it is just not called that.',
  'alerting.consoleDestinations':
    '`/v1/console/notify-destinations` uses `systemRoute("system:admin")` and its list ignores the ' +
    'module context (`handleListNotifyDestinations(w, r, _ ModuleContext)`, ' +
    'core/api/handlers_notify_destinations.go:21): deployment destinations, not tenant ones. ' +
    'The other `notifyKeys` entries DO carry `t`.',
  'health.publicStatus': '`/status`, the public page, unauthenticated',
  'operations.publicStatus':
    '`/status`, the public status page read without sign-in: the same for every tenant',
  'reporting.reports':
    '`handleListReports(w, _ *http.Request, _ api.ModuleContext)` — static catalog in code, ' +
    'ignores request and context (modules/reporting/api.go)',
  'providers.presets':
    '`handleListProviderPresets(w, _ *http.Request, _ api.ModuleContext)` ignores request and ' +
    'context and returns `modelprovider.Presets()`, a clone of the closed vendor table compiled ' +
    'into the binary (modules/sessions/provider_record_api.go:126, ' +
    'connectors/modelprovider/presets.go:88): the same rows for every tenant',
  'governance.emergingStandards':
    '`handleEmergingStandards(w, _, _)` — same pattern, «design-toward» registry in code ' +
    '(modules/governance/emerging.go)',
}

const CENTINELA = 'T-CENTINELA'

/** Factory entries whose FIRST parameter is not the tenant. */
function entradasSinInquilinoDeclarado(src: string): string[] {
  const fuera: string[] = []
  for (const f of src.matchAll(/export const \w*Keys\s*=\s*\{/g)) {
    let prof = 0
    let j = f.index + f[0].length - 1
    for (; j < src.length; j++) {
      if (src[j] === '{') prof++
      else if (src[j] === '}') {
        prof--
        if (prof === 0) break
      }
    }
    const cuerpo = src.slice(f.index + f[0].length - 1, j + 1)
    for (const e of cuerpo.matchAll(/^ {2}(\w+):\s*(\([^)]*\)\s*=>|\[)/gm)) {
      const firma = e[2]
      const args = firma.startsWith('(')
        ? firma.slice(1, firma.indexOf(')'))
        : ''
      const primero = (args.split(',')[0] ?? '').split(':')[0].trim()
      if (!['tenant', 't', 'tenantId'].includes(primero)) fuera.push(e[1])
    }
  }
  return fuera
}

// ⛔ THE FILTER WAS BY NAME, AND THAT LEFT `lib/api/` OUT BY CONSTRUCTION.
//
// The file walk below ALREADY covers all of `web/src` (its root is `src/`, not `src/features/`), so the
// walk DID reach `lib/api/`. What excluded it was the `.endsWith('/api.ts')` below: in that
// directory THERE IS NO file called `api.ts`. The two shared factories live in
// `lib/api/search.ts` (`searchKeys`) and `lib/api/query.ts` (`queryKeys`), and neither was
// called that, so this ratchet never looked at them.
//
// ⚠ And that is why the fix was NOT «add `lib/api/api.ts` to the pattern»: THAT PATTERN MATCHES ZERO FILES.
// The battery would stay green and the gap would look closed — the class «a blind gate does not fail:
// it CERTIFIES». It is filtered by what the file IS (it exports a `*Keys` factory), not by what it is called.
function exportaFabricaDeClaves(p: string): boolean {
  if (!/\.ts$/.test(p)) return false
  return /export const \w*Keys\s*=\s*\{/.test(readFileSync(p, 'utf8'))
}

/** The label that names an entry: the feature, or the shared directory. */
function etiquetaDe(p: string): string {
  const rel = p.slice(RAIZ.length + 1)
  const partes = rel.split('/')
  if (partes[0] === 'features') return partes[1]
  // `lib/api/query.ts` -> `lib-api`: it is not a feature and must not pretend to be one.
  return partes.slice(0, -1).join('-')
}

describe('the key factories reserve the tenant slot', () => {
  it('every entry without a tenant has a written, measured reason', () => {
    const sinRazon: string[] = []
    let vistas = 0
    for (const f of files(RAIZ).filter(exportaFabricaDeClaves)) {
      const feature = etiquetaDe(f)
      for (const entrada of entradasSinInquilinoDeclarado(
        readFileSync(f, 'utf8'),
      )) {
        vistas++
        const id = `${feature}.${entrada}`
        if (`${feature}.*` in NO_SON_DE_INQUILINO || id in NO_SON_DE_INQUILINO)
          continue
        sinRazon.push(id)
      }
    }
    // The bound, for the same reason as above: a guard that does not prove that it LOOKED certifies.
    expect(vistas).toBeGreaterThan(20)
    expect(sinRazon).toEqual([])
  })

  it('the one that declares the tenant REALLY puts it in the key', () => {
    const failing: string[] = []
    let comprobadas = 0
    for (const [ruta, mod] of Object.entries(FABRICAS)) {
      const feature = ruta.split('/')[1]
      for (const [nombre, fabrica] of Object.entries(mod)) {
        if (!/Keys$/.test(nombre)) continue
        if (typeof fabrica !== 'object' || fabrica === null) continue
        for (const [entrada, f] of Object.entries(
          fabrica as Record<string, unknown>,
        )) {
          const id = `${feature}.${entrada}`
          if (
            `${feature}.*` in NO_SON_DE_INQUILINO ||
            id in NO_SON_DE_INQUILINO
          )
            continue
          if (typeof f !== 'function') {
            failing.push(`${id}: is not a function`)
            continue
          }
          comprobadas++
          let clave: unknown
          try {
            clave = (f as (...a: unknown[]) => unknown)(CENTINELA, 'a', 'b')
          } catch {
            failing.push(`${id}: threw`)
            continue
          }
          if (!JSON.stringify(clave)?.includes(CENTINELA)) failing.push(id)
        }
      }
    }
    // The Community export withholds the edition folders and their key factories: it checked
    // 119 on main 4b85d876 (2026-11-28), so its floor is below that. The floor guards against an
    // empty sweep, not drift.
    expect(comprobadas).toBeGreaterThan(floorFor(300, 90))
    expect(failing).toEqual([])
  })
})
