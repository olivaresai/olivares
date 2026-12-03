// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchBytes } from './download'

// A download the engine serves (a report, a run's artifact) is read as its bytes and the
// content type the server declared, never parsed: nothing casts it to a type.
describe('fetchBytes', () => {
  afterEach(() => vi.unstubAllGlobals())

  it("answers the server's exact bytes and content type, asking for the media type given", async () => {
    const bytes = new Uint8Array([0x25, 0x50, 0x44, 0x46, 0x00, 0xff])
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(bytes, {
        status: 200,
        headers: { 'Content-Type': 'application/pdf' },
      }),
    )
    vi.stubGlobal('fetch', fetchMock)
    const { blob, contentType } = await fetchBytes(
      '/v1/m/reporting/schedules/s/runs/r',
      'application/pdf',
    )
    expect(contentType).toBe('application/pdf')
    expect(new Uint8Array(await blob.arrayBuffer())).toEqual(bytes)
    const [, init] = fetchMock.mock.calls[0]! as [string, RequestInit]
    expect(new Headers(init.headers).get('Accept')).toBe('application/pdf')
  })
})
