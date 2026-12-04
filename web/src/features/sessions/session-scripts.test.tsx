// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'
import { SessionScripts } from './session-scripts'

vi.mock('./session-terminal', () => ({
  useTerminalGroup: () => ({ tenant: 'one', run: vi.fn() }),
}))
vi.mock('./project-scripts', () => ({
  projectScripts: async () => [],
  topLevelFiles: async () => new Set(),
  useAddedScripts: () => [],
}))

it('does not carry an unsaved project command into another project', async () => {
  const user = userEvent.setup()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const show = (project: string, run = project) => (
    <QueryClientProvider client={client}>
      <SessionScripts
        runRef={run}
        workspaceRef={project}
        projectRef={project}
      />
    </QueryClientProvider>
  )
  const view = render(show('first'))
  await user.click(await screen.findByRole('button', { name: 'Add script' }))
  await user.type(
    screen.getByRole('textbox', { name: 'Name' }),
    'Publish first project',
  )
  await user.type(
    screen.getByRole('textbox', { name: 'Command' }),
    'npm run publish',
  )
  view.rerender(show('first', 'another-run'))
  expect(screen.getByRole('textbox', { name: 'Command' })).toHaveValue(
    'npm run publish',
  )
  view.rerender(show('second'))
  expect(screen.getByRole('textbox', { name: 'Name' })).toHaveValue('')
  expect(screen.getByRole('textbox', { name: 'Command' })).toHaveValue('')
  expect(screen.getByRole('button', { name: 'Add' })).toBeDisabled()
  client.clear()
})
