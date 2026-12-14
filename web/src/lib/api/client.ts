// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { ApiError, NetworkError, parseErrorEnvelope } from './errors'
import { InvariantError } from './invariant-error'
import { assertStamp, stampOfWrite, type WriteStamp } from './tenant-stamp'

/**
 * The HTTP client is a THIN layer over fetch. It reimplements no server logic
 * (ARCHITECTURE.md) — it consumes the engine's REST API on the SAME origin (the web is
 * embedded). Responsibilities: relative base URL, bearer-token + tenant-header
 * injection, the error envelope → ApiError mapping, and the 401 hook.
 *
 * Auth/tenant are read through injected getters (configureApiClient) rather than
 * importing the stores, so this module stays dependency-free and trivially
 * testable, and the app wires the real session/tenant/router at bootstrap.
 */
interface ClientConfig {
  /** Current opaque session/API bearer token, or null when anonymous. */
  getToken: () => string | null
  /** Wait for page-load recovery before a new cookie sign-in can supersede it.
   * The browser auth module supplies this; non-browser clients stay independent. */
  beforeBrowserSignIn?: () => Promise<void>
  /** Browser CSRF token; the credential stays in the HttpOnly cookie. */
  getCSRFToken?: () => string | null
  /** Active tenant id for the X-Olivares-Tenant header, or null. */
  getTenant: () => string | null
  /** Called when an authenticated request gets 401 (session expired/revoked). */
  onUnauthorized: () => void
  /** Rotate the session credential and install the new one. Resolves true when a fresh
   * token is in place, false when the session is genuinely over.
   *
   * ⛔ WHY THIS EXISTS. Until now an authenticated 401 went straight to onUnauthorized:
   * the session was cleared, the router sent the operator to /login, and **whatever they
   * had half-filled was gone**. The engine has had `POST /v1/auth/refresh` all along
   * (core/api/handlers_auth.go:269, tested at core/api/api_test.go:304) and the console
   * never called it, so a token that merely EXPIRED was treated exactly like one that was
   * REVOKED. Those are different facts and only one of them should cost the operator work.
   *
   * Left undefined the client behaves exactly as before, which is what every existing test
   * relies on. */
  refreshSession?: () => Promise<boolean>
  /** ISO instant at which the current session credential dies, or null when unknown.
   *
   * ⛔ THIS IS THE FIELD THAT MAKES RENEWAL WORK AT ALL, and the 401 path alone does not.
   * Measured in the engine: the authenticator rejects an expired session outright
   * (core/auth/authenticator.go:140) and `RefreshSession` refuses one explicitly —
   * "refresh extends a live session, it never resurrects a dead one"
   * (core/auth/authenticator.go:572). So by the time a request 401s BECAUSE the credential
   * expired, refreshing with that same credential also 401s. Retrying after the fact
   * cannot fix expiry; only renewing BEFORE it can. */
  getExpiresAt?: () => string | null
  /** The principal epoch (stores/session `principalEpoch`): it moves when the principal the
   * console acts for changes, and not on a renewal. An authenticated request remembers it on
   * entry; if it moved before the request is sent, nothing is sent, and if it moved before the
   * answer is handed back, the answer is dropped (AbortError). An answer read for one person
   * is never delivered to code running for the next. Undefined keeps the client
   * as it was. */
  getPrincipalEpoch?: () => number
  /** A check of whose session the browser's cookie holds, while one is in flight
   * (lib/auth/principal-sync), else null. An authenticated answer that arrives meanwhile
   * waits for it, so the epoch it is then compared with says whether the cookie had changed
   * hands: a read answered for the cookie's new person is never handed to the previous
   * person's console. Undefined keeps the client as it was. */
  getPrincipalSettling?: () => Promise<void> | null
}

/** How close to expiry a request renews first. Wide enough that a slow round trip cannot
 * land after the deadline, narrow enough that an idle console still times out. */
const MARGEN_RENOVACION_MS = 120_000

/**
 * ⛔ THE RENEWAL ROUTE DOES NOT RENEW ITSELF, AND THIS IS A SINGLE FUNCTION ON PURPOSE.
 *
 * The exclusion existed —`puedeReintentar` had it from the start, with its reason written: asking
 * for a refresh in response to the refresh's own 401 is bottomless recursion—. But it was written
 * in ONE of the two paths. The preventive one, which came later, did not copy it.
 *
 * And in production `refreshSession` is another `apiFetch('/v1/auth/refresh')` (`app/providers.tsx`), so
 * without this guard: request → "expires soon" → renew → the refresh's apiFetch → "expires
 * soon" again → renew… **Measured with the real wiring: 1242 sends for a single request.**
 * The tests did not show it because they replaced the renewal with a toy function that does not
 * re-enter the client.
 *
 * Two copies of the same control age apart. Now there is one.
 */
function esLaRutaDeRenovacion(path: string): boolean {
  // Exact, not `startsWith`: the parameters travel separately via `opts.query`, so there is no need to
  // accept suffixes — and accepting them would exclude from renewal sibling routes that do not exist today
  // but that tomorrow would have no reason to inherit this exception. Measured in the engine: the only route
  // registered under that prefix is `POST /auth/refresh` (`core/api/server.go`).
  return path === '/v1/auth/refresh'
}

