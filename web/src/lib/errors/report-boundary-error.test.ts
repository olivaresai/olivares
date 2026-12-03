// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
//: the engine is told an error's name, message and the top of its stack, never a
// serialization of whatever was thrown.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { http } from '@/lib/api/client'
import { reportBoundaryError } from './report-boundary-error'

vi.mock('@/lib/api/client', () => ({
  http: { post: vi.fn().mockResolvedValue(undefined) },
}))

beforeEach(() => {
  vi.mocked(http.post).mockClear()
  vi.spyOn(console, 'error').mockImplementation(() => {})
})
afterEach(() => vi.restoreAllMocks())

const sent = () =>
  (vi.mocked(http.post).mock.calls[0]?.[1] as { error: string }).error

it('sends a thrown object by its type, never its contents', () => {
  reportBoundaryError('abcd1234', {
    token: 'sk-live-secret',
    draft: 'my password is hunter2',
  })
  expect(sent()).toBe('Thrown object')
  expect(sent()).not.toContain('sk-live-secret')
  expect(sent()).not.toContain('hunter2')
})

it('sends a thrown string by its type only', () => {
  reportBoundaryError('abcd1234', 'sk-live-secret')
  expect(sent()).toBe('Thrown string')
})

it('sends an error as its name, message and at most twelve stack frames', () => {
  const error = new TypeError('render boom')
  const frames = Array.from({ length: 40 }, (_, i) => `    at f${i} (a.js)`)
  error.stack = ['TypeError: render boom', ...frames].join('\n')
  Object.assign(error, { response: { body: 'sk-live-secret' } })
  reportBoundaryError('abcd1234', error)
  const lines = sent().split('\n')
  expect(lines[0]).toBe('TypeError: render boom')
  expect(lines).toHaveLength(13)
  expect(lines[12]).toBe('    at f11 (a.js)')
  expect(sent()).not.toContain('sk-live-secret')
})

it('caps what it sends', () => {
  reportBoundaryError('abcd1234', new Error('x'.repeat(10_000)))
  expect(sent().length).toBeLessThanOrEqual(2001)
})

it("sends the route's path, never the address's query or fragment", () => {
  window.history.replaceState(
    null,
    '',
    '/accept-invite?token=olvi_old_secret#token=olvi_sel_secret',
  )
  reportBoundaryError('abcd1234', new Error('boom'))
  const body = vi.mocked(http.post).mock.calls[0]?.[1] as Record<
    string,
    unknown
  >
  expect(body.route_path).toBe('/accept-invite')
  expect(JSON.stringify(body)).not.toContain('olvi_')
  window.history.replaceState(null, '', '/')
})
