// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { renderWithProviders } from '@/test/intel'
import { cleanup, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { httpGet } = vi.hoisted(() => ({ httpGet: vi.fn() }))

// The Community console: no edition folder fills a slot (features/edition-slots.ts).
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))
vi.mock('@/lib/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/client')>()
  return { ...actual, http: { ...actual.http, get: httpGet } }
})

import { DocumentSchedule } from './document-source'

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('DocumentSchedule in the Community console', () => {
  it('reads no knowledge base: knowledge bases are Engineer (R11) and no slot fills them', () => {
    httpGet.mockResolvedValue({ items: [], has_more: false })
    renderWithProviders(
      <DocumentSchedule
        kb=""
        onKb={() => {}}
        maxDelete="20"
        onMaxDelete={() => {}}
      />,
      {
        auth: {
          activeTenant: 't1',
          can: (permission) => permission === 'knowledge:kb:read',
        },
      },
    )
    // The knowledge base choice still renders (it says there is none) and the deletion
    // safeguard is still here: only the read of the Engineer capability is gone.
    expect(screen.getByRole('combobox')).toBeInTheDocument()
    expect(screen.getByRole('spinbutton')).toHaveValue(20)
    expect(
      httpGet.mock.calls.filter(([path]) => String(path).includes('knowledge')),
    ).toEqual([])
  })
})
