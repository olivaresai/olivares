// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { zodFirstChunk } from './zod-first-chunk'

describe('the chunk that holds Zod and its jitless configuration', () => {
  it('takes Zod and the module that configures it, nothing else', () => {
    for (const id of [
      '/w/web/node_modules/.pnpm/zod@4.6.7/node_modules/zod/v4/core/util.js',
      '/w/web/node_modules/zod/v4/classic/schemas.js',
      'C:\\w\\web\\node_modules\\zod\\index.js',
      '/w/web/src/security/zod-jitless.ts',
    ])
      expect(zodFirstChunk.test(id), id).toBe(true)
    for (const id of [
      '/w/web/node_modules/.pnpm/@hookform+resolvers@5.2.2/node_modules/@hookform/resolvers/zod/dist/zod.mjs',
      '/w/web/node_modules/zod-to-json-schema/index.js',
      '/w/web/src/lib/api/schemas.ts',
      '/w/web/src/features/session-cockpit/schemas.ts',
      '/w/web/src/security/zod-jitless.test.ts',
    ])
      expect(zodFirstChunk.test(id), id).toBe(false)
  })
})
