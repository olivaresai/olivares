// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The step-up dialog is a chunk of its own, fetched when an act first asks for it. A server
// that is away at that moment must not cost the person the page they are on.
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, it, vi } from 'vitest'

const toast = vi.hoisted(() =>
  Object.assign(vi.fn(), { error: vi.fn(), dismiss: vi.fn() }),
)
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))
vi.mock('@/lib/auth/browser-session', () => ({
  restoreOnPageLoad: vi.fn().mockResolvedValue(undefined),
  retryWhileUnreachable: vi.fn().mockResolvedValue(undefined),
}))
vi.mock('@/lib/api/sessions/auth-boundary', () => ({
  AuthBoundaryCustody: () => null,
}))
const chunk = vi.hoisted(() => ({ away: true }))
vi.mock('@/components/layout/step-up-host', () => ({
  StepUpHost: () => {
    if (chunk.away)
      throw new TypeError('Failed to fetch dynamically imported module')
    return <div role="dialog" aria-label="step-up" />
  },
}))

import { Providers } from '@/app/providers'
import { useStepUpStore, type StepUpOwner } from '@/stores/step-up'

const owner = {
  current: () => true,
  onRetire: () => () => {},
} as unknown as StepUpOwner
const demand = () =>
  act(async () => {
    useStepUpStore.getState().require({ action: 'approvals', owner })
  })

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(globalThis, 'fetch').mockImplementation(() =>
    Promise.resolve(new Response('{}', { status: 200 })),
  )
})

it('keeps the page when the step-up dialog cannot be loaded, and asks again the next time', async () => {
  const user = userEvent.setup()
  render(
    <Providers>
      <textarea aria-label="note" />
    </Providers>,
  )
  await user.type(screen.getByLabelText('note'), 'half a sentence')
  await demand()
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1))
  expect(screen.getByLabelText('note')).toHaveValue('half a sentence')
  // Nothing was confirmed and nothing waits: the act can be pressed again.
  expect(useStepUpStore.getState().request).toBeNull()

  chunk.away = false
  await demand()
  expect(await screen.findByRole('dialog', { name: 'step-up' })).toBeVisible()
})