function caducaPronto(): boolean {
  const iso = config.getExpiresAt?.()
  if (!iso) return false
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return false
  return t - Date.now() <= MARGEN_RENOVACION_MS
}

/** Throws when the principal a request was made for is no longer the one signed in. */
function principalStill(epoch: number | undefined): void {
  if (epoch !== undefined && config.getPrincipalEpoch?.() !== epoch)
    throw new DOMException('The signed-in principal changed.', 'AbortError')
}

let config: ClientConfig = {
  getToken: () => null,
  getTenant: () => null,
  onUnauthorized: () => {},
}

/** ⛔ ONE REFRESH SERVES EVERY CONCURRENT 401, AND THIS IS NOT AN OPTIMISATION — without it
 * the retry is WORSE than the bug. `RefreshSession` ROTATES the credential: the old token
 * stops working the instant the new one is issued (core/api/api_test.go:316 asserts the old
 * one then answers 401). A console screen fires five queries at once, all five get 401 on an
 * expired token, and five independent refreshes would each rotate — the first four tokens
 * die immediately and the operator is logged out anyway, having burned five rotations.
 *
 * So the FIRST 401 starts the refresh and the rest await the same promise. The slot is
 * cleared in `finally`, so a later expiry starts a fresh single flight. */
let refreshInFlight: Promise<boolean> | null = null
/** True only during the SYNCHRONOUS prefix of `refreshSession`. See `refreshOnce`. */
let arrancandoRenovacion = false

function refreshOnce(): Promise<boolean> {
  const fn = config.refreshSession
  if (!fn) return Promise.resolve(false)
  // Re-entry from the synchronous prefix of the renewal in progress: it is not another request.
  if (arrancandoRenovacion) return Promise.resolve(false)
  if (!refreshInFlight) {
    // ⛔ THE SYNCHRONOUS WINDOW, AND THE TWO OBVIOUS WAYS OF CLOSING IT ARE WORSE THAN THIS ONE.
    //
    //    `refreshInFlight = fn()` evaluates the right side first: during the whole SYNCHRONOUS prefix of
    //    `fn()` the variable is still `null`, so a re-entry from inside believes there is
    //    no flight and starts another one. The three forms measured against an effective re-entry:
    //
    //      as is ................. 50 renewals, 49 sends   (recursion)
    //      Promise.resolve().then  pending forever         (circular wait)
    //      phase flag ............ 1 renewal, 1 send       ← this one
    //
    //    Deferring with a `then` installs the guard too early: the re-entry receives the flight it
    //    itself is part of and waits on itself. It trades a recursion that blows up and
    //    shows itself for a silent deadlock. The flag distinguishes what has to be distinguished —a
    //    re-entry from the synchronous prefix is NOT another concurrent request— and answers «there is no
    //    renewal» instead of chaining it. JavaScript does not interleave that prefix, so the
    //    flag cannot confuse a third party.
    //
    //    It does not replace the route guard: a re-entry AFTER an `await` inside `fn`
    //    would still see the installed flight. `esLaRutaDeRenovacion` closes that.
    arrancandoRenovacion = true
    try {
      refreshInFlight = fn()
        .catch(() => false)
        .finally(() => {
          refreshInFlight = null
        })
    } finally {
      arrancandoRenovacion = false
    }
  }
  return refreshInFlight
}

/** Exposed for tests only: drop any in-flight refresh so cases do not leak into each other. */
export function __resetRefreshState(): void {
  refreshInFlight = null
  arrancandoRenovacion = false
}

/** Wire the client to the real session/tenant/router. Called once at bootstrap;
 * tests call it with mocks. Partial — only override what you need. */
export function configureApiClient(c: Partial<ClientConfig>): void {
  config = { ...config, ...c }
}

/** Renew before raw/scoped requests; callers own scope and response effects. */
export async function ensureFreshSession(): Promise<void> {
  if (caducaPronto()) await refreshOnce()
}

/** Trigger the configured 401 hook from a RAW-fetch path that bypasses `apiFetch`
 * (a streaming download the JSON client cannot consume — e.g. the audit ledger
 * export). Lets session expiry mid-download behave like every other authenticated
 * call (clear the session, route to login) instead of a generic failure. */
