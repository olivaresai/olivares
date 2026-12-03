// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// core list ceilings, measured in the client's actual URL.
//
// A transport test proves what a source scan cannot. `scripts/check-list-truncation-witness.sh`
// checks for `limit` near a call and declares itself a textual inventory. A comment, dead
// branch, or unserialized object can satisfy it. Only the outgoing query string proves
// the ceiling reaches the engine.
//
// Property order matters: `{ limit: X, ...params }` and `{ ...params, limit: X }` look similar
// but behave differently. The latter silently overrides the view's requested limit.
// Neither lint nor the truncation scan detects this because both contain `limit`.
// The order test therefore ensures the caller's value wins.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import {
  agentsApi,
  auditApi,
  iamApi,
  systemApi,
  AUDIT_PAGE_MAX,
  LIST_CEILING,
} from './endpoints'

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

/** Intercepts `fetch` and returns the mock, to read the request the client built. */
function stubFetch() {
  const mock = vi.fn(() =>
    Promise.resolve(jsonResponse({ items: [], has_more: false })),
  )
  vi.stubGlobal('fetch', mock)
  return mock
}

/** The request that went out: ROUTE and query.
 *
 *  ⛔ THE ROUTE TOO, and it was missing. The first version returned only `searchParams`, so
 *     pointing `listUsers` at a wrong route with the same query left the cells GREEN
 *     while their names claimed `/v1/users`. The adversarial cross-check `sol max` of
 *     2026-08-27 named it (finding F): a test that claims in its name what it does not look at in its body. */
function peticion(mock: ReturnType<typeof stubFetch>, call = 0) {
  const [url] = mock.mock.calls[call] as unknown as [string]
  const parsed = new URL(String(url), 'https://console.invalid')
  return { ruta: parsed.pathname, query: parsed.searchParams }
}

beforeEach(() => {
  vi.unstubAllGlobals()
  useSessionStore.setState({ csrfToken: 'tok' } as never)
  useTenantStore.setState({ activeTenant: 'acme' } as never)
})

