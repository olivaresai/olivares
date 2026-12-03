// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// the Business distribution row 5.1 (owner's ruling, 2026-11-17): «one rule form» is
// one component that every page holding rules uses for them: who or what the rule applies
// to, when it holds, what it then does, and the rule read back in words.
import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import '@/lib/i18n'
import { RuleForm } from './rule-form'

describe('RuleForm', () => {
  it('lays a rule out as applies to · when · then, and reads it back', () => {
    render(
      <RuleForm
        appliesTo={<span>the Finance department</span>}
        when={<span>a session asks for network access</span>}
        then={<span>refuse it</span>}
        reads="People in Finance may not run sessions with network access."
      />,
    )
    const form = document.querySelector(
      '[data-slot="rule-form"]',
    ) as HTMLElement
    const groups = within(form).getAllByRole('group')
    expect(groups.map((g) => g.getAttribute('aria-label'))).toEqual([
      'Applies to',
      'When',
      'Then',
    ])
    expect(
      within(groups[1]).getByText('a session asks for network access'),
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        'People in Finance may not run sessions with network access.',
      ),
    ).toBeInTheDocument()
  })

  it('leaves out a part a page does not have', () => {
    render(<RuleForm when={<span>w</span>} then={<span>t</span>} />)
    expect(screen.getAllByRole('group')).toHaveLength(2)
  })
})