export function notifyUnauthorized(): void {
  config.onUnauthorized()
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'
  /** How many times this request was already sent again after a 429 rate_limited
   * (apiFetchRaw sets it on its own replays; callers leave it out). */
  rateLimitReplays?: number
  /** The engine applies this request once however often it arrives (a terminal input with
   * its stream and number, an approval decision, an operation with its id): it is sent again
   * after a transport failure or a 502, 503 or 504 too, as after a 429 rate_limited, except
   * a 502 the engine answered in its own envelope. */
  idempotent?: boolean
  /** JSON request body (serialized automatically). */
  body?: unknown
  /** Verbatim request body (NOT JSON-serialized) for endpoints that take raw bytes —
   * e.g. the workspace file write `PUT .../files/raw`. Mutually exclusive with `body`;
   * pair with `contentType`. */
  rawBody?: BodyInit
  /** Content-Type for a `rawBody` request (default application/octet-stream). */
  contentType?: string
  signal?: AbortSignal
  /** The browser cache mode of the request (default: the browser's). A probe that must reach the
   * server, never a stored answer, passes 'no-store'. */
  cache?: RequestCache
  /** Authenticated observation with no global session effects: never renew before
   * dispatch, refresh/replay a 401, or call onUnauthorized. Headers and API errors
   * remain normal. Its signal is checked across response/body awaits as well as
   * passed to fetch. Omit for every existing consumer's unchanged behavior. */
  sessionEffects?: 'none'
  /**
   * A credential the person exchanged for an agent (RFC 8693, POST /v1/auth/token-exchange),
   * sent with this one request instead of the session's. The request has no session effects
   * (as `sessionEffects: 'none'`: a refusal of the agent's credential renews, replays and
   * signs out nothing of the person's), carries no CSRF token of the session and follows no
   * redirect. The tenant is pinned, a write is stamped and the dispatch guard runs as for any
   * request. Ignored by an anonymous request, which sends no credential.
   */
  delegatedBearer?: string
  /** Anonymous requests (login, setup, server-info, health) attach no
   * Authorization / tenant headers and never trigger the 401 hook. */
  anonymous?: boolean
  /** Explicit tenant override for this request (defaults to the active tenant). */
  tenant?: string | null
  /**
   * The session's tenant this write was asked in (`askedIn` in lib/auth/asked-in.ts). Without it
   * a write is stamped with the tenant of the mutation running it, or the session's tenant when
   * it enters the client; either way it is refused before any fetch once the session has left
   * that tenant (lib/api/tenant-stamp.ts).
   */
  askedIn?: string | null
  /**
   * This write acts in a tenant other than the session's on purpose (the person's saved choice of
   * organization, kept in one fixed row of theirs). Recorded by the tenant census. It still goes
   * only to the tenant it names, and only while the session stays where it was.
   */
  crossTenant?: true
  /** Query params; undefined values are omitted. */
  query?: Record<string, string | number | boolean | string[] | undefined>
  /**
   * Extra REQUEST headers. Added for the work kernel, whose contract is carried
   * in headers rather than in the body: `Idempotency-Key` (mandatory on every apply)
   * and `If-Match: "vN"` (mandatory on every apply but create). Neither can be
   * expressed as a query param or a field, so without this the console could not
   * speak the protocol at all — and a feature-local `fetch` would have had to
   * re-implement bearer injection, the tenant header and the 401 hook.
   *
   * Applied BEFORE the Authorization/tenant headers, so a caller cannot override
   * them: whose token this is stays a decision of this module.
   */
  headers?: Record<string, string>
  /**
   * DISPATCH GUARD — opt-in, per request (ROOT-DECISION 2026-09-06 for the K3 console,
   * PLAN §2 «transport precondition»). Called SYNCHRONOUSLY immediately before
   * EVERY fetch this request makes — the first send, after the preventive refresh
   * above has been awaited, and the single 401 replay, after its own refresh — with
   * the headers already composed. It is the last word before bytes leave.
   *
   * Why a guard here and not only at the caller: between a caller's decision to send
   * and the actual `fetch` this client may `await refreshOnce()`, and the replay
   * happens after `await fetch`, `await res.text()` and another refresh. A mutation
   * queued by React Query is resumed on its own schedule too. In every one of those
   * gaps the session, tenant or workspace stores may have moved, and the request
   * would leave with the CURRENT token for an intention confirmed under the previous
   * authority. Only a check at this point sees every gap (measured: independent
   * review of d8c5ad3e9e, one POST with the rotated credential before React's
   * cleanup aborted the signal).
   *
   * The guard THROWS to refuse. The throw propagates unchanged — never wrapped in
   * NetworkError or ApiError — and no request is made. It receives nothing and must
   * read nothing from this client: it compares the caller's captured context with the
   * caller's own live stores. Requests without a guard behave exactly as before.
   */
  dispatchGuard?: () => void
}

/**
 * The request scope captured by a production query or mutation when that operation
 * is created. Unlike the optional fallback in RequestOptions, this shape makes the
 * caller name the tenant explicitly while still flowing through the same client seam.
 */
export type TenantRequestOptions = {
  tenant: Exclude<RequestOptions['tenant'], undefined>
}

