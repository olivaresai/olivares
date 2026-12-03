// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ⛔ THE TRANSPORT WITNESS, which the screen's battery CANNOT have: there the API module
//    is mocked entirely, so a mutant that receives the `limit` and does NOT put it in
//    the URL would escape — checking that the view called with `{limit:1000}` says nothing about
//    what goes over the wire. The cross-check asked for it, and in `security` that mutant existed and
//    escaped until this sibling file was written.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { killswitchApi } from './api'

function jsonOk() {
  return new Response('{"items":[],"has_more":false}', {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

beforeEach(() => {
  vi.restoreAllMocks()
  useSessionStore.setState({ csrfToken: 't' } as never)
  useTenantStore.setState({ activeTenant: 't1' } as never)
})

describe('the list parameters reach the URL, not only the signature', () => {
  it('las paradas mandan `limit`', async () => {
    const spy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(jsonOk())
    await killswitchApi.list({ limit: 1000 })
    const urls = spy.mock.calls.map((c) =>
      String(c[0] as Request | string | URL),
    )
    expect(urls.some((u) => /\/killswitch\?.*limit=1000/.test(u))).toBe(true)
  })
})
