// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent } from '@/test/intel'
import { ApiError } from '@/lib/api/errors'
import { SignInFirst } from './sign-in-first'
import { isSignInRequired } from './sign-in-required'

const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => navigate }))

describe('Sign in first (B1 §2.6)', () => {
  it("is the engine's sign_in_required refusal, and no other", () => {
    expect(
      isSignInRequired(new ApiError(409, 'sign_in_required', 'Sign in first')),
    ).toBe(true)
    expect(
      isSignInRequired(new ApiError(409, 'nothing_to_run_on', 'Add a key')),
    ).toBe(false)
    expect(isSignInRequired(new Error('sign_in_required'))).toBe(false)
  })

  it('says one sentence and has one button, to Your accounts on Home', async () => {
    const onGo = vi.fn()
    renderIntel(<SignInFirst onGo={onGo} />)
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Sign in to your own account first: the sessions you start run on it.',
    )
    const buttons = screen.getAllByRole('button')
    expect(buttons).toHaveLength(1)
    await userEvent.click(
      screen.getByRole('button', { name: 'Go to Your accounts' }),
    )
    expect(onGo).toHaveBeenCalledOnce()
    expect(navigate).toHaveBeenCalledWith({ to: '/' })
  })

  it('tells a person who may not set accounts up that an administrator can give them a provider', () => {
    renderIntel(<SignInFirst orAsk />)
    expect(screen.getByRole('alert')).toHaveTextContent(
      'No account of your own yet? Ask an administrator of this organization to give you a provider.',
    )
    expect(screen.getAllByRole('button')).toHaveLength(1)
  })

  it('does not tell an administrator to ask an administrator', () => {
    renderIntel(<SignInFirst />)
    expect(screen.getByRole('alert')).not.toHaveTextContent(
      'Ask an administrator',
    )
  })
})