describe('the core list ceiling reaches the URL', () => {
  it('GET /v1/users requests the explicit ceiling, and at THAT route', async () => {
    const mock = stubFetch()
    await iamApi.listUsers()
    const { ruta, query } = peticion(mock)
    // The engine READS it: `parseListQuery` (core/api/handlers_core.go:782-793), consumed by
    // `handleListUsers` (:233-254), which also publishes the truncation field.
    expect(ruta).toBe('/v1/users')
    expect(query.get('limit')).toBe(String(LIST_CEILING))
  })

  it('GET /v1/agents requests the explicit ceiling, and at THAT route', async () => {
    const mock = stubFetch()
    await agentsApi.list()
    const { ruta, query } = peticion(mock)
    // `parseFilteredListQuery` (:797-830) extends `parseListQuery`: same case.
    expect(ruta).toBe('/v1/agents')
    expect(query.get('limit')).toBe(String(LIST_CEILING))
  })

  it('THE CALLER WINS · users', async () => {
    const mock = stubFetch()
    await iamApi.listUsers({ limit: 25 })
    expect(peticion(mock).query.get('limit')).toBe('25')
  })

  it('THE CALLER WINS · agents', async () => {
    // ⛔ SEPARATE CELL ON PURPOSE. With the order tested ONLY on users, inverting just
    //    this call left the whole battery green, because agents was never invoked with its own
    //    limit. The `sol max` cross-check measured it (finding F) as a live mutant.
    const mock = stubFetch()
    await agentsApi.list({ limit: 7 })
    expect(peticion(mock).query.get('limit')).toBe('7')
  })

  it('AN EXPLICIT `limit: undefined` does NOT erase the ceiling · users', async () => {
    // ⛔ THE ESCAPE THAT THE ORDER DID NOT CLOSE (cross-check finding C). `ListParams.limit` is
    //    optional, so `{ limit: undefined }` is a legal call — and with
    //    `{ limit: X, ...params }` the spread erased the ceiling, the client omitted the `undefined`
    //    and the engine went back to its default of ONE HUNDRED. The ceiling vanished in the form that most
    //    resembles «I don't care about the limit». It is resolved with `??`, not with the order.
    const mock = stubFetch()
    await iamApi.listUsers({ limit: undefined })
    expect(peticion(mock).query.get('limit')).toBe(String(LIST_CEILING))
  })

  it('AN EXPLICIT `limit: undefined` does NOT erase the ceiling · agents', async () => {
    const mock = stubFetch()
    await agentsApi.list({ limit: undefined })
    expect(peticion(mock).query.get('limit')).toBe(String(LIST_CEILING))
  })

  it('and the caller cursor travels with the ceiling set', async () => {
    const mock = stubFetch()
    await iamApi.listUsers({ cursor: 'c-42' })
    const { query } = peticion(mock)
    expect(query.get('cursor')).toBe('c-42')
    // BOUND: the ceiling is still set when the caller does NOT bring its own. Without this half, the cell
    // would pass just the same with an object that had eaten the literal.
    expect(query.get('limit')).toBe(String(LIST_CEILING))
  })

  it('COUNTERFACTUAL · /v1/system/orgs does NOT request a ceiling, on purpose', async () => {
    const mock = stubFetch()
    await systemApi.listOrgs()
    const { ruta, query } = peticion(mock)
    // `handleListOrgs` (core/api/handlers_core.go:739-761) does not parse the query: it DRAINS. A
    // `?limit` here would be decorative. This cell is also the negative control for those
    // above: if it gave `1000` in all three, it would not be discriminating anything.
    expect(ruta).toBe('/v1/system/orgs')
    expect(query.get('limit')).toBeNull()
  })

  it('THE LEDGER · GET /v1/audit requests ITS ceiling, which is not the core one', async () => {
    // ⛔ THESE TWO WERE INVISIBLE. They write the alias `AuditListResponse`, and the shared
    //    layer's probe matched the literal generic wrapper: the census said THREE lists and there were
    //    FIVE. They were not exempt — they were not being looked at. The probe was fixed in the same batch.
    const mock = stubFetch()
    await auditApi.list()
    const { ruta, query } = peticion(mock)
    expect(ruta).toBe('/v1/audit')
    expect(query.get('limit')).toBe(String(AUDIT_PAGE_MAX))
  })

  it('THE LEDGER · GET /v1/audit/system, the same', async () => {
    const mock = stubFetch()
    await auditApi.systemList()
    const { ruta, query } = peticion(mock)
    expect(ruta).toBe('/v1/audit/system')
    expect(query.get('limit')).toBe(String(AUDIT_PAGE_MAX))
  })

  it('THE LEDGER · the caller wins, which is what makes the ceiling inert today', async () => {
    // The two real callers bring their own on purpose: `notification-bell` asks for 10 (preview)
    // and `audit-view` pages by 100 with «load more». If the ceiling overrode them, the bell would
    // fetch a thousand events and the view would lose its pagination.
    const mock = stubFetch()
    await auditApi.list({ from: 42, limit: 100 })
    const { query } = peticion(mock)
    expect(query.get('limit')).toBe('100')
    expect(query.get('from')).toBe('42')
  })

  it('THE LEDGER · and `limit: undefined` does not erase it either', async () => {
    const mock = stubFetch()
    await auditApi.list({ limit: undefined })
    expect(peticion(mock).query.get('limit')).toBe(String(AUDIT_PAGE_MAX))
  })

  it('THE LEDGER · its ceiling is ITS OWN: a different contract from the core one', () => {
    // ⛔ They match in number and NOT in rule: the generic store CLAMPS to its maximum, and the
    //    ledger FALLS BACK TO 100 if asked for more (`handlers_audit.go`, guard
    //    `limit <= 0 || limit > N`). Sharing a constant would mean that raising the core's would leave
    //    this one asking for the minimum just when it thinks it is asking for the maximum.
    //    What ties each number to ITS engine is a Go test that reads this constant:
    //    `core/api/audit_page_parity_test.go` and
    //    `core/internal/store/sqlstore/core_list_page_parity_test.go`. Both with a proven mutant.
    expect(Number.isInteger(AUDIT_PAGE_MAX)).toBe(true)
    expect(AUDIT_PAGE_MAX).toBeGreaterThan(0)
  })

  it('the ceiling is NOT tied here to the engine maximum: that lives on the Go side', () => {
    // ⛔ THERE USED TO BE AN `expect(LIST_CEILING).toBe(1000)` that claimed to tie the number to the
    //    REAL maximum of the store... by comparing it with ANOTHER TYPESCRIPT LITERAL. It tied nothing:
    //    mutating `maxLimit` from 1000 to 500 left this whole battery green. It is the defect that
    //    `core/internal/store/sqlstore/evidence_page_parity_test.go` already documents for
    //    `EVIDENCE_PAGE`, repeated here under another name and caught by the `sol max` cross-check.
    //
    //    The REAL parity lives where the value is born and is checked in the other direction:
    //    `core/internal/store/sqlstore/core_list_page_parity_test.go` READS this constant from
    //    Go and fails if it drifts from `generic.go:maxLimit` (proven mutant: 1000 -> 500 kills it).
    //
    //    What CAN be asserted from here, and it is the only thing: that the constant exists, is a
    //    positive integer and is the one that travels in the URL — the cells above pin that.
    expect(Number.isInteger(LIST_CEILING)).toBe(true)
    expect(LIST_CEILING).toBeGreaterThan(0)
  })
})
