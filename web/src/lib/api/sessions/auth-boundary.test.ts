// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { expect, it } from 'vitest'
import { agentOpsKeys } from './api'
import { keepAcrossRenewal } from './auth-boundary'

const key = (tenant: string, epoch: number, folder: string) => [
  ...agentOpsKeys.boundaryScope(tenant, epoch),
  'workspace',
  folder,
]
const shown = (from: readonly unknown[], to: readonly unknown[]) =>
  keepAcrossRenewal(to)('previous', { queryKey: from })

it('stands the previous answer in across a renewal, and across nothing else', () => {
  expect(shown(key('t1', 1, 'a'), key('t1', 2, 'a'))).toBe('previous')
  expect(shown(key('t1', 1, 'a'), key('t2', 2, 'a'))).toBeUndefined()
  expect(shown(key('t1', 1, 'a'), key('t1', 2, 'b'))).toBeUndefined()
  expect(shown(key('t1', 1, 'a').slice(0, -1), key('t1', 2, 'a'))).toBe(
    undefined,
  )
  expect(keepAcrossRenewal(key('t1', 2, 'a'))('previous')).toBeUndefined()
})