/**
 * Options for a TENANT-BOUND LIST READ: `TenantRequestOptions` WIDENED,
 * never relaxed.
 *
 * ⛔ WHY IT IS A WHITELIST (`Pick`) AND NOT AN `Omit`. The obvious widening
 *    —`Omit<RequestOptions,'tenant'> & TenantRequestOptions`— compiles this:
 *
 *        listModelGroups({ tenant: 'acme', anonymous: true })
 *
 *    and `anonymous` does `headers.delete('X-Olivares-Tenant')` twelve lines further down
 *    (client.ts, `if (opts.anonymous)` block). That is: a type whose purpose is to make the
 *    tenant REQUIRED would allow UNTYING it in the same literal. I wrote it that way
 *    first, passed my three tests —tenant+ceiling, tenant only, ceiling without tenant— and
 *    it was unsafe anyway: I probed the directions that occurred to me, not the one that mattered.
 *
 *    With `Pick` only what a read needs gets in: the ceiling (`query`) and cancellation
 *    (`signal`). `anonymous`, `headers`, `body` and `method` stay out of the type.
 *
 * ⛔ AND THAT IS AS FAR AS THE TYPE GOES, WHICH IS LESS THAN THIS LINE USED TO SAY. It used to say that
 *    those four «stay out by construction», and that claims more than a type can deliver:
 *    the excess-property check ONLY looks at fresh literals. A wide-typed variable, an `as` or a
 *    `...spread` slips them through without noise and it compiles:
 *
 *        const ancho = { tenant: 't1', anonymous: true } as RequestOptions & { tenant: string }
 *        modelsApi.models(ancho)   // compiles
 *
 *    What really closes that path is NOT the type: it is that the API layer **rebuilds** the
 *    object it hands to the client —`{ tenant, signal, query: { ...query, limit: TECHO } }`— instead
 *    of spreading the received one, so the extra keys are lost at RUNTIME. The type
 *    documents the intent and catches the slip; the rebuild is the boundary. The adversarial
 *    cross-check `sol max` on `e03317146` showed it, and it is proven live by
 *    `models/tenant-list-options.test.ts` («una variable ANCHA con `anonymous`…»).
 */
export type TenantListOptions = TenantRequestOptions &
  Pick<RequestOptions, 'query' | 'signal'>

function buildUrl(path: string, query?: RequestOptions['query']): string {
  if (!query) return path
  const params = new URLSearchParams()
  for (const [k, v] of Object.entries(query)) {
    if (v === undefined) continue
    // An array is a REPEATED parameter, one occurrence per entry — not one
    // occurrence holding a comma-joined string. `String(['a','b'])` is `"a,b"`, which
    // an engine reading a repeatable filter takes as a single value `a,b` and matches
    // nothing: wrong, silently, and only for the second entry onwards. Arrays could
    // not reach here before (the type above did not admit them), so widening it is
    // additive by construction — no existing call can change shape.
    if (Array.isArray(v)) {
      for (const entry of v) params.append(k, entry)
      continue
    }
    params.set(k, String(v))
  }
  const qs = params.toString()
  return qs ? `${path}?${qs}` : path
}

/**
 * apiFetch performs one typed request. On a non-2xx response it throws an
 * ApiError built from the engine's error envelope; on a transport failure it
 * throws a NetworkError. A 204/empty body resolves to undefined.
 */
export async function apiFetch<T>(
  path: string,
  opts: RequestOptions = {},
): Promise<T> {
  const { data } = await apiFetchWithMeta<T>(path, opts)
  return data
}

/** apiFetchWithMeta is the same authenticated JSON client as apiFetch, but preserves
 * the HTTP status for endpoints whose success body is intentionally polymorphic
 * (for example 200 = applied now, 202 = queued for dual-control approval).
 *
 * It also returns the RESPONSE headers, because for some endpoints the header IS the
 * answer and the body cannot carry it. Two from the work kernel:
 * `Idempotency-Replayed: true` means "this was already applied" — the persisted body
 * is byte-identical to the original apply, deliberately (CommandResult.Replayed is
 * `json:"-"`), so a console reading only the body reports a replay as a fresh success;
 * and `ETag: "vN"` is the concurrency token the next apply must echo in `If-Match`. */
export async function apiFetchWithMeta<T>(
  path: string,
  opts: RequestOptions = {},
): Promise<{ status: number; data: T; headers: Headers }> {
  const isolated = isolatedRequest(opts)
  const epoch = opts.anonymous ? undefined : config.getPrincipalEpoch?.()
  const res = await apiFetchRaw(path, opts)

  // Parse the body once (JSON when present); tolerate empty/non-JSON bodies.
  let parsed: unknown = undefined
  if (res.status !== 204) {
    const text = await res.text()
    if (isolated) opts.signal?.throwIfAborted()
    if (text) {
      try {
        parsed = JSON.parse(text)
      } catch {
        parsed = undefined
      }
    }
  }

  // The body is read after another await: the principal may have changed during it.
  principalStill(epoch)
  assertListEnvelope(path, res.status, parsed)
  return { status: res.status, data: parsed as T, headers: res.headers }
}

/** A request with no session effects: it asked for none, or it carries an agent's credential. */
function isolatedRequest(opts: RequestOptions): boolean {
  return opts.sessionEffects === 'none' || opts.delegatedBearer !== undefined
}

/** The stamp of each tenant-scoped write, kept for the replay of the same request. */
const writeStamps = new WeakMap<RequestOptions, WriteStamp>()

/** A write that acts in a tenant: authenticated, not a read, and not the session's own routes
 * (sign-in, renewal, sign-out), which hold no tenant data. An isolated write (`sessionEffects:
 * 'none'`) is one too: its own guards do not stand in for the client's. */
function isTenantScopedWrite(path: string, opts: RequestOptions): boolean {
  return (
    !opts.anonymous &&
    (opts.method ?? 'GET') !== 'GET' &&
    !path.startsWith('/v1/auth/')
  )
}

