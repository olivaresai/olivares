// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import {
  SubjectPicker,
  subjectValue,
  type SubjectChoice,
} from './subject-picker'

const sampleOptions: SubjectChoice[] = [
  {
    value: subjectValue('user', 'u-olivia'),
    kind: 'user',
    ref: 'u-olivia',
    label: 'Olivia Perez',
    detail: 'olivia@larkspur.example',
    keywords: ['olivia@larkspur.example'],
  },
  {
    value: subjectValue('department', 'd-finance'),
    kind: 'department',
    ref: 'd-finance',
    label: 'Finance',
    keywords: ['finance'],
  },
  {
    value: subjectValue('group', 'g-finance'),
    kind: 'group',
    ref: 'g-finance',
    label: 'Finance',
    detail: 'Finance',
    keywords: ['cn=finance'],
  },
]

function Harness({
  options = sampleOptions,
  onPicked = vi.fn(),
  ...props
}: Partial<Parameters<typeof SubjectPicker>[0]> & {
  onPicked?: (choice: SubjectChoice) => void
}) {
  const [value, setValue] = useState<string | null>(null)
  return (
    <SubjectPicker
      aria-label="Grant to"
      options={options}
      value={value}
      onChange={(choice) => {
        setValue(choice.value)
        onPicked(choice)
      }}
      {...props}
    />
  )
}

describe('SubjectPicker', () => {
  it('groups people, console departments and directory groups, telling identically named entries apart', async () => {
    const user = userEvent.setup()
    const onPicked = vi.fn()
    render(<Harness onPicked={onPicked} />)

    await user.click(screen.getByRole('button', { name: 'Grant to' }))
    const listbox = await screen.findByRole('listbox')
    expect(within(listbox).getByText('People')).toBeInTheDocument()
    expect(within(listbox).getByText('Departments')).toBeInTheDocument()
    expect(within(listbox).getByText('Directory groups')).toBeInTheDocument()

    // Both the console department and the directory group named Finance are distinguishable.
    const financeOptions = within(listbox)
      .getAllByRole('option')
      .filter((o) => o.textContent?.startsWith('Finance'))
    expect(financeOptions).toHaveLength(2)
    expect(financeOptions[0]).toHaveTextContent('Department')
    expect(financeOptions[1]).toHaveTextContent('Directory group')

    // Choosing the console department returns the department subject and labels the trigger.
    await user.click(financeOptions[0]!)
    expect(onPicked).toHaveBeenCalledWith(
      expect.objectContaining({
        kind: 'department',
        ref: 'd-finance',
        label: 'Finance',
      }),
    )
    const trigger = screen.getByRole('button', { name: 'Grant to' })
    expect(trigger).toHaveTextContent('Finance')
    expect(trigger).toHaveTextContent('Department')
  })

  it('filters by search query and supports keyboard selection', async () => {
    const user = userEvent.setup()
    const onPicked = vi.fn()
    render(<Harness onPicked={onPicked} />)

    const trigger = screen.getByRole('button', { name: 'Grant to' })
    trigger.focus()
    await user.keyboard('{Enter}')
    const search = await screen.findByRole('combobox')
    await user.type(search, 'olivia@')
    expect(
      screen.getByRole('option', { name: /Olivia Perez/ }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: /Department/ })).toBeNull()

    await user.keyboard('{Enter}')
    expect(onPicked).toHaveBeenCalledWith(
      expect.objectContaining({ kind: 'user', ref: 'u-olivia' }),
    )
    expect(screen.queryByRole('listbox')).toBeNull()
  })

  it('distinguishes empty state from no-match search state', async () => {
    const user = userEvent.setup()
    const { rerender } = render(<Harness options={[]} />)

    await user.click(screen.getByRole('button', { name: 'Grant to' }))
    expect(
      await screen.findByText(
        'No people, departments or directory groups available.',
      ),
    ).toBeInTheDocument()
    await user.keyboard('{Escape}')

    rerender(<Harness options={sampleOptions} />)
    await user.click(screen.getByRole('button', { name: 'Grant to' }))
    await user.type(await screen.findByRole('combobox'), 'zzz-no-match')
    expect(
      await screen.findByText(
        'No matching people, departments or directory groups.',
      ),
    ).toBeInTheDocument()
  })

  it('shows error states with Retry instead of an empty picker when all reads fail, and keeps partial options usable', async () => {
    const user = userEvent.setup()
    const retryDepartments = vi.fn()
    const retryGroups = vi.fn()
    const fail = new ApiError(500, 'internal', 'boom')

    const { rerender } = render(
      <Harness
        options={[]}
        errors={[{ kind: 'department', error: fail, retry: retryDepartments }]}
      />,
    )
    expect(screen.queryByRole('button', { name: 'Grant to' })).toBeNull()
    expect(
      await screen.findByText('Could not load departments'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(retryDepartments).toHaveBeenCalledTimes(1)

    // Partial failure: departments still selectable while directory groups show an error with Retry.
    rerender(
      <Harness
        options={[sampleOptions[1]!]}
        errors={[{ kind: 'group', error: fail, retry: retryGroups }]}
      />,
    )
    expect(screen.getByRole('button', { name: 'Grant to' })).toBeInTheDocument()
    expect(
      screen.getByText('Could not load directory groups'),
    ).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(retryGroups).toHaveBeenCalledTimes(1)
  })
})
