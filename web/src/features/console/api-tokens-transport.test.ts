// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ⛔ THE CEILING IS MEASURED IN THE URL, NOT IN THE CALL TO THE CLIENT. The view tests mock
// `consoleApi`, so they check what the screen ASKS of the client and not what the client SENDS.
// Here that matters twice over: `listTokens`' body discarded everything except `include_revoked`, so
// adding `limit?` to the TYPE would have left the ceiling in the signature never reaching the server
// — and no view witness would have noticed. A mutant that removed the forwarding of
// `limit` caught it and ESCAPED the view harness.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { consoleApi } from './api'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'

function jsonResponse(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

beforeEach(() => {
  vi.restoreAllMocks()
  useSessionStore.setState({ csrfToken: 'tok' } as never)
  useTenantStore.setState({ activeTenant: 'acme' } as never)
})

describe('consoleApi.listTokens — lo que sale por el cable', () => {
  it('the limit travels in the URL', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ items: [], has_more: false }))
    vi.stubGlobal('fetch', fetchMock)

    await consoleApi.listTokens({ limit: 1000 })

    const [url] = fetchMock.mock.calls[0]
    const query = new URL(url as string, 'https://x').searchParams
    expect(query.get('limit')).toBe('1000')
    // And without asking for revoked, that parameter is NOT sent: an empty filter is not invented.
    expect(query.has('include_revoked')).toBe(false)
  })

  it('el limit y include_revoked viajan JUNTOS', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ items: [], has_more: false }))
    vi.stubGlobal('fetch', fetchMock)

    await consoleApi.listTokens({ include_revoked: true, limit: 1000 })

    const query = new URL(fetchMock.mock.calls[0][0] as string, 'https://x')
      .searchParams
    expect(query.get('limit')).toBe('1000')
    expect(query.get('include_revoked')).toBe('true')
  })
})

/**
 * ⛔ A `limit: undefined` CANNOT ERASE THE CEILING. Cross-check (F-03) measured it: in nine
 *    routes the order was `{ limit: EVIDENCE_PAGE, ...params }`, and since eight signatures admit
 *    `limit?: number`, passing `undefined` OVERWROTE the 1000 and the client omitted the parameter afterwards
 *    — the request went out WITHOUT a ceiling. An explicit caller value must win; the ABSENCE of
 *    a value must not. It is tested over the wire, which is where the difference shows.
 */
/**
 * ⛔ AND THE SUBJECT IS `listWorkspaces`, NOT `listTokens`. I discovered it by mutating: `listTokens` was already
 *    immune —it uses `...(params?.limit ? { limit: params.limit } : {})`, a CONDITIONAL spread that
 *    does not overwrite with `undefined`—, so a witness of its own passes without touching the defect and I would have
 *    taken it as covered. Right test, false conclusion. The nine rebuilt routes are
 *    the ones that did `{ limit: EVIDENCE_PAGE, ...params }` with an UNCONDITIONAL spread, and
 *    `listWorkspaces` is the one the cross-check itself probed (it got `limit=null`).
 */
describe('consoleApi.listWorkspaces — el techo sobrevive a un limit ausente', () => {
  it('limit: undefined NO borra el techo — viaja 1000', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ items: [], has_more: false }))
    vi.stubGlobal('fetch', fetchMock)

    await consoleApi.listWorkspaces({ limit: undefined })

    const [url] = fetchMock.mock.calls[0]
    const query = new URL(url as string, 'https://x').searchParams
    expect(query.get('limit')).toBe('1000')
  })

  it('y un valor MENOR explicito del llamante sigue ganando', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ items: [], has_more: false }))
    vi.stubGlobal('fetch', fetchMock)

    await consoleApi.listWorkspaces({ limit: 25 })

    const [url] = fetchMock.mock.calls[0]
    const query = new URL(url as string, 'https://x').searchParams
    expect(query.get('limit')).toBe('25')
  })
})

/** The `listTokens` one stays: it documents that its conditional spread was already correct. */
describe('consoleApi.listTokens — el techo sobrevive a un limit ausente', () => {
  it('limit: undefined NO borra el techo — viaja 1000', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ items: [], has_more: false }))
    vi.stubGlobal('fetch', fetchMock)

    await consoleApi.listTokens({ limit: undefined })

    const [url] = fetchMock.mock.calls[0]
    const query = new URL(url as string, 'https://x').searchParams
    expect(query.get('limit')).toBe('1000')
  })

  it('y un valor MENOR explicito del llamante sigue ganando', async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ items: [], has_more: false }))
    vi.stubGlobal('fetch', fetchMock)

    await consoleApi.listTokens({ limit: 25 })

    const [url] = fetchMock.mock.calls[0]
    const query = new URL(url as string, 'https://x').searchParams
    expect(query.get('limit')).toBe('25')
  })
})