/** apiFetchRaw is the request every console call makes, and the one a download uses
 * directly: tenant pinned on entry, session renewed before it expires, a recoverable 401
 * replayed once, a dead session signed out, a non-2xx mapped to ApiError from the error
 * envelope, a transport failure mapped to NetworkError. It resolves with the 2xx Response
 * UNREAD, so a CSV, NDJSON, PDF or archive keeps the engine's exact bytes and the caller
 * reads the headers it needs (Content-Disposition, X-Olivares-Truncated). The caller sets
 * Accept through opts.headers. */
export async function apiFetchRaw(
  path: string,
  opts: RequestOptions = {},
  reintentoTrasRefresco = false,
  epoch: number | undefined = opts.anonymous
    ? undefined
    : config.getPrincipalEpoch?.(),
): Promise<Response> {
  const isolated = isolatedRequest(opts)
  if (isolated) opts.signal?.throwIfAborted()
  // ⛔ THE TENANT IS PINNED ON ENTRY, BEFORE ANY `await`.
  //
  //    Until now it was read below, next to the token, and that is LATE. A single logical request has
  //    TWO points where headers are composed, and both can fall after a suspension:
  //    the first send, if there was a preventive `await refreshOnce()` before it; and the replay's send
  //    after a 401, which happens after `await fetch`, `await res.text()` and another refresh. (They
  //    are not «two waits» between entering and sending: before the FIRST send there is only one.) If the
  //    operator switches tenant in either of the two gaps, the request goes out with the
  //    NEW tenant's header.
  //
  //    On a READ that dirties the cache (the key was computed with the old one). On a WRITE it is
  //    worse and irreversible: **a delete requested in A is applied in B**. The tenant selector
  //    stays enabled while a mutation is in flight, and NOTHING DOWNSTREAM STOPS IT.
  //
  //    ⛔ That last sentence used to read «…and `cancelQueries` does not reach mutations —it only
  //    walks the `QueryCache`—». That is true of the react-query API and FALSE as a description of
  //    this console: it reads as if in-flight QUERIES do get canceled. They are not canceled,
  //    because that function is not invoked anywhere. Measured on 2026-08-23, before writing
  //    this: ONE single occurrence in all of `web/src`, and it was the old sentence here. Zero calls.
  //    (What you find today in this file is this note talking about a function nobody
  //    calls. Positive control that the console does use the `queryClient`: `invalidateQueries`
  //    has 138 invocations.)
  //
  //    A comment that describes a nonexistent defense is an unwitnessed claim, and this one
  //    led people to conclude that half a safety net was in place downstream. It is not: pinning on entry is
  //    ALL of the defense, and that is why it matters that it be correct.
  //
  //    Pinning on entry is what the act already meant: if the operator asked for something WHILE in A,
  //    the request says A even if it takes a while to go out. An explicit `opts.tenant` rules over this, and
  //    `null` is a valid choice (send no header), which is why it is compared with `undefined`.
  //    (The `opts.anonymous` in the condition is a SHORTCUT, not the security property: an
  //    anonymous request sets no tenant header because the whole block below is
  //    behind `if (!opts.anonymous)`. Measured with a mutant that removes the shortcut: inert AS
  //    FAR AS THE HEADER GOES and with the production getter, which is a side-effect-free Zustand
  //    read. It is not total equivalence: without the shortcut `getTenant()` would be called where before
  //    it was not. It stays because it saves copying the object, not because it protects anything.)
  // The tenant the caller named, before the session's is pinned in its place.
  const named = opts.askedIn !== undefined ? opts.askedIn : opts.tenant
  const opciones: RequestOptions =
    opts.anonymous || opts.tenant !== undefined
      ? opts
      : { ...opts, tenant: config.getTenant() }
  opts = opciones
  // A tenant-scoped write is stamped with the tenant it was asked in, here, on entry: the one it
  // names, else the running mutation's, else the session's (the replay after a 401 keeps the
  // stamp of its first entry). Below, right before each fetch, it is refused unless the tenant it
  // is sent to, its stamp and the session's tenant are one (tenant-stamp.ts). Refused here
  // already when it names none while a mutation asked in another tenant is still running.
  let stamp: WriteStamp | undefined
  if (isTenantScopedWrite(path, opts)) {
    stamp = writeStamps.get(opts) ?? stampOfWrite(named, config.getTenant())
    writeStamps.set(opts, stamp)
  }
  const headers = new Headers({ Accept: 'application/json' })
  // Caller headers first: the auth/tenant block below overwrites them, so a feature
  // cannot forge an Authorization or X-Olivares-Tenant through this seam.
  for (const [k, v] of Object.entries(opts.headers ?? {})) headers.set(k, v)
  // ⛔ …EXCEPT ON ANONYMOUS ONES, where that block DOES NOT RUN and the promise above was false.
  //    An anonymous request that carried `Authorization` or `X-Olivares-Tenant` in `opts.headers`
  //    sent them as is. I found no caller that does this; the guard exists so that the
  //    sentence above is true by construction and not because nobody has tried yet.
  if (opts.anonymous) {
    headers.delete('Authorization')
    headers.delete('X-CSRF-Token')
    headers.delete('X-Olivares-Tenant')
  }
  if (opts.rawBody !== undefined && !(opts.rawBody instanceof FormData))
    headers.set('Content-Type', opts.contentType ?? 'application/octet-stream')
  else if (opts.rawBody === undefined && opts.body !== undefined)
    headers.set('Content-Type', 'application/json')

  // ⛔ RENEW BEFORE, NOT AFTER. An expired token cannot be refreshed —the authenticator and
  //    `RefreshSession` itself reject it—, so the renewal has to happen
  //    while the credential is still ALIVE. It is checked on every authenticated request: the
  //    operator who is working generates traffic, and that traffic is the clock. It shares the
  //    single flight with the 401 path, so five requests at once renew once.
  if (
    !opts.anonymous &&
    !isolated &&
    !reintentoTrasRefresco &&
    !esLaRutaDeRenovacion(path) &&
    caducaPronto()
  ) {
    await refreshOnce()
  }

  if (!opts.anonymous) {
    const delegated = opts.delegatedBearer !== undefined
    // An empty agent credential would leave the request to the person's cookie: never sent.
    if (delegated && !opts.delegatedBearer)
      throw new InvariantError('delegated_bearer_empty')
    const token = delegated ? opts.delegatedBearer : config.getToken()
    headers.delete('Authorization')
    if (token) headers.set('Authorization', `Bearer ${token}`)
    headers.delete('X-CSRF-Token')
    // The session's CSRF token answers for the session's cookie, never for an agent's credential.
    const csrf = delegated ? undefined : config.getCSRFToken?.()
    if (csrf) headers.set('X-CSRF-Token', csrf)
    const tenant = opts.tenant !== undefined ? opts.tenant : config.getTenant()
    if (tenant) headers.set('X-Olivares-Tenant', tenant)
  }

  // A late migration Set-Cookie cannot be undone by a JavaScript generation
  // check. Finish recovery before requesting the next browser sign-in cookie.
  if (opts.anonymous && headers.get('X-Olivares-Session') === 'cookie')
    await config.beforeBrowserSignIn?.()

  // ⛔ THE DISPATCH GUARD RUNS HERE AND NOWHERE EARLIER: after every await above (the
  //    preventive refresh) and after the headers are composed, immediately before the
  //    fetch. The 401 replay re-enters this function with the same `opts`, so it runs
  //    again before that fetch too. Outside the try: its throw is the caller's typed
  //    refusal, not a transport failure, and must not become a NetworkError.
  opts.dispatchGuard?.()
  if (stamp)
    assertStamp(stamp, opts.tenant, config.getTenant(), opts.crossTenant)
  // A request made for a principal who is gone by now (the preventive refresh above found the
  // session dead, or someone else signed in meanwhile) is not sent under whoever is current.
  principalStill(epoch)

  let res: Response
  try {
    res = await fetch(buildUrl(path, opts.query), {
      method: opts.method ?? 'GET',
      headers,
      body:
        opts.rawBody !== undefined
          ? opts.rawBody
          : opts.body !== undefined
            ? JSON.stringify(opts.body)
            : undefined,
      signal: opts.signal,
      cache: opts.cache,
      // An agent's credential goes to this route of this origin and nowhere a redirect points.
      ...(opts.delegatedBearer !== undefined && !opts.anonymous
        ? { redirect: 'error' as const }
        : {}),
      // Browser session cookies never leave the embedded console origin.
      credentials: 'same-origin',
    })
  } catch (cause) {
    if (isolated) opts.signal?.throwIfAborted()
    if (cause instanceof DOMException && cause.name === 'AbortError')
      throw cause
    if (opts.idempotent && resendable(opts)) {
      const replays = opts.rateLimitReplays ?? 0
      await waitFor(rateLimitWait(undefined, replays), opts.signal)
      return apiFetchRaw(
        path,
        { ...opts, rateLimitReplays: replays + 1 },
        reintentoTrasRefresco,
        epoch,
      )
    }
    throw new NetworkError('The server is unreachable.', cause)
  }

  // A transport can settle just as its owner retires. Fetch cancellation alone
  // cannot police a response already received, or the later body-reading await.
  if (isolated) opts.signal?.throwIfAborted()
  // While this tab asks the engine whose session the cookie holds, the answer waits (a check
  // that starts meanwhile too): the epoch then says whether the cookie had changed hands.
  let settling = epoch === undefined ? null : config.getPrincipalSettling?.()
  while (settling) {
    await settling
    settling = config.getPrincipalSettling?.()
  }
  // The answer of a principal who is gone is dropped here, before the 401 branch too: a late
  // 401 for the previous person must not sign out the next one.
  principalStill(epoch)
  if (res.ok) return res
  const requestId = res.headers.get('X-Request-ID') ?? undefined

  // The error body is the engine's envelope when it is JSON; tolerate anything else.
  let parsed: unknown = undefined
  const text = await res.text()
  if (isolated) opts.signal?.throwIfAborted()
  if (text) {
    try {
      parsed = JSON.parse(text)
    } catch {
      parsed = undefined
    }
  }

  const { code, message, details } = parseErrorEnvelope(
    parsed,
    res.statusText || 'Request failed',
  )
  const retryAfter = res.headers.get('Retry-After')?.trim() || undefined
  const err = new ApiError(
    res.status,
    code,
    message,
    requestId,
    details,
    parsed,
    retryAfter,
  )
  // An authenticated 401 means the session expired or was revoked → let the
  // app clear it and route to login. Anonymous 401s (e.g. bad login) surface
  // to the caller for inline handling.
  // EXPIRED is recoverable and REVOKED is not, so the credential is rotated once and
  // the request replayed; only if that fails does the app clear the session and route
  // to login. Anonymous 401s (e.g. bad login) still surface for inline handling.
  // The engine's limiter answers before any handler runs: a request it refused with
  // rate_limited was not applied, so it is sent again after Retry-After (at least a short,
  // growing backoff) instead of a person's keystroke, input or decision being lost. A request
  // the limiter still refuses after the replays reaches the caller.
  // A 502 in the engine's own envelope is the engine's answer that a program behind it (a
  // tool refusing to start a session) refused: the same request is refused again, and each
  // replay of a session start started the tool once more. A 502 without it (a proxy in
  // front of the engine) is still replayed.
  const engineRefused = err.status === 502 && engineEnvelope(parsed)
  if (
    ((err.status === 429 && err.code === 'rate_limited') ||
      (opts.idempotent &&
        ((err.status === 502 && !engineRefused) ||
          err.status === 503 ||
          err.status === 504))) &&
    resendable(opts)
  ) {
    const replays = opts.rateLimitReplays ?? 0
    await waitFor(rateLimitWait(retryAfter, replays), opts.signal)
    return apiFetchRaw(
      path,
      { ...opts, rateLimitReplays: replays + 1 },
      reintentoTrasRefresco,
      epoch,
    )
  }
  if (err.isUnauthenticated && !opts.anonymous && !isolated) {
    if (
      puedeReintentar(path, opts, reintentoTrasRefresco) &&
      (await refreshOnce())
    )
      // `opts` already carries the tenant pinned on entry: the replay does not read it again.
      return apiFetchRaw(path, opts, true, epoch)
    // The epoch was checked before `res.text()` and the refresh; both await. A 401 of a
    // principal who is gone by now ends nobody: when another person signed in meanwhile it
    // would sign them out, and when the refresh's own 401 already ended this
    // session there is nothing left to end. The caller still gets the 401.
    if (epoch === undefined || config.getPrincipalEpoch?.() === epoch)
      config.onUnauthorized()
  }
  throw err
}

