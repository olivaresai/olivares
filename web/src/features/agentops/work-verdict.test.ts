// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE INTERRUPT OF A WORK-BOUND RUN READS ITS REFUSAL FROM THE COMMUNITY FOLDER (EDITIONS S4).
// Sessions tell an unknown verdict and a stale fence from any other failure of the fenced
// control, so the readers are agentops' own, not the Work folder's (K2, Engineer, withheld
// from the Community export). Work re-exports them, and reads the three verdicts itself
// (work/api.test.ts).
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import { isUnknownVerdict, workErrorCode } from './work-verdict'

const refusal = (verdict: string, code: string) =>
  new ApiError(
    503,
    code,
    code,
    undefined,
    {},
    { verdict, code, error: { code, message: code } },
  )

describe('the readers of a work command refusal', () => {
  it('read the verdict and the code of the engine error body', () => {
    const err = refusal('NO_HE_PODIDO_MIRAR', 'evidence_unavailable')
    expect(isUnknownVerdict(err)).toBe(true)
    expect(workErrorCode(err)).toBe('evidence_unavailable')
  })

  it('tell a known verdict, a plain error and a stale fence from an unknown verdict', () => {
    expect(isUnknownVerdict(refusal('ROTO', 'stale_fence'))).toBe(false)
    expect(workErrorCode(refusal('ROTO', 'stale_fence'))).toBe('stale_fence')
    expect(workErrorCode(new Error('x'))).toBeNull()
  })

  it('read a 200 Assessment that says it could not look', () => {
    expect(isUnknownVerdict({ verdict: 'NO_HE_PODIDO_MIRAR' })).toBe(true)
    expect(isUnknownVerdict({ verdict: 'LIMPIO' })).toBe(false)
    expect(isUnknownVerdict(null)).toBe(false)
  })
})
