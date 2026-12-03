// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// ⛔ THE ENGINE'S CODE IS KEPT, AND THIS IS THE INVARIANT THAT PINS IT.
//
// `fetchSupportBundle` cannot use the shared JSON client because the good response is
// BINARY. That is where the defect came from: when re-implementing the reading of the error envelope,
// `code: 'support_bundle_failed'` was set for ANY failure and only the message was read.
//
// Consequence, and it is not theoretical: the handler answers 403 with `step_up_required`
// (`core/api/handlers_support_bundle.go:28-37`, with a wire test in
// `core/api/handlers_console_wave2_test.go:160-168`), but `ApiError.isStepUpRequired` compares the
// **CODE** (`lib/api/errors.ts:71-79`). With the code flattened that predicate was **false by
// construction**: the console could not tell a pending ceremony from a role refusal
// on this route, whatever the screen did.
//
// That is why the cell lives here and not on the screen: fixing `system-health-tab` without this would have
// been rendering an unreachable branch — which is exactly what I did, and what the Codex
// `sol max` cross-check demonstrated.
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '@/lib/api/errors'

vi.mock('@/stores/session', () => ({
  useSessionStore: { getState: () => ({ token: 't' }) },
}))
vi.mock('@/stores/tenant', () => ({
  useTenantStore: { getState: () => ({ activeTenant: 'acme' }) },
}))

import { fetchSupportBundle } from '@/lib/api/download'

const respuesta = (status: number, cuerpo: string, tipo = 'application/json') =>
  new Response(cuerpo, {
    status,
    headers: { 'Content-Type': tipo, 'X-Request-ID': 'req-1' },
  })

const conFetch = (r: Response) => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => r),
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('fetchSupportBundle keeps the engine code', () => {
  it('a 403 `step_up_required` arrives as a ceremony, not as a generic failure', async () => {
    conFetch(
      respuesta(
        403,
        JSON.stringify({
          error: { code: 'step_up_required', message: 'assurance too low' },
        }),
      ),
    )

    const err = await fetchSupportBundle().catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    const api = err as ApiError
    // ⛔ THE ASSERTION THAT WAS BROKEN: before this it was `support_bundle_failed` and therefore
    //    `isStepUpRequired` came out false with a 403 that WAS a ceremony.
    expect(api.code).toBe('step_up_required')
    expect(api.isStepUpRequired).toBe(true)
    expect(api.status).toBe(403)
    expect(api.message).toBe('assurance too low')
  })

  it('and a ROLE 403 is still a role: the code is NOT invented in the other direction', async () => {
    // ⛔ NEGATIVE CONTROL. Without it, «returns step_up_required» would also be satisfied by a
    //    fetcher that put that code on everything, which is the same defect with another literal.
    conFetch(
      respuesta(
        403,
        JSON.stringify({
          error: { code: 'forbidden', message: 'your role cannot do this' },
        }),
      ),
    )

    const api = (await fetchSupportBundle().catch(
      (e: unknown) => e,
    )) as ApiError
    expect(api.code).toBe('forbidden')
    expect(api.isStepUpRequired).toBe(false)
    expect(api.isForbidden).toBe(true)
  })

  it('un cuerpo que no es JSON no rompe: cae al texto del status', async () => {
    // The reason the parsing went in a `try`: a gateway may answer HTML.
    conFetch(respuesta(502, '<html>bad gateway</html>', 'text/html'))

    const api = (await fetchSupportBundle().catch(
      (e: unknown) => e,
    )) as ApiError
    expect(api).toBeInstanceOf(ApiError)
    expect(api.status).toBe(502)
    expect(api.message.length).toBeGreaterThan(0)
  })

  it('y el request-id del motor viaja con el error', async () => {
    // Without this, «keeps the code» could be satisfied by throwing away the rest of the context, and an
    // operator who calls support is left without the only reference that correlates their failure.
    conFetch(
      respuesta(
        403,
        JSON.stringify({ error: { code: 'step_up_required', message: 'x' } }),
      ),
    )
    const api = (await fetchSupportBundle().catch(
      (e: unknown) => e,
    )) as ApiError
    expect(api.requestId).toBe('req-1')
  })
})
