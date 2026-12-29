// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { runNow } from './run-now'

const run = (over: object) => over as unknown as RunDTO

describe('what a session says of itself now', () => {
  it('is the line its agent wrote, else its phase, else nothing', () => {
    expect(
      runNow(run({ status_line: ' Running tests ', phase: 'testing' })),
    ).toBe('Running tests')
    expect(runNow(run({ status_line: '  ', phase: 'testing' }))).toBe('testing')
    expect(runNow(run({}))).toBeNull()
    expect(runNow(undefined)).toBeNull()
  })
})