/** puedeReintentar decides whether ONE replay after a credential rotation is safe.
 *
 * Three refusals, and each is a way the retry would be worse than the 401 it fixes:
 *
 *  · ALREADY REPLAYED — one retry, never a loop. A REVOKED credential answers 401 again,
 *    and a client that kept refreshing would hammer the rotation endpoint instead of
 *    sending the operator to /login.
 *  · THE REFRESH CALL ITSELF — refreshing in response to the refresh's own 401 is
 *    unbounded recursion, and that 401 is precisely the answer meaning "the session is
 *    genuinely over".
 *  · A BODY THAT CANNOT BE SENT TWICE — `rawBody` may be a stream or another one-shot
 *    source, and `fetch` consumes it. Replaying with a drained body would turn a
 *    recoverable 401 into a corrupt request, so those keep the old behaviour. Strings and
 *    buffers are re-sendable and do replay; the JSON `body` is re-serialised each time, so
 *    it always is.
 */
function puedeReintentar(
  path: string,
  opts: RequestOptions,
  yaReintentado: boolean,
): boolean {
  if (yaReintentado) return false
  if (esLaRutaDeRenovacion(path)) return false
  return puedeReenviar(opts)
}

/** How many times a request the limiter refused is sent again before it reaches the caller,
 * and the longest single wait: together about a minute, so a person's write waits through a
 * busy moment and a request the limiter keeps refusing still ends. */
