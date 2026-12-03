// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What a Business capability answers depends on the engine, and a spec that runs on every
// build asserts the answer of the build it meets instead of skipping the others: a Community
// build refuses with 501 business_required (the module mounts its refusal in place of each
// handler), a commercial build licensed for Business or above serves it, and a commercial build
// without that license refuses with 403 edition_required naming Olivares AI Business.
import {
  expect,
  type APIRequestContext,
  type APIResponse,
} from '@playwright/test'

export type BusinessPlacement = 'community' | 'licensed' | 'unlicensed'

export async function businessPlacement(
  request: APIRequestContext,
  headers?: Record<string, string>,
): Promise<BusinessPlacement> {
  const info = await request.get('/v1/server-info', { headers })
  expect(info.status()).toBe(200)
  const { edition, licensed_edition } = (await info.json()) as {
    edition?: string
    licensed_edition?: string
  }
  if (!edition || edition === 'community') return 'community'
  return licensed_edition === 'business' || licensed_edition === 'enterprise'
    ? 'licensed'
    : 'unlicensed'
}

/** The refusal a Business route gives below Business, or the success it gives at Business. */
export async function expectBusinessAnswer(
  response: APIResponse,
  placement: BusinessPlacement,
  served = 200,
): Promise<void> {
  const text = await response.text()
  if (placement === 'licensed') {
    expect(response.status(), text).toBe(served)
    return
  }
  const want =
    placement === 'community'
      ? { status: 501, code: 'business_required' }
      : { status: 403, code: 'edition_required' }
  expect(response.status(), text).toBe(want.status)
  expect((JSON.parse(text) as { error?: { code?: string } }).error?.code).toBe(
    want.code,
  )
}
