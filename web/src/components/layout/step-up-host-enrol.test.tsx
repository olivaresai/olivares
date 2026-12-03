// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person who has no passkey yet registers one where the act asked for it, whatever the
// act: the step-up dialog offers the registration for every demand, not only Add
// connector's, and it names the act the person tried.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

vi.mock('@/features/identity/assurance', () => ({
  StepUpPanel: (props: { action: string; allowEnrollment?: boolean }) => (
    <p data-testid="panel">
      {props.action} {props.allowEnrollment ? 'enrol' : 'no-enrol'}
    </p>
  ),
}))

import { createStepUpOwner, useStepUpStore } from '@/stores/step-up'
import { createTestQueryClient } from '@/test/intel'
import { StepUpHost } from './step-up-host'

afterEach(() => useStepUpStore.getState().clear())

it('offers the passkey registration in place for every act', async () => {
  const qc = createTestQueryClient()
  render(
    <QueryClientProvider client={qc}>
      <StepUpHost />
    </QueryClientProvider>,
  )
  act(() => {
    useStepUpStore
      .getState()
      .require({ action: 'terminal', owner: createStepUpOwner(qc) })
  })
  expect(await screen.findByTestId('panel')).toHaveTextContent('terminal enrol')
})