const RATE_LIMIT_REPLAYS = 8
const RATE_LIMIT_MAX_WAIT_MS = 10_000

/** rateLimitWait is the wait before replay n: the engine's Retry-After (delta-seconds), and
 * at least a backoff of 250 ms doubling per replay, never more than RATE_LIMIT_MAX_WAIT_MS. */
function rateLimitWait(retryAfter: string | undefined, replay: number): number {
  const told = Number(retryAfter)
  const backoff = 250 * 2 ** replay
  const wait =
    Number.isFinite(told) && told > 0 ? Math.max(told * 1000, backoff) : backoff
  return Math.min(wait, RATE_LIMIT_MAX_WAIT_MS)
}

/** waitFor resolves after ms, or rejects with the signal's reason once it aborts. */
function waitFor(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason)
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort)
      resolve()
    }, ms)
    const onAbort = () => {
      clearTimeout(timer)
      reject(signal?.reason)
    }
    signal?.addEventListener('abort', onAbort, { once: true })
  })
}

/** engineEnvelope says whether an error body is the engine's own envelope, an object whose
 * error names a code. */
function engineEnvelope(body: unknown): boolean {
  if (typeof body !== 'object' || body === null) return false
  const error = (body as { error?: unknown }).error
  return (
    typeof error === 'object' &&
    error !== null &&
    typeof (error as { code?: unknown }).code === 'string' &&
    (error as { code: string }).code !== ''
  )
}

