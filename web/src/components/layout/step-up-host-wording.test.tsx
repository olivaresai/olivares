// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The step-up dialog says what is true. Real use: a person with no second factor read
// «this session's assurance has lapsed»; nothing had lapsed, the server asks for its extra
// check before the act. The dialog says so, and whether the act goes on by itself.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

vi.mock('@/features/identity/assurance', () => ({
  StepUpPanel: () => <p>panel</p>,
}))

import { createStepUpOwner, useStepUpStore } from '@/stores/step-up'
import { createTestQueryClient } from '@/test/intel'
import { StepUpHost } from './step-up-host'

afterEach(() => useStepUpStore.getState().clear())

function ask(retry?: () => void) {
  const qc = createTestQueryClient()
  render(
    <QueryClientProvider client={qc}>
      <StepUpHost />
    </QueryClientProvider>,
  )
  act(() => {
    useStepUpStore
      .getState()
      .require({ action: 'providers', owner: createStepUpOwner(qc), retry })
  })
}

it.each([
  [
    'goes on by itself',
    () => {},
    'Your role permits it; this server asks for its extra check first. Complete it below and the action goes on. Closing this leaves it undone.',
  ],
  [
    'is started again',
    undefined,
    'Your role permits it; this server asks for its extra check first. Complete it below, then start the action again. Closing this leaves it undone.',
  ],
])(
  'says the server asks for its extra check, and the act %s',
  (_, retry, text) => {
    ask(retry)
    expect(screen.getByRole('dialog')).toHaveAccessibleName(
      'This server asks for its extra check',
    )
    expect(screen.getByText(text)).toBeInTheDocument()
    expect(screen.queryByText(/lapsed/)).toBeNull()
  },
)