/** resendable says whether the request may be sent once more: its body can be sent again
 * and it has replays left. */
function resendable(opts: RequestOptions): boolean {
  return (
    puedeReenviar(opts) && (opts.rateLimitReplays ?? 0) < RATE_LIMIT_REPLAYS
  )
}

/** puedeReenviar says whether the request's body can be sent a second time. */
function puedeReenviar(opts: RequestOptions): boolean {
  const raw = opts.rawBody
  if (raw === undefined) return true
  return (
    typeof raw === 'string' ||
    raw instanceof FormData ||
    raw instanceof ArrayBuffer ||
    ArrayBuffer.isView(raw) ||
    (typeof Blob !== 'undefined' && raw instanceof Blob)
  )
}

/**
 * assertListEnvelope rejects a 2xx whose list envelope carries an `items` that is
 * not an array.
 *
 * The engine cannot produce it any more — the envelope is a type whose MarshalJSON
 * renders an empty page as [] (core/api/listresponse.go), with a static invariant
 * and a clean-install sweep guarding the class. This is the belt to that pair of
 * braces, and it is deliberately NOT a `?? []` in the 47 files that consume
 * `ListResponse<T>`:
 *
 *   - Defending per call site would make every caller carry the cost of a broken
 *     contract, and `items` is typed `T[]` (non-nullable) precisely because the
 *     server promises an array. A promise each caller re-checks is not a contract.
 *   - Substituting [] would be WORSE than crashing here: this console renders
 *     evidence packages, legal holds and residency attestations. "No legal holds"
 *     and "the server did not answer properly" must never look the same.
 *
 * So it throws, once, where every response already passes: the view's AsyncSection
 * turns it into a retryable error card scoped to that section instead of the
 * whole-page "This view crashed" a `.map()` over null produced, and the thrown
 * ApiError names the endpoint and the violation for the operator's report.
 *
 * The check is a single property read on the top-level object — the shape every
 * list route returns — not a deep walk of every response.
 */
function assertListEnvelope(
  path: string,
  status: number,
  parsed: unknown,
): void {
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return
  if (!('items' in parsed)) return
  const items = (parsed as { items: unknown }).items
  // Widened from `items !== null`: null was the shape the engine could once produce,
  // but ANY non-array `items` breaks the same promise, and a caller writing
  // `data?.items ?? []` turns every one of them into "you have no rows". The residue
  // this layer cannot close is stated rather than papered over: a 2xx with NO `items`
  // key is indistinguishable here from a legitimate non-list endpoint, so it still
  // passes — closing that needs per-endpoint typing, not a shared guard.
  if (Array.isArray(items)) return
  const shape =
    items === null ? 'null' : Array.isArray(items) ? 'array' : typeof items
  throw new ApiError(
    status,
    'invalid_response',
    `The server returned an invalid list response for ${path}: "items" was ${shape}. ` +
      `An empty collection is [] — this response cannot be rendered, and showing it as ` +
      `empty would misreport the data.`,
    undefined,
    { path },
    parsed,
  )
}

/** Convenience verbs over apiFetch. */
export const http = {
  get: <T>(path: string, opts?: Omit<RequestOptions, 'method' | 'body'>) =>
    apiFetch<T>(path, { ...opts, method: 'GET' }),
  /** GET preserving status and response headers — for a read whose ETag the caller
   * must echo back on the next write (re-read after a 409).*/
  getWithMeta: <T>(
    path: string,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetchWithMeta<T>(path, { ...opts, method: 'GET' }),
  post: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetch<T>(path, { ...opts, method: 'POST', body }),
  postWithMeta: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetchWithMeta<T>(path, { ...opts, method: 'POST', body }),
  patch: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetch<T>(path, { ...opts, method: 'PATCH', body }),
  patchWithMeta: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetchWithMeta<T>(path, { ...opts, method: 'PATCH', body }),
  put: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetch<T>(path, { ...opts, method: 'PUT', body }),
  putWithMeta: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetchWithMeta<T>(path, { ...opts, method: 'PUT', body }),
  /** PUT with a verbatim (non-JSON) body — for raw-bytes endpoints like the
   * workspace file write. */
  putRaw: <T>(
    path: string,
    rawBody: BodyInit,
    opts?: Omit<RequestOptions, 'method' | 'body' | 'rawBody'>,
  ) => apiFetch<T>(path, { ...opts, method: 'PUT', rawBody }),
  delete: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetch<T>(path, { ...opts, method: 'DELETE', body }),
  deleteWithMeta: <T>(
    path: string,
    body?: unknown,
    opts?: Omit<RequestOptions, 'method' | 'body'>,
  ) => apiFetchWithMeta<T>(path, { ...opts, method: 'DELETE', body }),
}
